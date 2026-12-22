// Package gen builds reproducible synthetic constraint graphs and event streams
// for algorithm-level benchmarks (plan §9.5, S11, S12). All output is a pure
// function of Config.Seed.
package gen

import (
	"fmt"
	"math"
	"math/rand"
	"time"

	"cara-zta/internal/csp"
	"cara-zta/internal/secctx"
)

type GraphConfig struct {
	Name             string
	Vars             int
	Constraints      int
	MaxArity         int     // scope size is uniform in [1, MaxArity]
	DepProb          float64 // probability a constraint depends on earlier constraints
	MaxDeps          int     // maximum parent dependencies when >1 (0 or 1 = single parent)
	HardFrac         float64
	HubVars          int     // first HubVars variables are "hubs" (0 = none)
	HubProb          float64 // probability a scope slot picks a hub
	ZipfAlpha        float64 // when >0, sample variable indices via Zipf p(i) ~ (i+1)^(-ZipfAlpha)
	Clusters         int     // when >1, partition variables/constraints into modular clusters
	ClusterCrossProb float64 // probability of cross-cluster scope/dependency edges when Clusters>1
	Seed             int64
}

type Event struct {
	Var string
	Obs secctx.Observation
}

var Epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func allOK(vals map[string]string) bool {
	for _, v := range vals {
		if v != "ok" {
			return false
		}
	}
	return true
}

func VarName(i int) string { return fmt.Sprintf("v%d", i) }

func buildZipfCDF(n int, alpha float64) []float64 {
	cdf := make([]float64, n)
	var total float64
	for i := 0; i < n; i++ {
		w := math.Pow(float64(i+1), -alpha)
		total += w
		cdf[i] = total
	}
	for i := range cdf {
		cdf[i] /= total
	}
	return cdf
}

func sampleZipf(rng *rand.Rand, cdf []float64) int {
	u := rng.Float64()
	lo, hi := 0, len(cdf)-1
	for lo < hi {
		mid := (lo + hi) / 2
		if cdf[mid] >= u {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// Build returns a model and an initial fully observed snapshot (all "ok").
func Build(c GraphConfig) (*csp.Model, *secctx.Snapshot, error) {
	rng := rand.New(rand.NewSource(c.Seed))
	var zipfCDF []float64
	if c.ZipfAlpha > 0 {
		zipfCDF = buildZipfCDF(c.Vars, c.ZipfAlpha)
	}
	cs := make([]csp.Constraint, c.Constraints)
	clusterOf := make([]int, c.Constraints)
	varClusterSize := 0
	if c.Clusters > 1 {
		varClusterSize = c.Vars / c.Clusters
		if varClusterSize < 1 {
			varClusterSize = 1
		}
	}
	for i := range cs {
		cl := 0
		if c.Clusters > 1 {
			cl = i % c.Clusters
		}
		clusterOf[i] = cl
		k := 1 + rng.Intn(c.MaxArity)
		scope := make([]string, k)
		for j := range scope {
			var idx int
			switch {
			case c.Clusters > 1 && rng.Float64() >= c.ClusterCrossProb:
				lo := cl * varClusterSize
				hi := lo + varClusterSize
				if cl == c.Clusters-1 || hi > c.Vars {
					hi = c.Vars
				}
				idx = lo + rng.Intn(hi-lo)
			case c.ZipfAlpha > 0:
				idx = sampleZipf(rng, zipfCDF)
			case c.HubVars > 0 && rng.Float64() < c.HubProb:
				idx = rng.Intn(c.HubVars)
			default:
				idx = rng.Intn(c.Vars)
			}
			scope[j] = VarName(idx)
		}
		con := csp.Constraint{
			ID: fmt.Sprintf("c%d", i), Scope: scope,
			Hard: rng.Float64() < c.HardFrac, Weight: float64(1 + rng.Intn(3)), Pred: allOK,
		}
		if i > 0 && rng.Float64() < c.DepProb {
			maxD := 1
			if c.MaxDeps > 1 {
				maxD = 1 + rng.Intn(c.MaxDeps)
			}
			if maxD > i {
				maxD = i
			}
			seenDep := make(map[int]bool, maxD)
			for d := 0; d < maxD; d++ {
				cand := -1
				if c.Clusters > 1 && rng.Float64() >= c.ClusterCrossProb {
					// Pick an earlier constraint in the same cluster when available.
					var same []int
					for prev := i - 1; prev >= 0; prev-- {
						if clusterOf[prev] == cl && !seenDep[prev] {
							same = append(same, prev)
							if len(same) >= 8 {
								break
							}
						}
					}
					if len(same) > 0 {
						cand = same[rng.Intn(len(same))]
					}
				}
				if cand < 0 {
					for tries := 0; tries < 8; tries++ {
						p := rng.Intn(i)
						if !seenDep[p] {
							cand = p
							break
						}
					}
				}
				if cand >= 0 && !seenDep[cand] {
					seenDep[cand] = true
					con.DependsOn = append(con.DependsOn, fmt.Sprintf("c%d", cand))
				}
			}
		}
		cs[i] = con
	}
	m, err := csp.NewModel(1, cs)
	if err != nil {
		return nil, nil, err
	}
	snap := secctx.NewSnapshot()
	for i := 0; i < c.Vars; i++ {
		snap.Apply(VarName(i), obs("ok", 1))
	}
	return m, snap, nil
}

func obs(v string, ver uint64) secctx.Observation {
	return secctx.Observation{Value: v, Status: secctx.Observed, Timestamp: Epoch, Version: ver, Source: "gen"}
}

// Events produces n events touching only the first ceil(locality*Vars) variables
// (locality in (0,1]); the hot set is the same for every engine under test.
// Values flip between ok/bad, with ~5% UNKNOWN observations.
func Events(c GraphConfig, n int, locality float64, seed int64) []Event {
	rng := rand.New(rand.NewSource(seed))
	hot := int(locality*float64(c.Vars) + 0.999999)
	if hot < 1 {
		hot = 1
	}
	if hot > c.Vars {
		hot = c.Vars
	}
	ver := make([]uint64, c.Vars)
	for i := range ver {
		ver[i] = 1
	}
	out := make([]Event, n)
	for k := range out {
		i := rng.Intn(hot)
		ver[i]++
		var o secctx.Observation
		switch r := rng.Float64(); {
		case r < 0.05:
			o = secctx.Observation{Status: secctx.Unknown, Version: ver[i]}
		case r < 0.55:
			o = obs("ok", ver[i])
		default:
			o = obs("bad", ver[i])
		}
		out[k] = Event{Var: VarName(i), Obs: o}
	}
	return out
}

// Preregistered graph scales (plan §9.5). Parameters are fixed before any run.
func Scales() []GraphConfig {
	mk := func(name string, v, c int) GraphConfig {
		return GraphConfig{Name: name, Vars: v, Constraints: c, MaxArity: 3, DepProb: 0.2, HardFrac: 0.4, Seed: 42}
	}
	return []GraphConfig{mk("G1", 10, 20), mk("G2", 25, 50), mk("G3", 50, 100), mk("G4", 100, 250), mk("G5", 250, 500)}
}

// Batches produces n context updates, each changing round(frac*Vars) distinct
// variables simultaneously (S07/S12: global vs local change). Hubs are included
// only by chance, in proportion to their share of variables.
func Batches(c GraphConfig, n int, frac float64, seed int64) [][]Event {
	rng := rand.New(rand.NewSource(seed))
	k := int(frac*float64(c.Vars) + 0.5)
	if k < 1 {
		k = 1
	}
	if k > c.Vars {
		k = c.Vars
	}
	ver := make([]uint64, c.Vars)
	for i := range ver {
		ver[i] = 1
	}
	out := make([][]Event, n)
	for b := range out {
		perm := rng.Perm(c.Vars)[:k]
		evs := make([]Event, k)
		for j, i := range perm {
			ver[i]++
			var o secctx.Observation
			switch r := rng.Float64(); {
			case r < 0.05:
				o = secctx.Observation{Status: secctx.Unknown, Version: ver[i]}
			case r < 0.55:
				o = obs("ok", ver[i])
			default:
				o = obs("bad", ver[i])
			}
			evs[j] = Event{Var: VarName(i), Obs: o}
		}
		out[b] = evs
	}
	return out
}

// HubScales are the S12 graphs: G4/G5 sizes with hub variables (preregistered).
func HubScales() []GraphConfig {
	mk := func(name string, v, c int) GraphConfig {
		return GraphConfig{Name: name, Vars: v, Constraints: c, MaxArity: 3, DepProb: 0.2, HardFrac: 0.4, HubVars: 3, HubProb: 0.15, Seed: 42}
	}
	return []GraphConfig{mk("G4h", 100, 250), mk("G5h", 250, 500)}
}

// SessionBatches generates a realistic multi-phase session stream (n steps) over c.Vars:
//   - Most updates are legitimate "ok" heartbeats on a subset of variables.
//   - Periodically a single variable transitions to UNKNOWN/STALE or "bad" for a
//     window of steps and then recovers to "ok", so the oracle decision visits
//     ALLOW, SUSPEND/REEVALUATE, and DENY repeatedly instead of staying in permanent DENY.
func SessionBatches(c GraphConfig, n int, frac float64, seed int64) [][]Event {
	rng := rand.New(rand.NewSource(seed))
	k := int(frac*float64(c.Vars) + 0.5)
	if k < 1 {
		k = 1
	}
	if k > c.Vars {
		k = c.Vars
	}
	ver := make([]uint64, c.Vars)
	cur := make([]string, c.Vars)
	for i := range ver {
		ver[i] = 1
		cur[i] = "ok"
	}
	out := make([][]Event, n)
	faultVar := -1
	for b := 0; b < n; b++ {
		phase := b % 20
		var evs []Event
		switch {
		case phase == 5: // inject UNKNOWN on one variable while session is otherwise "ok"
			faultVar = rng.Intn(c.Vars)
			ver[faultVar]++
			cur[faultVar] = "unknown"
			evs = append(evs, Event{Var: VarName(faultVar), Obs: secctx.Observation{Status: secctx.Unknown, Version: ver[faultVar]}})
		case phase == 10 && faultVar >= 0: // recover to "ok"
			ver[faultVar]++
			cur[faultVar] = "ok"
			evs = append(evs, Event{Var: VarName(faultVar), Obs: obs("ok", ver[faultVar])})
			faultVar = -1
		case phase == 14: // inject observed "bad" violation on one variable
			faultVar = rng.Intn(c.Vars)
			ver[faultVar]++
			cur[faultVar] = "bad"
			evs = append(evs, Event{Var: VarName(faultVar), Obs: obs("bad", ver[faultVar])})
		case phase == 18 && faultVar >= 0: // recover to "ok"
			ver[faultVar]++
			cur[faultVar] = "ok"
			evs = append(evs, Event{Var: VarName(faultVar), Obs: obs("ok", ver[faultVar])})
			faultVar = -1
		default: // normal heartbeat refresh on k variables (keeps values "ok")
			for _, i := range rng.Perm(c.Vars)[:k] {
				if i == faultVar {
					continue
				}
				ver[i]++
				evs = append(evs, Event{Var: VarName(i), Obs: obs("ok", ver[i])})
			}
			if len(evs) == 0 {
				i := (faultVar + 1) % c.Vars
				ver[i]++
				evs = append(evs, Event{Var: VarName(i), Obs: obs("ok", ver[i])})
			}
		}
		out[b] = evs
	}
	return out
}

// DepScales are the S13 graphs (RQ5): dependency density swept at three sizes. No hubs.
func DepScales() []GraphConfig {
	var out []GraphConfig
	sizes := []struct {
		n    string
		v, c int
	}{{"G3", 50, 100}, {"G4", 100, 250}, {"G5", 250, 500}}
	for _, s := range sizes {
		for _, d := range []float64{0, 0.05, 0.1, 0.2, 0.4} {
			out = append(out, GraphConfig{Name: fmt.Sprintf("%s_d%.2f", s.n, d), Vars: s.v, Constraints: s.c,
				MaxArity: 3, DepProb: d, HardFrac: 0.4, Seed: 42})
		}
	}
	return out
}

// Topologies returns four G5-scale structural graph topologies for S14:
// uniform DAG, Zipf power-law variable popularity, multi-parent diamond DAG,
// and modular 10-cluster microservice partitions.
func Topologies() []GraphConfig {
	return []GraphConfig{
		{
			Name: "T1_uniform", Vars: 250, Constraints: 500,
			MaxArity: 3, DepProb: 0.20, HardFrac: 0.4, Seed: 42,
		},
		{
			Name: "T2_zipf_hub", Vars: 250, Constraints: 500,
			MaxArity: 3, DepProb: 0.20, HardFrac: 0.4, ZipfAlpha: 1.2, Seed: 42,
		},
		{
			Name: "T3_multiparent_dag", Vars: 250, Constraints: 500,
			MaxArity: 3, DepProb: 0.35, MaxDeps: 3, HardFrac: 0.4, Seed: 42,
		},
		{
			Name: "T4_clustered", Vars: 250, Constraints: 500,
			MaxArity: 3, DepProb: 0.20, HardFrac: 0.4, Clusters: 10, ClusterCrossProb: 0.10, Seed: 42,
		},
	}
}
