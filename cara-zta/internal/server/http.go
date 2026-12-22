// Package server exposes the HTTP PDP/PEP authorization API and Prometheus/JSON metrics (plan §8).
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/session"
)

type Server struct {
	ctrl *session.Controller
	mux  *http.ServeMux
}

func New(ctrl *session.Controller) *Server {
	s := &Server{ctrl: ctrl, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetricsJSON)
	s.mux.HandleFunc("GET /metrics/prom", s.handleMetricsProm)
	s.mux.HandleFunc("POST /api/v1/authorize", s.handleAuthorize)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/events", s.handleEvents)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/enforce", s.handleEnforce)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}", s.handleGetSession)
	s.mux.HandleFunc("POST /api/v1/policy/bump", s.handleBumpPolicy)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

type SignalDTO struct {
	Name        string `json:"name,omitempty"`
	Value       string `json:"value"`
	Status      string `json:"status"`
	Timestamp   string `json:"timestamp,omitempty"`
	Version     uint64 `json:"version"`
	Source      string `json:"source"`
	FreshnessMs int64  `json:"freshness_ms,omitempty"`
	MAC         string `json:"mac,omitempty"`
}

func parseStatus(st string) secctx.Status {
	switch strings.ToUpper(strings.TrimSpace(st)) {
	case "OBSERVED":
		return secctx.Observed
	case "STALE":
		return secctx.Stale
	case "INVALID":
		return secctx.Invalid
	case "CONFLICTING":
		return secctx.Conflicting
	default:
		return secctx.Unknown
	}
}

func toObservation(d SignalDTO, fallbackNow time.Time) (secctx.Observation, error) {
	ts := fallbackNow
	if d.Timestamp != "" {
		parsed, err := time.Parse(time.RFC3339Nano, d.Timestamp)
		if err != nil {
			return secctx.Observation{}, err
		}
		ts = parsed
	}
	return secctx.Observation{
		Value:     d.Value,
		Status:    parseStatus(d.Status),
		Timestamp: ts,
		Version:   d.Version,
		Source:    d.Source,
		Freshness: time.Duration(d.FreshnessMs) * time.Millisecond,
		MAC:       d.MAC,
	}, nil
}

type AuthorizePayload struct {
	SessionID           string               `json:"session_id"`
	RequestID           string               `json:"request_id"`
	SubjectID           string               `json:"subject_id"`
	ResourceID          string               `json:"resource_id"`
	Operation           string               `json:"operation"`
	ResourceSensitivity string               `json:"resource_sensitivity"`
	Timestamp           string               `json:"timestamp,omitempty"`
	Signals             map[string]SignalDTO `json:"signals"`
}

type EventsPayload struct {
	Timestamp string      `json:"timestamp,omitempty"`
	Events    []SignalDTO `json:"events"`
}

type EnforcePayload struct {
	Timestamp              string `json:"timestamp,omitempty"`
	ExpectedContextVersion uint64 `json:"expected_context_version,omitempty"`
	ExpectedPolicyVersion  uint64 `json:"expected_policy_version,omitempty"`
}

func parseReqTime(ts string) (time.Time, error) {
	if ts == "" {
		return time.Now().UTC(), nil
	}
	return time.Parse(time.RFC3339Nano, ts)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func setBreakdownHeaders(w http.ResponseWriter, b session.Breakdown, r session.DecisionRecord) {
	h := w.Header()
	h.Set("X-Cara-Context-Ns", strconv.FormatInt(b.ContextNs, 10))
	h.Set("X-Cara-Solver-Ns", strconv.FormatInt(b.SolverNs, 10))
	h.Set("X-Cara-Store-Ns", strconv.FormatInt(b.StoreNs, 10))
	h.Set("X-Cara-Total-Ns", strconv.FormatInt(b.TotalNs, 10))
	h.Set("X-Cara-Decision", r.Decision.String())
	h.Set("X-Cara-Context-Version", strconv.FormatUint(r.ContextVersion, 10))
	h.Set("X-Cara-Policy-Version", strconv.FormatUint(r.PolicyVersion, 10))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleMetricsJSON(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.ctrl.Metrics())
}

func (s *Server) handleMetricsProm(w http.ResponseWriter, _ *http.Request) {
	m := s.ctrl.Metrics()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE cara_active_sessions gauge\ncara_active_sessions %d\n", m.ActiveSessions)
	fmt.Fprintf(w, "# TYPE cara_requests_total counter\ncara_requests_total %d\n", m.RequestsTotal)
	fmt.Fprintf(w, "# TYPE cara_authorizations_total counter\ncara_authorizations_total %d\n", m.AuthorizationsTotal)
	fmt.Fprintf(w, "# TYPE cara_events_total counter\ncara_events_total %d\n", m.EventsTotal)
	fmt.Fprintf(w, "# TYPE cara_enforcements_total counter\ncara_enforcements_total %d\n", m.EnforcementsTotal)
	fmt.Fprintf(w, "# TYPE cara_enforce_allowed_total counter\ncara_enforce_allowed_total %d\n", m.EnforceAllowedTotal)
	fmt.Fprintf(w, "# TYPE cara_enforce_denied_total counter\ncara_enforce_denied_total %d\n", m.EnforceDeniedTotal)
	fmt.Fprintf(w, "# TYPE cara_enforce_suspended_total counter\ncara_enforce_suspended_total %d\n", m.EnforceSuspendedTotal)
	fmt.Fprintf(w, "# TYPE cara_version_conflicts_total counter\ncara_version_conflicts_total %d\n", m.VersionConflictsTotal)
	fmt.Fprintf(w, "# TYPE cara_revocations_total counter\ncara_revocations_total %d\n", m.RevocationsTotal)
	fmt.Fprintf(w, "# TYPE cara_evaluations_total counter\ncara_evaluations_total %d\n", m.EvaluationsTotal)
	fmt.Fprintf(w, "# TYPE cara_fallbacks_total counter\ncara_fallbacks_total %d\n", m.FallbacksTotal)
	fmt.Fprintf(w, "# TYPE cara_solver_duration_ns_sum counter\ncara_solver_duration_ns_sum %d\n", m.SolverNsSum)
	fmt.Fprintf(w, "# TYPE cara_cpu_seconds_total counter\ncara_cpu_seconds_total %.6f\n", m.CPUSecondsTotal)
	fmt.Fprintf(w, "# TYPE cara_heap_alloc_bytes gauge\ncara_heap_alloc_bytes %d\n", m.HeapAllocBytes)
	fmt.Fprintf(w, "# TYPE cara_sys_bytes gauge\ncara_sys_bytes %d\n", m.SysBytes)
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	var p AuthorizePayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	now, err := parseReqTime(p.Timestamp)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sigs := make(map[string]secctx.Observation, len(p.Signals))
	for k, d := range p.Signals {
		o, err := toObservation(d, now)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		sigs[k] = o
	}
	resp, err := s.ctrl.CreateSession(now, session.CreateRequest{
		SessionID:   p.SessionID,
		RequestID:   p.RequestID,
		SubjectID:   p.SubjectID,
		ResourceID:  p.ResourceID,
		Operation:   p.Operation,
		Sensitivity: p.ResourceSensitivity,
		Signals:     sigs,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	setBreakdownHeaders(w, resp.Breakdown, resp.Record)
	code := http.StatusOK
	switch resp.Record.Decision {
	case authorization.Deny:
		code = http.StatusForbidden
	case authorization.Suspend, authorization.Reevaluate:
		code = http.StatusLocked
	}
	writeJSON(w, code, resp)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var p EventsPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	now, err := parseReqTime(p.Timestamp)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	batch := make([]reevaluation.Signal, len(p.Events))
	for i, d := range p.Events {
		o, err := toObservation(d, now)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		batch[i] = reevaluation.Signal{Name: d.Name, Obs: o}
	}
	resp, err := s.ctrl.ApplyContextEvent(now, id, batch)
	if errors.Is(err, session.ErrSessionNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	setBreakdownHeaders(w, resp.Breakdown, resp.Record)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleEnforce(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var p EnforcePayload
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	now, err := parseReqTime(p.Timestamp)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.ctrl.Enforce(now, id, p.ExpectedContextVersion, p.ExpectedPolicyVersion)
	if errors.Is(err, session.ErrSessionNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	setBreakdownHeaders(w, res.Breakdown, res.Record)
	code := http.StatusOK
	switch {
	case res.VersionMismatch:
		code = http.StatusConflict
	case !res.Allowed && res.Record.Decision == authorization.Deny:
		code = http.StatusForbidden
	case !res.Allowed:
		code = http.StatusLocked
	}
	writeJSON(w, code, res)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok := s.ctrl.GetSession(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleBumpPolicy(w http.ResponseWriter, _ *http.Request) {
	vp := s.ctrl.BumpPolicyVersion()
	writeJSON(w, http.StatusOK, map[string]uint64{"policy_version": vp})
}
