package reevaluation

import (
	"sort"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/dependency"
	"cara-zta/internal/secctx"
)

// Variant selects which CARA-ZTA mechanisms are active (plan §12).
//
//   - UseGraph:       reevaluate only Closure(changed) from the dependency graph;
//     otherwise every trigger causes a full solve.
//   - UnknownTrigger: a signal moving to UNKNOWN/STALE/INVALID/CONFLICTING (including
//     expiry by time) triggers reevaluation. Without it only an OBSERVED value change
//     (or recovery to OBSERVED) triggers; non-observed transitions are silently
//     skipped, so cached statuses can stay TRUE (fail-open). This is the safety
//     contribution being ablated.
//   - Prune:          status-change-pruned propagation (incremental solving) instead of
//     re-evaluating the whole closure region.
//
// All variants use the same FallbackRule/ratio (ClosureBound) when UseGraph is set.
type Variant struct {
	Name                            string
	UseGraph, UnknownTrigger, Prune bool
}

var (
	A0 = Variant{Name: "A0", UseGraph: false, UnknownTrigger: false, Prune: false}
	A1 = Variant{Name: "A1", UseGraph: true, UnknownTrigger: false, Prune: false}
	A2 = Variant{Name: "A2", UseGraph: true, UnknownTrigger: true, Prune: false}
	A3 = Variant{Name: "A3", UseGraph: true, UnknownTrigger: true, Prune: true}
)

type AblationEngine struct {
	v         Variant
	model     *csp.Model
	graph     *dependency.Graph
	snap      *secctx.Snapshot
	state     []csp.Tri
	policy    authorization.Policy
	cfg       Config
	conflicts *secctx.ConflictDetector

	Total     csp.Stats
	Fallbacks int
}

func NewAblation(m *csp.Model, snap *secctx.Snapshot, p authorization.Policy, cfg Config, v Variant) *AblationEngine {
	if cfg.FallbackRatio <= 0 {
		cfg.FallbackRatio = 0.5
	}
	cd := newConflictDetector(snap, cfg.ConflictWindow)
	e := &AblationEngine{v: v, model: m, graph: dependency.Build(m), snap: snap, policy: p, cfg: cfg, conflicts: cd}
	var s csp.Stats
	e.state, s = m.Full(snap)
	e.Total.Add(s)
	return e
}

func (e *AblationEngine) decide() authorization.Result {
	r := authorization.Decide(e.model, e.state, e.policy, e.snap.Version)
	if e.cfg.ActiveSession && r.Decision == authorization.Reevaluate {
		r.Decision = authorization.Suspend
	}
	return r
}

func (e *AblationEngine) Current() authorization.Result { return e.decide() }
func (e *AblationEngine) States() []csp.Tri             { return append([]csp.Tri(nil), e.state...) }
func (e *AblationEngine) Work() csp.Stats               { return e.Total }

func (e *AblationEngine) ApplyEvent(now time.Time, name string, o secctx.Observation) Report {
	return e.ApplyBatch(now, []Signal{{name, o}})
}

func (e *AblationEngine) Tick(now time.Time) Report {
	exp := e.snap.Expire(now)
	if len(exp) == 0 || !e.v.UnknownTrigger {
		return Report{Outcome: NoChange, Result: e.decide()}
	}
	return e.recompute(exp)
}

func (e *AblationEngine) ApplyBatch(now time.Time, batch []Signal) Report {
	var trig []string
	applied := false
	var firstErr error
	for _, s := range batch {
		if err := e.cfg.Validator.Validate(now, s.Name, s.Obs); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		o := s.Obs
		if !e.snap.IsNewer(s.Name, o.Version) {
			continue
		}
		if e.conflicts != nil {
			e.conflicts.SeedIfUnseen(s.Name, e.snap.Get(s.Name))
			o = e.conflicts.Observe(s.Name, o)
		}
		old := e.snap.Get(s.Name)
		if !e.snap.Apply(s.Name, o) {
			continue
		}
		applied = true
		valueChange := o.Status == secctx.Observed && (old.Status != secctx.Observed || old.Value != o.Value)
		if e.v.UnknownTrigger || valueChange {
			trig = append(trig, s.Name)
		}
	}
	exp := e.snap.Expire(now)
	if !applied {
		if e.v.UnknownTrigger && len(exp) > 0 {
			rep := e.recompute(exp)
			rep.Err = firstErr
			return rep
		}
		out := IgnoredOld
		if firstErr != nil {
			out = Rejected
		}
		return Report{Outcome: out, Err: firstErr, Result: e.decide()}
	}
	if e.v.UnknownTrigger {
		trig = append(trig, exp...)
	}
	if len(trig) == 0 {
		return Report{Outcome: Applied, Err: firstErr, Mode: ModeNone, Result: e.decide()}
	}
	rep := e.recompute(trig)
	rep.Err = firstErr
	return rep
}

func (e *AblationEngine) recompute(trig []string) Report {
	rep := Report{Outcome: Applied}
	full := !e.v.UseGraph
	var closure []int
	if e.v.UseGraph {
		for _, v := range trig {
			if !e.graph.Knows(v) {
				full = true
			}
		}
		closure = e.graph.Closure(trig)
		if float64(len(closure)) > e.cfg.FallbackRatio*float64(e.model.Len()) {
			full = true
		}
	}
	switch {
	case full:
		rep.Mode = ModeFull
		if e.v.UseGraph {
			e.Fallbacks++
		}
		e.state, rep.Stats = e.model.Full(e.snap)
	case e.v.Prune:
		rep.Mode = ModeIncremental
		rep.Stats = e.model.Propagate(e.snap, e.state, e.graph.Direct(trig))
	default: // whole closure region, dependencies first, no pruning
		rep.Mode = ModeIncremental
		sort.Slice(closure, func(a, b int) bool { return e.model.Rank(closure[a]) < e.model.Rank(closure[b]) })
		for _, i := range closure {
			nv := e.model.Eval(i, e.snap, e.state)
			rep.Stats.Evaluations++
			if nv != e.state[i] {
				e.state[i] = nv
				rep.Stats.StatusChanges++
			}
		}
	}
	e.Total.Add(rep.Stats)
	rep.Result = e.decide()
	return rep
}

var _ Reevaluator = (*AblationEngine)(nil)
