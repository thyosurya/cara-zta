package session

import (
	"testing"
	"time"

	"cara-zta/internal/audit"
	"cara-zta/internal/authorization"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

var hmacKey = []byte("session-test-key")

func signedSignals(ts time.Time, op, sens string) map[string]secctx.Observation {
	mk := func(name, val string, fresh time.Duration, src string) secctx.Observation {
		o := secctx.Observation{
			Value: val, Status: secctx.Observed, Timestamp: ts,
			Version: 1, Source: src, Freshness: fresh,
		}
		o.MAC = secctx.SignObservation(hmacKey, name, o)
		return o
	}
	return map[string]secctx.Observation{
		ztapolicy.VarIdentity:    mk(ztapolicy.VarIdentity, "valid", 60*time.Second, "idp"),
		ztapolicy.VarDevice:      mk(ztapolicy.VarDevice, "compliant", 30*time.Second, "edr"),
		ztapolicy.VarNetwork:     mk(ztapolicy.VarNetwork, "trusted", 60*time.Second, "net-sensor"),
		ztapolicy.VarBehavior:    mk(ztapolicy.VarBehavior, "normal", 60*time.Second, "ueba"),
		ztapolicy.VarSession:     mk(ztapolicy.VarSession, "active", 60*time.Second, "session-mgr"),
		ztapolicy.VarSensitivity: mk(ztapolicy.VarSensitivity, sens, 0, "catalog"),
		ztapolicy.VarOperation:   mk(ztapolicy.VarOperation, op, 0, "gateway"),
	}
}

func newTestController(t *testing.T, al audit.Logger) *Controller {
	t.Helper()
	spec := ztapolicy.DefaultSpec()
	spec.HMACKey = hmacKey
	c, err := NewController(Config{
		Spec:             spec,
		EngineKind:       "P1_cara",
		DecisionTTL:      2 * time.Minute,
		ExtraVars:        20,
		ExtraConstraints: 40,
		Audit:            al,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestVersionConsistencyExpiryAndStaleEnforce(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	al := audit.NewMemoryLogger()
	c := newTestController(t, al)

	cr, err := c.CreateSession(t0, CreateRequest{
		SessionID:   "s1",
		RequestID:   "r1",
		SubjectID:   "alice",
		ResourceID:  "orders-db",
		Operation:   "write",
		Sensitivity: "medium",
		Signals:     signedSignals(t0, "write", "medium"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if cr.Record.Decision != authorization.Allow {
		t.Fatalf("expected ALLOW, got %+v", cr.Record)
	}
	vc1, vp1 := cr.Record.ContextVersion, cr.Record.PolicyVersion

	// Valid enforcement matching (V_c, V_p).
	enf, err := c.Enforce(t0.Add(5*time.Second), "s1", vc1, vp1)
	if err != nil || !enf.Allowed {
		t.Fatalf("expected allowed, got %+v err=%v", enf, err)
	}

	// Context change advances V_c -> old V_c must be rejected by PEP.
	netObs := secctx.Observation{
		Value: "untrusted", Status: secctx.Observed, Timestamp: t0.Add(10 * time.Second),
		Version: 2, Source: "net-sensor", Freshness: 60 * time.Second,
	}
	netObs.MAC = secctx.SignObservation(hmacKey, ztapolicy.VarNetwork, netObs)
	evRep, err := c.ApplyContextEvent(t0.Add(10*time.Second), "s1", []reevaluation.Signal{{Name: ztapolicy.VarNetwork, Obs: netObs}})
	if err != nil {
		t.Fatal(err)
	}
	if evRep.Record.ContextVersion <= vc1 || evRep.Record.Decision != authorization.Allow {
		t.Fatalf("expected incremented V_c and ALLOW (risk 33.3<=40), got %+v", evRep)
	}

	staleVcEnf, _ := c.Enforce(t0.Add(11*time.Second), "s1", vc1, vp1)
	if staleVcEnf.Allowed || !staleVcEnf.VersionMismatch {
		t.Fatalf("PEP must reject old V_c=%d when current=%d: %+v", vc1, evRep.Record.ContextVersion, staleVcEnf)
	}

	// Device goes stale at t0 + 35s (>30s freshness) -> Enforce triggers Tick and suspends!
	staleEnf, _ := c.Enforce(t0.Add(35*time.Second), "s1", evRep.Record.ContextVersion, vp1)
	if staleEnf.Allowed || staleEnf.Record.Decision != authorization.Suspend {
		t.Fatalf("PEP must suspend when device posture expired: %+v", staleEnf)
	}

	// Decision TTL expiry at t0 + 3m.
	expEnf, _ := c.Enforce(t0.Add(3*time.Minute), "s1", 0, vp1)
	if expEnf.Allowed || !expEnf.Expired {
		t.Fatalf("PEP must reject expired decision: %+v", expEnf)
	}

	// Policy version bump -> old V_p rejected.
	newVp := c.BumpPolicyVersion()
	if newVp != vp1+1 {
		t.Fatalf("unexpected policy version %d", newVp)
	}
	vpEnf, _ := c.Enforce(t0.Add(12*time.Second), "s1", 0, vp1)
	if vpEnf.Allowed || !vpEnf.VersionMismatch {
		t.Fatalf("PEP must reject old policy version: %+v", vpEnf)
	}

	if len(al.Entries()) < 5 {
		t.Fatalf("expected audit entries logged, got %d", len(al.Entries()))
	}
}

func TestInitialIntegrityFailureDenies(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	c := newTestController(t, nil)
	sigs := signedSignals(t0, "read", "low")
	tampered := sigs[ztapolicy.VarIdentity]
	tampered.MAC = "deadbeef"
	sigs[ztapolicy.VarIdentity] = tampered

	cr, err := c.CreateSession(t0, CreateRequest{
		SessionID: "bad-init", Operation: "read", Sensitivity: "low", Signals: sigs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cr.Record.Decision != authorization.Deny {
		t.Fatalf("invalid initial MAC must DENY, got %+v", cr.Record)
	}
}

func TestEnforceTickCountsFallbacks(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	spec := ztapolicy.DefaultSpec()
	spec.HMACKey = hmacKey
	// Tiny FallbackRatio so expiring device posture triggers ClosureBound fallback inside Enforce Tick.
	c, err := NewController(Config{
		Spec:          spec,
		EngineKind:    "P1_cara",
		FallbackRatio: 0.01,
		DecisionTTL:   5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	cr, err := c.CreateSession(t0, CreateRequest{
		SessionID: "s-fb", Operation: "write", Sensitivity: "medium",
		Signals: signedSignals(t0, "write", "medium"),
	})
	if err != nil {
		t.Fatal(err)
	}
	enf, err := c.Enforce(t0.Add(35*time.Second), "s-fb", cr.Record.ContextVersion, cr.Record.PolicyVersion)
	if err != nil {
		t.Fatal(err)
	}
	if enf.Allowed || enf.Record.Decision != authorization.Suspend {
		t.Fatalf("expected SUSPEND on stale device, got %+v", enf)
	}
	if got := c.Metrics().FallbacksTotal; got < 1 {
		t.Fatalf("expected FallbacksTotal >= 1 from Enforce Tick fallback, got %d", got)
	}
}
