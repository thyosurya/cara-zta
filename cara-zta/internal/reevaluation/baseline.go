package reevaluation

import (
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/secctx"
)

// Reevaluator is the common interface so baselines and CARA-ZTA run identical workloads.
type Reevaluator interface {
	ApplyEvent(now time.Time, name string, o secctx.Observation) Report
	ApplyBatch(now time.Time, batch []Signal) Report
	Tick(now time.Time) Report
	Current() authorization.Result
	States() []csp.Tri
	Work() csp.Stats
}

func (e *Engine) Work() csp.Stats { return e.Total }

// FullEngine is baseline B2/B3. In this prototype "event-driven full policy
// reevaluation" (B2) and "full CSP solving" (B3) are the same procedure: every
// accepted event triggers evaluation of all constraints with the same model,
// policy, and event validation as P1. They are therefore merged (plan §9.2 note);
// the only difference from P1 is the absence of dependency-aware selection.
type FullEngine struct {
	model     *csp.Model
	snap      *secctx.Snapshot
	state     []csp.Tri
	policy    authorization.Policy
	cfg       Config
	conflicts *secctx.ConflictDetector
	Total     csp.Stats
}

func NewFull(m *csp.Model, snap *secctx.Snapshot, p authorization.Policy, cfg Config) *FullEngine {
	cd := newConflictDetector(snap, cfg.ConflictWindow)
	e := &FullEngine{model: m, snap: snap, policy: p, cfg: cfg, conflicts: cd}
	var s csp.Stats
	e.state, s = m.Full(snap)
	e.Total.Add(s)
	return e
}

func (e *FullEngine) decide() authorization.Result {
	r := authorization.Decide(e.model, e.state, e.policy, e.snap.Version)
	if e.cfg.ActiveSession && r.Decision == authorization.Reevaluate {
		r.Decision = authorization.Suspend
	}
	return r
}

func (e *FullEngine) Current() authorization.Result { return e.decide() }
func (e *FullEngine) States() []csp.Tri             { return append([]csp.Tri(nil), e.state...) }
func (e *FullEngine) Work() csp.Stats               { return e.Total }

func (e *FullEngine) ApplyEvent(now time.Time, name string, o secctx.Observation) Report {
	return e.ApplyBatch(now, []Signal{{name, o}})
}

func (e *FullEngine) ApplyBatch(now time.Time, batch []Signal) Report {
	changed, out, err := applySignals(e.snap, e.cfg.Validator, e.conflicts, now, batch)
	if len(changed) == 0 {
		return Report{Outcome: out, Err: err, Result: e.decide()}
	}
	rep := e.solve()
	rep.Err = err
	return rep
}

func (e *FullEngine) Tick(now time.Time) Report {
	if len(e.snap.Expire(now)) == 0 {
		return Report{Outcome: NoChange, Result: e.decide()}
	}
	return e.solve()
}

func (e *FullEngine) solve() Report {
	rep := Report{Outcome: Applied, Mode: ModeFull}
	e.state, rep.Stats = e.model.Full(e.snap)
	e.Total.Add(rep.Stats)
	rep.Result = e.decide()
	return rep
}

// StaticEngine is baseline B0 (plan §9.2): evaluates once at session start and
// never reevaluates on context events or time ticks. Included as a performance
// lower-bound and to quantify the exposure window without continuous reevaluation.
type StaticEngine struct {
	initial authorization.Result
	state   []csp.Tri
	Total   csp.Stats
}

func NewStatic(m *csp.Model, snap *secctx.Snapshot, p authorization.Policy, cfg Config) *StaticEngine {
	st, s := m.Full(snap)
	r := authorization.Decide(m, st, p, snap.Version)
	if cfg.ActiveSession && r.Decision == authorization.Reevaluate {
		r.Decision = authorization.Suspend
	}
	return &StaticEngine{initial: r, state: st, Total: s}
}

func (e *StaticEngine) Current() authorization.Result { return e.initial }
func (e *StaticEngine) States() []csp.Tri             { return append([]csp.Tri(nil), e.state...) }
func (e *StaticEngine) Work() csp.Stats               { return e.Total }

func (e *StaticEngine) ApplyEvent(now time.Time, name string, o secctx.Observation) Report {
	return e.ApplyBatch(now, []Signal{{name, o}})
}

func (e *StaticEngine) ApplyBatch(_ time.Time, _ []Signal) Report {
	return Report{Outcome: NoChange, Mode: ModeNone, Result: e.initial}
}

func (e *StaticEngine) Tick(_ time.Time) Report {
	return Report{Outcome: NoChange, Mode: ModeNone, Result: e.initial}
}

// PeriodicEngine is baseline B1 (plan §9.2): context changes are ingested into
// the snapshot as they arrive, but full CSP reevaluation only runs when the
// wall/logical clock crosses a fixed Interval boundary.
type PeriodicEngine struct {
	model     *csp.Model
	snap      *secctx.Snapshot
	state     []csp.Tri
	policy    authorization.Policy
	cfg       Config
	conflicts *secctx.ConflictDetector
	interval  time.Duration
	nextEval  time.Time
	Total     csp.Stats
}

func NewPeriodic(m *csp.Model, snap *secctx.Snapshot, p authorization.Policy, cfg Config, start time.Time, interval time.Duration) *PeriodicEngine {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	cd := newConflictDetector(snap, cfg.ConflictWindow)
	e := &PeriodicEngine{
		model:     m,
		snap:      snap,
		policy:    p,
		cfg:       cfg,
		conflicts: cd,
		interval:  interval,
		nextEval:  start.Add(interval),
	}
	var s csp.Stats
	e.state, s = m.Full(snap)
	e.Total.Add(s)
	return e
}

func (e *PeriodicEngine) decide() authorization.Result {
	r := authorization.Decide(e.model, e.state, e.policy, e.snap.Version)
	if e.cfg.ActiveSession && r.Decision == authorization.Reevaluate {
		r.Decision = authorization.Suspend
	}
	return r
}

func (e *PeriodicEngine) Current() authorization.Result { return e.decide() }
func (e *PeriodicEngine) States() []csp.Tri             { return append([]csp.Tri(nil), e.state...) }
func (e *PeriodicEngine) Work() csp.Stats               { return e.Total }

func (e *PeriodicEngine) ApplyEvent(now time.Time, name string, o secctx.Observation) Report {
	return e.ApplyBatch(now, []Signal{{name, o}})
}

func (e *PeriodicEngine) ApplyBatch(now time.Time, batch []Signal) Report {
	changed, out, err := applySignals(e.snap, e.cfg.Validator, e.conflicts, now, batch)
	if len(changed) == 0 && now.Before(e.nextEval) {
		return Report{Outcome: out, Err: err, Result: e.decide()}
	}
	if now.Before(e.nextEval) {
		return Report{Outcome: Applied, Mode: ModeNone, Result: e.decide()}
	}
	return e.periodicSolve(now)
}

func (e *PeriodicEngine) Tick(now time.Time) Report {
	if now.Before(e.nextEval) {
		return Report{Outcome: NoChange, Mode: ModeNone, Result: e.decide()}
	}
	return e.periodicSolve(now)
}

func (e *PeriodicEngine) periodicSolve(now time.Time) Report {
	e.snap.Expire(now)
	for !now.Before(e.nextEval) {
		e.nextEval = e.nextEval.Add(e.interval)
	}
	rep := Report{Outcome: Applied, Mode: ModeFull}
	e.state, rep.Stats = e.model.Full(e.snap)
	e.Total.Add(rep.Stats)
	rep.Result = e.decide()
	return rep
}

var (
	_ Reevaluator = (*Engine)(nil)
	_ Reevaluator = (*FullEngine)(nil)
	_ Reevaluator = (*StaticEngine)(nil)
	_ Reevaluator = (*PeriodicEngine)(nil)
)
