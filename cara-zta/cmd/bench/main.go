// Command bench runs the algorithm-level benchmark: B0/B1/B2-B3 baselines,
// P1 (CARA-ZTA) variants, and ablation variants A0..A3 on identical models
// and update streams, writing raw per-run rows as CSV.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/gen"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
)

var engines = []string{"B3_full", "P1_closure", "P1_budget"}

var ablationEngines = []string{"B3_full", "B0_static", "B1_per10s", "A0", "A1", "A2", "A3"}

// timed workloads give every OBSERVED signal a freshness limit and advance the clock 1s per update.
const (
	staleAfter       = 60 * time.Second
	periodicInterval = 10 * time.Second
)

type run struct {
	eval, changes, fallbacks int
	ns                       int64
	decisions                []authorization.Decision
}

func execute(name string, g gen.GraphConfig, stream [][]gen.Event, pol authorization.Policy, ratio float64, timed bool) run {
	m, snap, err := gen.Build(g)
	if err != nil {
		panic(err)
	}
	cfg := reevaluation.Config{FallbackRatio: ratio, ActiveSession: true}
	var r reevaluation.Reevaluator
	var inc *reevaluation.Engine
	var ab *reevaluation.AblationEngine
	switch name {
	case "B0_static":
		r = reevaluation.NewStatic(m, snap, pol, cfg)
	case "B1_per10s":
		r = reevaluation.NewPeriodic(m, snap, pol, cfg, gen.Epoch, periodicInterval)
	case "B3_full":
		r = reevaluation.NewFull(m, snap, pol, cfg)
	case "P1_closure":
		cfg.Rule = reevaluation.ClosureBound
		inc = reevaluation.New(m, snap, pol, cfg)
		r = inc
	case "P1_budget":
		cfg.Rule = reevaluation.WorkBudget
		inc = reevaluation.New(m, snap, pol, cfg)
		r = inc
	case "A0", "A1", "A2", "A3":
		v := map[string]reevaluation.Variant{
			"A0": reevaluation.A0,
			"A1": reevaluation.A1,
			"A2": reevaluation.A2,
			"A3": reevaluation.A3,
		}[name]
		ab = reevaluation.NewAblation(m, snap, pol, cfg, v)
		r = ab
	default:
		panic("unknown engine: " + name)
	}
	base := r.Work()
	ds := make([]authorization.Decision, 0, len(stream))
	start := time.Now()
	for bi, b := range stream {
		now := gen.Epoch
		if timed {
			now = gen.Epoch.Add(time.Duration(bi+1) * time.Second)
		}
		sig := make([]reevaluation.Signal, len(b))
		for i, e := range b {
			o := e.Obs
			if timed && o.Status == secctx.Observed {
				o.Timestamp, o.Freshness = now, staleAfter
			}
			sig[i] = reevaluation.Signal{Name: e.Var, Obs: o}
		}
		ds = append(ds, r.ApplyBatch(now, sig).Result.Decision)
	}
	ns := time.Since(start).Nanoseconds()
	w := r.Work()
	fb := 0
	if inc != nil {
		fb = inc.Fallbacks
	} else if ab != nil {
		fb = ab.Fallbacks
	}
	return run{w.Evaluations - base.Evaluations, w.StatusChanges - base.StatusChanges, fb, ns, ds}
}

func main() {
	scenario := flag.String("scenario", "s11", "s11, s12, s13, s14, ablation, or ablation_session")
	n := flag.Int("n", 0, "updates per run (default 2000 for s11, 500 for s12/s13/s14, 300 for ablation)")
	reps := flag.Int("reps", 5, "repetitions per configuration")
	ratio := flag.Float64("fallback", 0.5, "FallbackRatio (preregistered; do not tune on results)")
	gseeds := flag.Int("graphseeds", 1, "independent graph instances per configuration (graph seed = 42+i)")
	out := flag.String("out", "bench_results.csv", "output CSV")
	flag.Parse()

	var graphs []gen.GraphConfig
	var levels []float64
	var kind string
	timed := false
	engs := engines
	switch *scenario {
	case "s11":
		graphs, levels, kind = gen.Scales(), []float64{0.01, 0.05, 0.25, 1.0}, "locality"
		if *n == 0 {
			*n = 2000
		}
	case "s12":
		graphs, levels, kind = gen.HubScales(), []float64{0.01, 0.05, 0.10, 0.25, 0.50, 1.0}, "changed_fraction"
		if *n == 0 {
			*n = 500
		}
	case "ablation", "ablation_session":
		for _, g := range gen.DepScales() {
			if strings.HasSuffix(g.Name, "_d0.20") {
				graphs = append(graphs, g)
			}
		}
		levels, kind = []float64{0.01, 0.05}, "changed_fraction"
		timed = true
		engs = ablationEngines
		if *n == 0 {
			*n = 300
		}
	case "s13":
		graphs, levels, kind = gen.DepScales(), []float64{0.05}, "changed_fraction"
		if *n == 0 {
			*n = 500
		}
	case "s14":
		graphs, levels, kind = gen.Topologies(), []float64{0.01, 0.05, 0.25}, "changed_fraction"
		if *n == 0 {
			*n = 500
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown scenario")
		os.Exit(1)
	}
	pol := authorization.Policy{RiskThreshold: 40, MinCoverage: 0.3}

	f, err := os.Create(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	w.Write([]string{"scenario", "graph", "vars", "constraints", kind, "rep", "engine", "updates",
		"evaluations", "status_changes", "fallbacks", "ns_total", "ns_per_update", "decision_mismatches", "graph_seed", "unsafe_allows", "over_denies"})

	for _, g0 := range graphs {
		for gs := 0; gs < *gseeds; gs++ {
			g := g0
			g.Seed = g0.Seed + int64(gs)
			for _, lv := range levels {
				for rep := 0; rep < *reps; rep++ {
					var stream [][]gen.Event
					switch *scenario {
					case "s11":
						for _, e := range gen.Events(g, *n, lv, int64(1000+rep)) {
							stream = append(stream, []gen.Event{e})
						}
					case "ablation_session":
						stream = gen.SessionBatches(g, *n, lv, int64(1000+rep))
					default:
						stream = gen.Batches(g, *n, lv, int64(1000+rep))
					}
					order := append([]string(nil), engs...)
					for i := 0; i < rep%len(order); i++ { // rotate to balance order effects
						order = append(order[1:], order[0])
					}
					res := map[string]run{}
					for _, name := range order {
						res[name] = execute(name, g, stream, pol, *ratio, timed)
					}
					ref := res["B3_full"].decisions
					for _, name := range engs {
						r := res[name]
						mism, unsafe, over := 0, 0, 0
						for i := range ref {
							if r.decisions[i] != ref[i] {
								mism++
								if r.decisions[i] == authorization.Allow {
									unsafe++
								} else if ref[i] == authorization.Allow {
									over++
								}
							}
						}
						w.Write([]string{*scenario, g.Name, strconv.Itoa(g.Vars), strconv.Itoa(g.Constraints),
							fmt.Sprint(lv), strconv.Itoa(rep), name, strconv.Itoa(len(stream)),
							strconv.Itoa(r.eval), strconv.Itoa(r.changes), strconv.Itoa(r.fallbacks),
							strconv.FormatInt(r.ns, 10), strconv.FormatInt(r.ns/int64(len(stream)), 10),
							strconv.Itoa(mism), strconv.Itoa(gs), strconv.Itoa(unsafe), strconv.Itoa(over)})
					}
				}
			}
		}
	}
	fmt.Println("wrote", *out)
}
