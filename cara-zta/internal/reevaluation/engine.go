// Package reevaluation implements event-driven, dependency-aware incremental
// reevaluation with full-solve fallback (plan §5.5, 6.3, 6.4).
package reevaluation

import (
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/dependency"
	"cara-zta/internal/secctx"
)

type Outcome uint8

const (
	Applied    Outcome = iota
	IgnoredOld         // duplicate or out-of-order event; state untouched
	Rejected           // failed validation; state untouched
	NoChange
)

type Mode uint8

const (
	ModeNone Mode = iota
	ModeIncremental
	ModeFull
)

// FallbackRule selects how incremental mode decides to give up.
type FallbackRule uint8

const (
	// ClosureBound: full solve if |Closure(changed)| > ratio*|C| (static upper bound).
	ClosureBound FallbackRule = iota
	// WorkBudget: try propagation, full solve if it needs more than ratio*|C| evaluations
	// (wasted work is counted in Stats).
	WorkBudget
)

type Config struct {
	// FallbackRatio: threshold fraction of |C| used by FallbackRule. Fix before experiments.
	FallbackRatio float64
	Rule          FallbackRule
	// ActiveSession converts REEVALUATE into SUSPEND of sensitive operations.
	ActiveSession bool
	// Validator enforces provenance, MAC integrity, and clock-skew rules when non-nil.
	Validator *secctx.Validator
	// ConflictWindow, when > 0, marks disagreeing multi-source observations as Conflicting.
	ConflictWindow time.Duration
}

type Report struct {
	Outcome Outcome
	Err     error
	Mode    Mode
	Result  authorization.Result
	Stats   csp.Stats
}

type Engine struct {
	model     *csp.Model
	graph     *dependency.Graph
	snap      *secctx.Snapshot
	state     []csp.Tri
	policy    authorization.Policy
	cfg       Config
	conflicts *secctx.ConflictDetector

	Total     csp.Stats // cumulative solver work
	Fallbacks int
}

// New runs the initial full solve over snap (which the engine takes ownership of).
func New(m *csp.Model, snap *secctx.Snapshot, p authorization.Policy, cfg Config) *Engine {
	if cfg.FallbackRatio <= 0 {
		cfg.FallbackRatio = 0.5
	}
	cd := newConflictDetector(snap, cfg.ConflictWindow)
	e := &Engine{model: m, graph: dependency.Build(m), snap: snap, policy: p, cfg: cfg, conflicts: cd}
	var s csp.Stats
	e.state, s = m.Full(snap)
	e.Total.Add(s)
	return e
}

func (e *Engine) decide() authorization.Result {
	r := authorization.Decide(e.model, e.state, e.policy, e.snap.Version)
	if e.cfg.ActiveSession && r.Decision == authorization.Reevaluate {
		r.Decision = authorization.Suspend
	}
	return r
}

func (e *Engine) Current() authorization.Result { return e.decide() }

// States returns a copy of constraint statuses.
func (e *Engine) States() []csp.Tri { return append([]csp.Tri(nil), e.state...) }

// ApplyEvent validates and applies one signal change, then reevaluates the
// affected region. Signals that went stale by `now` are folded into the same pass.
func (e *Engine) ApplyEvent(now time.Time, name string, o secctx.Observation) Report {
	return e.ApplyBatch(now, []Signal{{name, o}})
}

// ApplyBatch applies several signal changes as one atomic context update and
// reevaluates once. Invalid or old signals are skipped individually.
func (e *Engine) ApplyBatch(now time.Time, batch []Signal) Report {
	changed, out, err := applySignals(e.snap, e.cfg.Validator, e.conflicts, now, batch)
	if len(changed) == 0 {
		return Report{Outcome: out, Err: err, Result: e.decide()}
	}
	rep := e.recompute(changed)
	rep.Err = err
	return rep
}

// Tick expires stale signals as time passes (no event needed).
func (e *Engine) Tick(now time.Time) Report {
	changed := e.snap.Expire(now)
	if len(changed) == 0 {
		return Report{Outcome: NoChange, Result: e.decide()}
	}
	return e.recompute(changed)
}

func (e *Engine) recompute(changed []string) Report {
	rep := Report{Outcome: Applied}
	complete := true
	for _, v := range changed {
		if !e.graph.Knows(v) {
			complete = false // dependency metadata incomplete -> conservative full solve
		}
	}
	limit := e.cfg.FallbackRatio * float64(e.model.Len())
	full := !complete
	if complete && e.cfg.Rule == ClosureBound {
		full = float64(len(e.graph.Closure(changed))) > limit
	}
	if !full && e.cfg.Rule == WorkBudget {
		s, ok := e.model.PropagateBudget(e.snap, e.state, e.graph.Direct(changed), int(limit))
		rep.Stats = s
		full = !ok
	} else if !full {
		rep.Stats = e.model.Propagate(e.snap, e.state, e.graph.Direct(changed))
	}
	if full {
		rep.Mode = ModeFull
		e.Fallbacks++
		var fs csp.Stats
		e.state, fs = e.model.Full(e.snap)
		rep.Stats.Add(fs)
	} else {
		rep.Mode = ModeIncremental
	}
	e.Total.Add(rep.Stats)
	rep.Result = e.decide()
	return rep
}
