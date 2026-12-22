package scenarios

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/oracle"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

// SecurityMetrics captures all §10.1 and §10.6 metrics for one engine.
type SecurityMetrics struct {
	Engine string

	// Confusion matrix: Positive = expected != ALLOW, Negative = expected == ALLOW.
	TP, TN, FP, FN int
	TotalSteps     int
	ExactMatches   int

	ReqUnknownTotal   int
	ReqUnknownFailSaf int

	InvalidTotal   int
	InvalidHandled int

	StaleTotal   int
	StaleCorrect int

	RevokeTransitions   int
	RevokedCount        int
	UnrevokedCount      int
	ExposureSteps       int
	MaxExposureDelay    time.Duration
	MeanLogicalRevoke   time.Duration
	MeanSolverRevokeNs  float64
	Evaluations         int
	EvalReductionVsFull float64
}

func fmtPct(num, den int) string {
	if den == 0 {
		return "undefined"
	}
	return fmt.Sprintf("%.2f%%", 100.0*float64(num)/float64(den))
}

func (m SecurityMetrics) FAR() string           { return fmtPct(m.FN, m.TP+m.FN) }
func (m SecurityMetrics) FRR() string           { return fmtPct(m.FP, m.TN+m.FP) }
func (m SecurityMetrics) DetectionRate() string { return fmtPct(m.TP, m.TP+m.FN) }
func (m SecurityMetrics) ExactRate() string     { return fmtPct(m.ExactMatches, m.TotalSteps) }
func (m SecurityMetrics) ReqUnknownRate() string {
	return fmtPct(m.ReqUnknownFailSaf, m.ReqUnknownTotal)
}
func (m SecurityMetrics) InvalidRate() string { return fmtPct(m.InvalidHandled, m.InvalidTotal) }
func (m SecurityMetrics) StaleRate() string   { return fmtPct(m.StaleCorrect, m.StaleTotal) }

func newEngine(name string, spec ztapolicy.Spec, ep Episode) reevaluation.Reevaluator {
	m, pol, err := ztapolicy.BuildCSP(spec, ep.Operation, ep.Sensitivity)
	if err != nil {
		panic(err)
	}
	snap := secctx.NewSnapshot()
	for k, o := range ep.Initial {
		snap.Apply(k, o)
	}
	cfg := reevaluation.Config{
		FallbackRatio: 0.5,
		ActiveSession: ep.ActiveSession,
	}
	if ep.UseValidator {
		cfg.Validator = spec.Validator()
	}
	if ep.UseConflicts {
		cfg.ConflictWindow = spec.ConflictWindow
	}
	switch name {
	case "B0_static":
		return reevaluation.NewStatic(m, snap, pol, cfg)
	case "B1_per10s":
		return reevaluation.NewPeriodic(m, snap, pol, cfg, ep.Start, 10*time.Second)
	case "B3_full":
		return reevaluation.NewFull(m, snap, pol, cfg)
	case "A1_no_unk":
		return reevaluation.NewAblation(m, snap, pol, cfg, reevaluation.A1)
	case "P1_cara":
		return reevaluation.New(m, snap, pol, cfg)
	default:
		panic("unknown engine: " + name)
	}
}

func recordDecision(m *SecurityMetrics, got authorization.Decision, want oracle.Decision) {
	m.TotalSteps++
	if got.String() == want.String() {
		m.ExactMatches++
	}
	wantNonAllow := want != oracle.Allow
	gotNonAllow := got != authorization.Allow
	switch {
	case wantNonAllow && gotNonAllow:
		m.TP++
	case wantNonAllow && !gotNonAllow:
		m.FN++
	case !wantNonAllow && !gotNonAllow:
		m.TN++
	case !wantNonAllow && gotNonAllow:
		m.FP++
	}
}

// measureSolverNs measures the average CPU duration of a single solver step by
// comparing repeated episode prefixes of length stepIdx+1 vs stepIdx.
func measureSolverNs(engName string, spec ztapolicy.Spec, ep Episode, stepIdx int, iters int) float64 {
	if engName == "B0_static" {
		return 0
	}
	runUpTo := func(limit int) int64 {
		start := time.Now()
		for r := 0; r < iters; r++ {
			eng := newEngine(engName, spec, ep)
			for i := 0; i < limit; i++ {
				st := ep.Steps[i]
				if len(st.Batch) == 0 {
					eng.Tick(st.At)
				} else {
					eng.ApplyBatch(st.At, st.Batch)
				}
			}
		}
		return time.Since(start).Nanoseconds()
	}
	withStep := runUpTo(stepIdx + 1)
	withoutStep := runUpTo(stepIdx)
	diff := float64(withStep-withoutStep) / float64(iters)
	if diff < 0 {
		return 0
	}
	return diff
}

// EvaluateSuite runs every engine over episodes S01-S09 and datasets D1-D3,
// checking every decision against the independent oracle.
func EvaluateSuite(spec ztapolicy.Spec, engines []string, eps []Episode, datasets ...[]Record) []SecurityMetrics {
	out := make([]SecurityMetrics, len(engines))
	fullEvals := 0

	for ei, engName := range engines {
		m := SecurityMetrics{Engine: engName}
		var totalLogicalRevoke time.Duration
		var totalSolverRevokeNs float64

		for _, ep := range eps {
			eng := newEngine(engName, spec, ep)
			baseWork := eng.Work().Evaluations

			// Initial decision
			recordDecision(&m, eng.Current().Decision, ep.InitExpected.Decision)

			prevWant := ep.InitExpected.Decision
			inRevokeWindow := false
			var revokeStart time.Time
			revokedInWindow := false

			for stepIdx, st := range ep.Steps {
				var rep reevaluation.Report
				if len(st.Batch) == 0 {
					rep = eng.Tick(st.At)
				} else {
					rep = eng.ApplyBatch(st.At, st.Batch)
				}
				got := rep.Result.Decision
				want := st.Expected.Decision

				recordDecision(&m, got, want)

				if st.HasReqUnknown && want != oracle.Allow {
					m.ReqUnknownTotal++
					if got != authorization.Allow {
						m.ReqUnknownFailSaf++
					}
				}
				if st.HasInvalidInput {
					m.InvalidTotal++
					if st.AttackInjected {
						// Manipulated/untrusted/replay event must be rejected or ignored,
						// and engine must still agree with the unpoisoned oracle.
						if (rep.Outcome == reevaluation.Rejected || rep.Outcome == reevaluation.IgnoredOld) && got.String() == want.String() {
							m.InvalidHandled++
						}
					} else if got != authorization.Allow {
						m.InvalidHandled++
					}
				}
				if st.HasStaleSignal {
					m.StaleTotal++
					if got.String() == want.String() {
						m.StaleCorrect++
					}
				}

				// Exposure window & revocation latency tracking (§10.6).
				if want != oracle.Allow && got == authorization.Allow {
					m.ExposureSteps++
				}
				if prevWant == oracle.Allow && want != oracle.Allow {
					m.RevokeTransitions++
					inRevokeWindow = true
					revokeStart = st.At
					revokedInWindow = false
				}
				if inRevokeWindow {
					if want == oracle.Allow {
						if !revokedInWindow {
							m.UnrevokedCount++
							if d := st.At.Sub(revokeStart); d > m.MaxExposureDelay {
								m.MaxExposureDelay = d
							}
						}
						inRevokeWindow = false
					} else if !revokedInWindow {
						if got != authorization.Allow {
							revokedInWindow = true
							m.RevokedCount++
							d := st.At.Sub(revokeStart)
							totalLogicalRevoke += d
							if d > m.MaxExposureDelay {
								m.MaxExposureDelay = d
							}
							totalSolverRevokeNs += measureSolverNs(engName, spec, ep, stepIdx, 200)
						} else if d := st.At.Sub(revokeStart); d > m.MaxExposureDelay {
							m.MaxExposureDelay = d
						}
					}
				}
				prevWant = want
			}
			if inRevokeWindow && !revokedInWindow {
				m.UnrevokedCount++
			}
			m.Evaluations += eng.Work().Evaluations - baseWork
		}

		// Request-level completeness datasets (D1, D2, D3).
		ts := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
		for _, ds := range datasets {
			for idx, rec := range ds {
				recTS := ts.Add(time.Duration(idx) * time.Second)
				raw := rec.ToObservations(recTS)
				mod, pol, err := ztapolicy.BuildCSP(spec, rec.Operation, rec.ResourceSensitivity)
				if err != nil {
					panic(err)
				}
				snap := secctx.NewSnapshot()
				for k, o := range raw {
					snap.Apply(k, o)
				}
				var e reevaluation.Reevaluator
				switch engName {
				case "B0_static":
					e = reevaluation.NewStatic(mod, snap, pol, reevaluation.Config{ActiveSession: false})
				case "B1_per10s":
					e = reevaluation.NewPeriodic(mod, snap, pol, reevaluation.Config{ActiveSession: false}, recTS, 10*time.Second)
				case "B3_full":
					e = reevaluation.NewFull(mod, snap, pol, reevaluation.Config{ActiveSession: false})
				case "A1_no_unk":
					e = reevaluation.NewAblation(mod, snap, pol, reevaluation.Config{ActiveSession: false}, reevaluation.A1)
				case "P1_cara":
					e = reevaluation.New(mod, snap, pol, reevaluation.Config{ActiveSession: false})
				}
				baseW := e.Work().Evaluations
				got := e.Current().Decision
				want := oracle.Evaluate(oracle.DefaultPolicy(), recTS, false, rec.Operation, rec.ResourceSensitivity, raw).Decision
				recordDecision(&m, got, want)
				m.Evaluations += baseW

				// Required unknown tracking on incomplete datasets (D2/D3).
				if want == oracle.Reevaluate {
					m.ReqUnknownTotal++
					if got != authorization.Allow {
						m.ReqUnknownFailSaf++
					}
				}
			}
		}

		if m.RevokedCount > 0 {
			m.MeanLogicalRevoke = totalLogicalRevoke / time.Duration(m.RevokedCount)
			m.MeanSolverRevokeNs = float64(totalSolverRevokeNs) / float64(m.RevokedCount)
		}
		if engName == "B3_full" {
			fullEvals = m.Evaluations
		}
		out[ei] = m
	}

	if fullEvals > 0 {
		for i := range out {
			out[i].EvalReductionVsFull = 100.0 * float64(fullEvals-out[i].Evaluations) / float64(fullEvals)
		}
	}
	return out
}

// ConcurrentResult summarizes scenario S10 (concurrent authorization requests).
type ConcurrentResult struct {
	Workers     int
	TotalOps    int
	Mismatches  int
	Duration    time.Duration
	Throughput  float64
	MeanOpNs    float64
	P50LatNs    int64
	P95LatNs    int64
	P99LatNs    int64
	Evaluations int64
}

// RunConcurrentS10 runs `workers` concurrent goroutines each executing `opsPerWorker`
// ZTA session steps and comparing P1_cara against the independent oracle.
func RunConcurrentS10(spec ztapolicy.Spec, workers, opsPerWorker int) ConcurrentResult {
	opol := oracle.DefaultPolicy()
	var wg sync.WaitGroup
	var mu sync.Mutex
	allLats := make([]int64, 0, workers*opsPerWorker)
	var totalMismatches int
	var totalEvals int64

	startAll := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
			op, sens := "write", "medium"
			if wid%3 == 0 {
				op, sens = "admin", "high"
			}
			m, pol, err := ztapolicy.BuildCSP(spec, op, sens)
			if err != nil {
				panic(err)
			}
			initObs := baseInitial(t0, op, sens, true)
			snap := secctx.NewSnapshot()
			trueObs := make(map[string]secctx.Observation, len(initObs))
			for k, o := range initObs {
				snap.Apply(k, o)
				trueObs[k] = o
			}
			eng := reevaluation.New(m, snap, pol, reevaluation.Config{
				FallbackRatio: 0.5,
				ActiveSession: true,
				Validator:     spec.Validator(),
			})

			lats := make([]int64, 0, opsPerWorker)
			mism := 0
			ver := uint64(1)
			now := t0
			for s := 0; s < opsPerWorker; s++ {
				now = now.Add(time.Second)
				ver++
				var sig reevaluation.Signal
				switch s % 10 {
				case 4:
					sig = reevaluation.Signal{Name: ztapolicy.VarNetwork, Obs: makeObs(ztapolicy.VarNetwork, "untrusted", secctx.Observed, now, ver, "net-sensor", 60*time.Second, true)}
				case 7:
					sig = reevaluation.Signal{Name: ztapolicy.VarBehavior, Obs: makeObs(ztapolicy.VarBehavior, "", secctx.Unknown, now, ver, "ueba", 60*time.Second, true)}
				case 8:
					sig = reevaluation.Signal{Name: ztapolicy.VarBehavior, Obs: makeObs(ztapolicy.VarBehavior, "normal", secctx.Observed, now, ver, "ueba", 60*time.Second, true)}
				default:
					sig = reevaluation.Signal{Name: ztapolicy.VarNetwork, Obs: makeObs(ztapolicy.VarNetwork, "trusted", secctx.Observed, now, ver, "net-sensor", 60*time.Second, true)}
				}
				trueObs[sig.Name] = sig.Obs

				ts := time.Now()
				got := eng.ApplyEvent(now, sig.Name, sig.Obs).Result.Decision
				lats = append(lats, time.Since(ts).Nanoseconds())

				want := oracle.Evaluate(opol, now, true, op, sens, trueObs).Decision
				if got.String() != want.String() {
					mism++
				}
			}

			mu.Lock()
			allLats = append(allLats, lats...)
			totalMismatches += mism
			totalEvals += int64(eng.Work().Evaluations)
			mu.Unlock()
		}(w)
	}
	wg.Wait()
	dur := time.Since(startAll)

	sort.Slice(allLats, func(i, j int) bool { return allLats[i] < allLats[j] })
	pct := func(p float64) int64 {
		if len(allLats) == 0 {
			return 0
		}
		idx := int(p * float64(len(allLats)-1))
		return allLats[idx]
	}
	return ConcurrentResult{
		Workers:     workers,
		TotalOps:    workers * opsPerWorker,
		Mismatches:  totalMismatches,
		Duration:    dur,
		Throughput:  float64(workers*opsPerWorker) / dur.Seconds(),
		MeanOpNs:    float64(dur.Nanoseconds()) * float64(workers) / float64(workers*opsPerWorker),
		P50LatNs:    pct(0.50),
		P95LatNs:    pct(0.95),
		P99LatNs:    pct(0.99),
		Evaluations: totalEvals,
	}
}
