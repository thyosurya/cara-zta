package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cara-zta/internal/session"
	"cara-zta/internal/ztapolicy"
)

func doJSON(t *testing.T, srv http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestHTTPAuthorizationLifecycle(t *testing.T) {
	spec := ztapolicy.DefaultSpec()
	ctrl, err := session.NewController(session.Config{
		Spec:             spec,
		EngineKind:       "P1_cara",
		ExtraVars:        20,
		ExtraConstraints: 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(ctrl)

	if rec := doJSON(t, srv, "GET", "/healthz", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz code=%d", rec.Code)
	}

	ts := time.Now().UTC().Format(time.RFC3339Nano)
	authPayload := AuthorizePayload{
		SessionID:           "http-s1",
		RequestID:           "req-1",
		SubjectID:           "svc-a",
		ResourceID:          "svc-b",
		Operation:           "admin",
		ResourceSensitivity: "high",
		Timestamp:           ts,
		Signals: map[string]SignalDTO{
			"identity":             {Value: "valid", Status: "OBSERVED", Version: 1, Source: "idp", FreshnessMs: 60000},
			"device":               {Value: "compliant", Status: "OBSERVED", Version: 1, Source: "edr", FreshnessMs: 60000},
			"network":              {Value: "trusted", Status: "OBSERVED", Version: 1, Source: "net-sensor", FreshnessMs: 60000},
			"behavior":             {Value: "normal", Status: "OBSERVED", Version: 1, Source: "ueba", FreshnessMs: 60000},
			"session":              {Value: "active", Status: "OBSERVED", Version: 1, Source: "session-mgr", FreshnessMs: 60000},
			"resource_sensitivity": {Value: "high", Status: "OBSERVED", Version: 1, Source: "catalog"},
			"operation":            {Value: "admin", Status: "OBSERVED", Version: 1, Source: "gateway"},
		},
	}

	rec := doJSON(t, srv, "POST", "/api/v1/authorize", authPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize want 200 got %d: %s", rec.Code, rec.Body.String())
	}
	var cr session.CreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cr); err != nil {
		t.Fatal(err)
	}

	// Valid enforce
	enf := doJSON(t, srv, "POST", "/api/v1/sessions/http-s1/enforce", EnforcePayload{
		ExpectedContextVersion: cr.Record.ContextVersion,
		ExpectedPolicyVersion:  cr.Record.PolicyVersion,
	})
	if enf.Code != http.StatusOK {
		t.Fatalf("enforce want 200 got %d: %s", enf.Code, enf.Body.String())
	}
	if enf.Header().Get("X-Cara-Solver-Ns") == "" {
		t.Fatal("missing latency breakdown header")
	}

	// Event degrades network -> privileged access becomes DENY -> enforce returns 403
	evRec := doJSON(t, srv, "POST", "/api/v1/sessions/http-s1/events", EventsPayload{
		Events: []SignalDTO{{
			Name: "network", Value: "untrusted", Status: "OBSERVED", Version: 2, Source: "net-sensor", FreshnessMs: 60000,
		}},
	})
	if evRec.Code != http.StatusOK {
		t.Fatalf("events want 200 got %d", evRec.Code)
	}
	if got := doJSON(t, srv, "POST", "/api/v1/sessions/http-s1/enforce", nil); got.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden after hard violation, got %d", got.Code)
	}

	// Old V_c rejected with 409 Conflict
	if got := doJSON(t, srv, "POST", "/api/v1/sessions/http-s1/enforce", EnforcePayload{
		ExpectedContextVersion: cr.Record.ContextVersion,
	}); got.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on old V_c, got %d", got.Code)
	}

	// Prometheus metrics check
	prom := doJSON(t, srv, "GET", "/metrics/prom", nil)
	if prom.Code != http.StatusOK || !strings.Contains(prom.Body.String(), "cara_evaluations_total") {
		t.Fatalf("unexpected prom metrics: %d %s", prom.Code, prom.Body.String())
	}
}
