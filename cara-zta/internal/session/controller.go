// Package session manages active Zero Trust sessions, decision versioning
// (V_c, V_p), PEP enforcement, and latency/resource metrics (plan §4.11, §7.4, §8).
package session

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"cara-zta/internal/audit"
	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

var (
	ErrSessionNotFound = errors.New("session: not found")
	ErrInvalidEngine   = errors.New("session: unknown engine kind")
)

type Config struct {
	Spec             ztapolicy.Spec
	EngineKind       string // P1_cara, B3_full, B1_per10s, B0_static
	FallbackRatio    float64
	DecisionTTL      time.Duration
	PeriodicInterval time.Duration
	ExtraVars        int
	ExtraConstraints int
	GraphSeed        int64
	Audit            audit.Logger
}

// DecisionRecord binds an authorization decision to (V_c, V_p, decidedAt, expiry) (§7.4).
type DecisionRecord struct {
	Decision       authorization.Decision `json:"decision"`
	Reason         string                 `json:"reason"`
	ContextVersion uint64                 `json:"context_version"`
	PolicyVersion  uint64                 `json:"policy_version"`
	DecidedAt      time.Time              `json:"decided_at"`
	Expiry         time.Time              `json:"expiry"`
	Risk           float64                `json:"risk"`
	RiskAvailable  bool                   `json:"risk_available"`
	Coverage       float64                `json:"coverage"`
}

// Breakdown isolates component-level latencies in nanoseconds (§10.2).
type Breakdown struct {
	ContextNs int64 `json:"context_ns"`
	SolverNs  int64 `json:"solver_ns"`
	StoreNs   int64 `json:"store_ns"`
	TotalNs   int64 `json:"total_ns"`
}

type CreateRequest struct {
	SessionID   string
	RequestID   string
	SubjectID   string
	ResourceID  string
	Operation   string
	Sensitivity string
	Signals     map[string]secctx.Observation
}

type CreateResponse struct {
	SessionID string         `json:"session_id"`
	Record    DecisionRecord `json:"record"`
	Breakdown Breakdown      `json:"breakdown"`
	Mode      string         `json:"mode"`
	Evals     int            `json:"evaluations"`
}

type EventResponse struct {
	SessionID string         `json:"session_id"`
	Outcome   string         `json:"outcome"`
	Err       string         `json:"error,omitempty"`
	Mode      string         `json:"mode"`
	Record    DecisionRecord `json:"record"`
	Breakdown Breakdown      `json:"breakdown"`
	Evals     int            `json:"evaluations"`
}

type EnforceResult struct {
	SessionID       string         `json:"session_id"`
	Allowed         bool           `json:"allowed"`
	VersionMismatch bool           `json:"version_mismatch"`
	Expired         bool           `json:"expired"`
	Record          DecisionRecord `json:"record"`
	Breakdown       Breakdown      `json:"breakdown"`
}

type MetricsSnapshot struct {
	EngineKind            string  `json:"engine"`
	PolicyVersion         uint64  `json:"policy_version"`
	ActiveSessions        int     `json:"active_sessions"`
	RequestsTotal         uint64  `json:"requests_total"`
	AuthorizationsTotal   uint64  `json:"authorizations_total"`
	EventsTotal           uint64  `json:"events_total"`
	EnforcementsTotal     uint64  `json:"enforcements_total"`
	EnforceAllowedTotal   uint64  `json:"enforce_allowed_total"`
	EnforceDeniedTotal    uint64  `json:"enforce_denied_total"`
	EnforceSuspendedTotal uint64  `json:"enforce_suspended_total"`
	VersionConflictsTotal uint64  `json:"version_conflicts_total"`
	InvalidEventsTotal    uint64  `json:"invalid_events_total"`
	RevocationsTotal      uint64  `json:"revocations_total"`
	EvaluationsTotal      uint64  `json:"evaluations_total"`
	FallbacksTotal        uint64  `json:"fallbacks_total"`
	ContextNsSum          uint64  `json:"context_ns_sum"`
	SolverNsSum           uint64  `json:"solver_ns_sum"`
	StoreNsSum            uint64  `json:"store_ns_sum"`
	CPUSecondsTotal       float64 `json:"cpu_seconds_total"`
	HeapAllocBytes        uint64  `json:"heap_alloc_bytes"`
	SysBytes              uint64  `json:"sys_bytes"`
	Goroutines            int     `json:"goroutines"`
}

type sessionEntry struct {
	mu          sync.Mutex
	id          string
	subjectID   string
	resourceID  string
	operation   string
	sensitivity string
	policyVer   uint64
	eng         reevaluation.Reevaluator
	incRef      *reevaluation.Engine
	last        DecisionRecord
	lastPrev    authorization.Decision
}

type modelKey struct {
	policyVer uint64
	priv      bool
}

type cachedModel struct {
	model *csp.Model
	pol   authorization.Policy
}

type Controller struct {
	cfg     Config
	audit   audit.Logger
	specMu  sync.RWMutex
	spec    ztapolicy.Spec
	val     *secctx.Validator
	models  map[modelKey]cachedModel
	sessMu  sync.RWMutex
	sess    map[string]*sessionEntry
	seqID   atomic.Uint64
	metrics struct {
		reqs, auths, events, enfs, enfAllow, enfDeny, enfSusp uint64
		verConf, invEv, revokes, evals, fallbacks             uint64
		ctxNs, solverNs, storeNs                              uint64
	}
}

func NewController(cfg Config) (*Controller, error) {
	if cfg.EngineKind == "" {
		cfg.EngineKind = "P1_cara"
	}
	switch cfg.EngineKind {
	case "P1_cara", "B3_full", "B1_per10s", "B0_static":
	default:
		return nil, fmt.Errorf("%w: %s", ErrInvalidEngine, cfg.EngineKind)
	}
	if cfg.FallbackRatio <= 0 {
		cfg.FallbackRatio = 0.5
	}
	if cfg.DecisionTTL <= 0 {
		cfg.DecisionTTL = 5 * time.Minute
	}
	if cfg.PeriodicInterval <= 0 {
		cfg.PeriodicInterval = 10 * time.Second
	}
	if cfg.GraphSeed == 0 {
		cfg.GraphSeed = 42
	}
	if cfg.Audit == nil {
		cfg.Audit = audit.NopLogger{}
	}
	c := &Controller{
		cfg:    cfg,
		audit:  cfg.Audit,
		spec:   cfg.Spec,
		val:    cfg.Spec.Validator(),
		models: make(map[modelKey]cachedModel),
		sess:   make(map[string]*sessionEntry),
	}
	return c, nil
}

func (c *Controller) getModel(op, sens string) (*csp.Model, authorization.Policy, uint64, *secctx.Validator, time.Duration, error) {
	c.specMu.RLock()
	spec := c.spec
	val := c.val
	priv := ztapolicy.IsPrivileged(op, sens)
	k := modelKey{policyVer: spec.PolicyVersion, priv: priv}
	cm, ok := c.models[k]
	c.specMu.RUnlock()
	if ok {
		return cm.model, cm.pol, spec.PolicyVersion, val, spec.ConflictWindow, nil
	}

	c.specMu.Lock()
	defer c.specMu.Unlock()
	k = modelKey{policyVer: c.spec.PolicyVersion, priv: ztapolicy.IsPrivileged(op, sens)}
	if cm, ok = c.models[k]; ok {
		return cm.model, cm.pol, c.spec.PolicyVersion, c.val, c.spec.ConflictWindow, nil
	}
	m, pol, err := ztapolicy.BuildExtendedCSP(c.spec, op, sens, c.cfg.ExtraVars, c.cfg.ExtraConstraints, c.cfg.GraphSeed)
	if err != nil {
		return nil, authorization.Policy{}, 0, nil, 0, err
	}
	c.models[k] = cachedModel{model: m, pol: pol}
	return m, pol, c.spec.PolicyVersion, c.val, c.spec.ConflictWindow, nil
}

// BumpPolicyVersion increments PolicyVersion (V_p) so existing cached decisions
// fail version-consistency validation until re-authorized (§7.4).
func (c *Controller) BumpPolicyVersion() uint64 {
	c.specMu.Lock()
	defer c.specMu.Unlock()
	c.spec.PolicyVersion++
	c.val = c.spec.Validator()
	return c.spec.PolicyVersion
}

func (c *Controller) PolicyVersion() uint64 {
	c.specMu.RLock()
	defer c.specMu.RUnlock()
	return c.spec.PolicyVersion
}

func outcomeString(o reevaluation.Outcome) string {
	switch o {
	case reevaluation.Applied:
		return "APPLIED"
	case reevaluation.IgnoredOld:
		return "IGNORED_OLD"
	case reevaluation.Rejected:
		return "REJECTED"
	default:
		return "NO_CHANGE"
	}
}

func modeString(m reevaluation.Mode) string {
	switch m {
	case reevaluation.ModeIncremental:
		return "INCREMENTAL"
	case reevaluation.ModeFull:
		return "FULL"
	default:
		return "NONE"
	}
}

func (c *Controller) recordFromAuth(r authorization.Result, now time.Time) DecisionRecord {
	return DecisionRecord{
		Decision:       r.Decision,
		Reason:         r.Reason,
		ContextVersion: r.ContextVersion,
		PolicyVersion:  r.PolicyVersion,
		DecidedAt:      now,
		Expiry:         now.Add(c.cfg.DecisionTTL),
		Risk:           r.Risk,
		RiskAvailable:  r.RiskAvailable,
		Coverage:       r.Coverage,
	}
}

// CreateSession validates initial observations, solves the CSP, and opens an active session.
func (c *Controller) CreateSession(now time.Time, req CreateRequest) (CreateResponse, error) {
	tTotal := time.Now()
	atomic.AddUint64(&c.metrics.reqs, 1)
	atomic.AddUint64(&c.metrics.auths, 1)

	if now.IsZero() {
		now = time.Now().UTC()
	}
	sid := req.SessionID
	if sid == "" {
		sid = fmt.Sprintf("sess-%d", c.seqID.Add(1))
	}

	tCtx := time.Now()
	m, pol, pVer, val, cw, err := c.getModel(req.Operation, req.Sensitivity)
	if err != nil {
		return CreateResponse{}, err
	}
	snap := secctx.NewSnapshot()
	for i := 0; i < c.cfg.ExtraVars; i++ {
		name := fmt.Sprintf("attr_%d", i)
		if _, exists := req.Signals[name]; !exists {
			snap.Apply(name, secctx.Observation{
				Value: "ok", Status: secctx.Observed, Timestamp: now, Version: 1, Source: "attr-store",
			})
		}
	}
	var integrityErr error
	for name, o := range req.Signals {
		if err := val.Validate(now, name, o); err != nil {
			integrityErr = err
			// Mark invalid signal explicitly in snapshot so hard constraint denies (§5.4 step 2-3).
			snap.Apply(name, secctx.Observation{Status: secctx.Invalid, Version: maxUint64(o.Version, 1), Timestamp: now, Source: o.Source})
			continue
		}
		snap.Apply(name, o)
	}
	snap.Expire(now)
	ctxNs := time.Since(tCtx).Nanoseconds()

	tSolve := time.Now()
	rcfg := reevaluation.Config{
		FallbackRatio:  c.cfg.FallbackRatio,
		ActiveSession:  true,
		Validator:      val,
		ConflictWindow: cw,
	}
	var eng reevaluation.Reevaluator
	var inc *reevaluation.Engine
	switch c.cfg.EngineKind {
	case "P1_cara":
		inc = reevaluation.New(m, snap, pol, rcfg)
		eng = inc
	case "B3_full":
		eng = reevaluation.NewFull(m, snap, pol, rcfg)
	case "B1_per10s":
		eng = reevaluation.NewPeriodic(m, snap, pol, rcfg, now, c.cfg.PeriodicInterval)
	case "B0_static":
		eng = reevaluation.NewStatic(m, snap, pol, rcfg)
	}
	res := eng.Current()
	if integrityErr != nil && res.Decision == authorization.Allow {
		res.Decision = authorization.Deny
		res.Reason = "signal integrity check failed: " + integrityErr.Error()
	}
	rec := c.recordFromAuth(res, now)
	solverNs := time.Since(tSolve).Nanoseconds()
	evals := eng.Work().Evaluations

	tStore := time.Now()
	entry := &sessionEntry{
		id:          sid,
		subjectID:   req.SubjectID,
		resourceID:  req.ResourceID,
		operation:   req.Operation,
		sensitivity: req.Sensitivity,
		policyVer:   pVer,
		eng:         eng,
		incRef:      inc,
		last:        rec,
		lastPrev:    rec.Decision,
	}
	c.sessMu.Lock()
	c.sess[sid] = entry
	c.sessMu.Unlock()

	c.audit.Log(audit.Entry{
		Timestamp:      now,
		EventType:      "INITIAL_AUTH",
		SessionID:      sid,
		RequestID:      req.RequestID,
		SubjectID:      req.SubjectID,
		ResourceID:     req.ResourceID,
		Operation:      req.Operation,
		Decision:       rec.Decision.String(),
		Reason:         rec.Reason,
		Mode:           "FULL",
		Outcome:        "APPLIED",
		ContextVersion: rec.ContextVersion,
		PolicyVersion:  rec.PolicyVersion,
		Risk:           rec.Risk,
		RiskAvailable:  rec.RiskAvailable,
		Coverage:       rec.Coverage,
		Evaluations:    evals,
		SolverNs:       solverNs,
	})
	storeNs := time.Since(tStore).Nanoseconds()
	totalNs := time.Since(tTotal).Nanoseconds()

	atomic.AddUint64(&c.metrics.evals, uint64(evals))
	atomic.AddUint64(&c.metrics.ctxNs, uint64(ctxNs))
	atomic.AddUint64(&c.metrics.solverNs, uint64(solverNs))
	atomic.AddUint64(&c.metrics.storeNs, uint64(storeNs))

	return CreateResponse{
		SessionID: sid,
		Record:    rec,
		Breakdown: Breakdown{ContextNs: ctxNs, SolverNs: solverNs, StoreNs: storeNs, TotalNs: totalNs},
		Mode:      "FULL",
		Evals:     evals,
	}, nil
}

// ApplyContextEvent routes a validated signal batch to an active session.
func (c *Controller) ApplyContextEvent(now time.Time, sessionID string, batch []reevaluation.Signal) (EventResponse, error) {
	tTotal := time.Now()
	atomic.AddUint64(&c.metrics.reqs, 1)
	atomic.AddUint64(&c.metrics.events, 1)

	if now.IsZero() {
		now = time.Now().UTC()
	}

	tStore0 := time.Now()
	c.sessMu.RLock()
	entry, ok := c.sess[sessionID]
	c.sessMu.RUnlock()
	if !ok {
		return EventResponse{}, ErrSessionNotFound
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	storeNs := time.Since(tStore0).Nanoseconds()

	prevFB := 0
	if entry.incRef != nil {
		prevFB = entry.incRef.Fallbacks
	}

	tSolve := time.Now()
	var rep reevaluation.Report
	if len(batch) == 0 {
		rep = entry.eng.Tick(now)
	} else {
		rep = entry.eng.ApplyBatch(now, batch)
	}
	solverNs := time.Since(tSolve).Nanoseconds()

	if entry.incRef != nil {
		if df := entry.incRef.Fallbacks - prevFB; df > 0 {
			atomic.AddUint64(&c.metrics.fallbacks, uint64(df))
		}
	}
	if rep.Outcome == reevaluation.Rejected {
		atomic.AddUint64(&c.metrics.invEv, 1)
	}

	tStore1 := time.Now()
	rec := c.recordFromAuth(rep.Result, now)
	if entry.lastPrev == authorization.Allow && rec.Decision != authorization.Allow {
		atomic.AddUint64(&c.metrics.revokes, 1)
	}
	entry.lastPrev = rec.Decision
	entry.last = rec

	errStr := ""
	if rep.Err != nil {
		errStr = rep.Err.Error()
	}
	c.audit.Log(audit.Entry{
		Timestamp:      now,
		EventType:      "CONTEXT_EVENT",
		SessionID:      sessionID,
		SubjectID:      entry.subjectID,
		ResourceID:     entry.resourceID,
		Operation:      entry.operation,
		Decision:       rec.Decision.String(),
		Reason:         rec.Reason,
		Mode:           modeString(rep.Mode),
		Outcome:        outcomeString(rep.Outcome),
		ContextVersion: rec.ContextVersion,
		PolicyVersion:  rec.PolicyVersion,
		Risk:           rec.Risk,
		RiskAvailable:  rec.RiskAvailable,
		Coverage:       rec.Coverage,
		Evaluations:    rep.Stats.Evaluations,
		SolverNs:       solverNs,
	})
	storeNs += time.Since(tStore1).Nanoseconds()
	totalNs := time.Since(tTotal).Nanoseconds()

	atomic.AddUint64(&c.metrics.evals, uint64(rep.Stats.Evaluations))
	atomic.AddUint64(&c.metrics.solverNs, uint64(solverNs))
	atomic.AddUint64(&c.metrics.storeNs, uint64(storeNs))

	return EventResponse{
		SessionID: sessionID,
		Outcome:   outcomeString(rep.Outcome),
		Err:       errStr,
		Mode:      modeString(rep.Mode),
		Record:    rec,
		Breakdown: Breakdown{SolverNs: solverNs, StoreNs: storeNs, TotalNs: totalNs},
		Evals:     rep.Stats.Evaluations,
	}, nil
}

// Enforce implements the PEP gate: rejects expired decisions, stale signals,
// and (V_c, V_p) version mismatches (§4.11, §7.4).
func (c *Controller) Enforce(now time.Time, sessionID string, expectedVc, expectedVp uint64) (EnforceResult, error) {
	tTotal := time.Now()
	atomic.AddUint64(&c.metrics.reqs, 1)
	atomic.AddUint64(&c.metrics.enfs, 1)

	if now.IsZero() {
		now = time.Now().UTC()
	}

	tStore0 := time.Now()
	c.sessMu.RLock()
	entry, ok := c.sess[sessionID]
	c.sessMu.RUnlock()
	if !ok {
		return EnforceResult{}, ErrSessionNotFound
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	storeNs := time.Since(tStore0).Nanoseconds()

	currentVp := c.PolicyVersion()
	preTickExpired := !now.Before(entry.last.Expiry)

	prevFB := 0
	if entry.incRef != nil {
		prevFB = entry.incRef.Fallbacks
	}
	tSolve := time.Now()
	// Check passive expiry (freshness Delta) right before allowing protected access.
	rep := entry.eng.Tick(now)
	if entry.incRef != nil {
		if df := entry.incRef.Fallbacks - prevFB; df > 0 {
			atomic.AddUint64(&c.metrics.fallbacks, uint64(df))
		}
	}
	if rep.Outcome == reevaluation.Applied {
		entry.last = c.recordFromAuth(rep.Result, now)
		if entry.lastPrev == authorization.Allow && entry.last.Decision != authorization.Allow {
			atomic.AddUint64(&c.metrics.revokes, 1)
		}
		entry.lastPrev = entry.last.Decision
		atomic.AddUint64(&c.metrics.evals, uint64(rep.Stats.Evaluations))
	}
	solverNs := time.Since(tSolve).Nanoseconds()

	rec := entry.last
	res := EnforceResult{SessionID: sessionID, Record: rec, Expired: preTickExpired}

	if entry.policyVer != currentVp || (expectedVp != 0 && expectedVp != currentVp) {
		res.VersionMismatch = true
	}
	if expectedVc != 0 && expectedVc != rec.ContextVersion {
		res.VersionMismatch = true
	}

	switch {
	case rec.Decision == authorization.Deny:
		res.Allowed = false
		atomic.AddUint64(&c.metrics.enfDeny, 1)
		if res.VersionMismatch {
			atomic.AddUint64(&c.metrics.verConf, 1)
		}
	case rec.Decision == authorization.Suspend:
		res.Allowed = false
		atomic.AddUint64(&c.metrics.enfSusp, 1)
		if res.VersionMismatch {
			atomic.AddUint64(&c.metrics.verConf, 1)
		}
	case res.VersionMismatch:
		res.Allowed = false
		res.Record.Decision = authorization.Reevaluate
		if entry.policyVer != currentVp || (expectedVp != 0 && expectedVp != currentVp) {
			res.Record.Reason = "policy version mismatch; reevaluation required"
		} else {
			res.Record.Reason = "context version mismatch; stale decision rejected"
		}
		atomic.AddUint64(&c.metrics.verConf, 1)
	case res.Expired:
		res.Allowed = false
		res.Record.Decision = authorization.Reevaluate
		res.Record.Reason = "decision expired; reevaluation required"
		atomic.AddUint64(&c.metrics.enfSusp, 1)
	case rec.Decision == authorization.Allow:
		res.Allowed = true
		atomic.AddUint64(&c.metrics.enfAllow, 1)
	default:
		res.Allowed = false
		atomic.AddUint64(&c.metrics.enfSusp, 1)
	}

	tStore1 := time.Now()
	c.audit.Log(audit.Entry{
		Timestamp:      now,
		EventType:      "PEP_ENFORCE",
		SessionID:      sessionID,
		SubjectID:      entry.subjectID,
		ResourceID:     entry.resourceID,
		Operation:      entry.operation,
		Decision:       res.Record.Decision.String(),
		Reason:         res.Record.Reason,
		ContextVersion: res.Record.ContextVersion,
		PolicyVersion:  res.Record.PolicyVersion,
		Risk:           res.Record.Risk,
		RiskAvailable:  res.Record.RiskAvailable,
		Coverage:       res.Record.Coverage,
		Evaluations:    rep.Stats.Evaluations,
		SolverNs:       solverNs,
	})
	storeNs += time.Since(tStore1).Nanoseconds()
	totalNs := time.Since(tTotal).Nanoseconds()

	res.Breakdown = Breakdown{SolverNs: solverNs, StoreNs: storeNs, TotalNs: totalNs}
	atomic.AddUint64(&c.metrics.solverNs, uint64(solverNs))
	atomic.AddUint64(&c.metrics.storeNs, uint64(storeNs))
	return res, nil
}

func (c *Controller) GetSession(sessionID string) (DecisionRecord, bool) {
	c.sessMu.RLock()
	entry, ok := c.sess[sessionID]
	c.sessMu.RUnlock()
	if !ok {
		return DecisionRecord{}, false
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	return entry.last, true
}

func (c *Controller) Metrics() MetricsSnapshot {
	c.sessMu.RLock()
	nSess := len(c.sess)
	c.sessMu.RUnlock()

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	return MetricsSnapshot{
		EngineKind:            c.cfg.EngineKind,
		PolicyVersion:         c.PolicyVersion(),
		ActiveSessions:        nSess,
		RequestsTotal:         atomic.LoadUint64(&c.metrics.reqs),
		AuthorizationsTotal:   atomic.LoadUint64(&c.metrics.auths),
		EventsTotal:           atomic.LoadUint64(&c.metrics.events),
		EnforcementsTotal:     atomic.LoadUint64(&c.metrics.enfs),
		EnforceAllowedTotal:   atomic.LoadUint64(&c.metrics.enfAllow),
		EnforceDeniedTotal:    atomic.LoadUint64(&c.metrics.enfDeny),
		EnforceSuspendedTotal: atomic.LoadUint64(&c.metrics.enfSusp),
		VersionConflictsTotal: atomic.LoadUint64(&c.metrics.verConf),
		InvalidEventsTotal:    atomic.LoadUint64(&c.metrics.invEv),
		RevocationsTotal:      atomic.LoadUint64(&c.metrics.revokes),
		EvaluationsTotal:      atomic.LoadUint64(&c.metrics.evals),
		FallbacksTotal:        atomic.LoadUint64(&c.metrics.fallbacks),
		ContextNsSum:          atomic.LoadUint64(&c.metrics.ctxNs),
		SolverNsSum:           atomic.LoadUint64(&c.metrics.solverNs),
		StoreNsSum:            atomic.LoadUint64(&c.metrics.storeNs),
		CPUSecondsTotal:       processCPUSeconds(),
		HeapAllocBytes:        ms.HeapAlloc,
		SysBytes:              ms.Sys,
		Goroutines:            runtime.NumGoroutine(),
	}
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}
