package oracle_test

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"cara-zta/internal/oracle"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

var t0 = time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

// Cross-check the independent Oracle against both FullEngine (B3) and
// Engine (P1 CARA-ZTA) across randomized context states, freshness expiries,
// privilege levels, and multi-step sessions.
func TestOracleMatchesCSPAndIncremental(t *testing.T) {
	spec := ztapolicy.DefaultSpec()
	opol := oracle.DefaultPolicy()
	rng := rand.New(rand.NewSource(2026))

	ops := []string{"read", "write", "admin", "exec"}
	sens := []string{"low", "medium", "high", "invalid_sens"}
	statuses := []secctx.Status{secctx.Observed, secctx.Unknown, secctx.Stale, secctx.Invalid, secctx.Conflicting}

	valFor := func(name string, good bool) string {
		switch name {
		case ztapolicy.VarIdentity:
			if good {
				return "valid"
			}
			return "invalid"
		case ztapolicy.VarDevice:
			if good {
				return "compliant"
			}
			return "non-compliant"
		case ztapolicy.VarNetwork:
			if good {
				return "trusted"
			}
			return "untrusted"
		case ztapolicy.VarBehavior:
			if good {
				return "normal"
			}
			return "anomalous"
		case ztapolicy.VarSession:
			if good {
				return "active"
			}
			return "expired"
		case ztapolicy.VarSensitivity:
			if good {
				return "low"
			}
			return "invalid_sens"
		case ztapolicy.VarOperation:
			if good {
				return "read"
			}
			return "exec"
		}
		return ""
	}

	// 1. Static / initial request cross-check across 500 diverse combinations.
	for trial := 0; trial < 500; trial++ {
		op := ops[rng.Intn(len(ops))]
		sn := sens[rng.Intn(len(sens))]
		active := rng.Intn(2) == 0
		now := t0.Add(time.Duration(rng.Intn(120)) * time.Second)

		raw := map[string]secctx.Observation{}
		snap := secctx.NewSnapshot()
		vars := []string{
			ztapolicy.VarIdentity, ztapolicy.VarDevice, ztapolicy.VarNetwork,
			ztapolicy.VarBehavior, ztapolicy.VarSession, ztapolicy.VarSensitivity, ztapolicy.VarOperation,
		}
		for _, vn := range vars {
			st := statuses[rng.Intn(len(statuses))]
			if rng.Intn(2) == 0 {
				st = secctx.Observed // bias toward realistic mixes
			}
			val := valFor(vn, rng.Intn(4) != 0)
			if vn == ztapolicy.VarOperation && st == secctx.Observed && rng.Intn(2) == 0 {
				val = op
			}
			if vn == ztapolicy.VarSensitivity && st == secctx.Observed && rng.Intn(2) == 0 {
				val = sn
			}
			ts := t0
			fresh := time.Duration(0)
			if rng.Intn(3) == 0 {
				fresh = 45 * time.Second
			}
			o := secctx.Observation{
				Value:     val,
				Status:    st,
				Timestamp: ts,
				Version:   1,
				Source:    "test",
				Freshness: fresh,
			}
			raw[vn] = o
			snap.Apply(vn, o)
		}
		snap.Expire(now)

		m, pol, err := ztapolicy.BuildCSP(spec, op, sn)
		if err != nil {
			t.Fatal(err)
		}
		cfg := reevaluation.Config{FallbackRatio: 0.5, ActiveSession: active}
		inc := reevaluation.New(m, snap.Clone(), pol, cfg)
		full := reevaluation.NewFull(m, snap.Clone(), pol, cfg)

		gotInc := inc.Current()
		gotFull := full.Current()
		want := oracle.Evaluate(opol, now, active, op, sn, raw)

		if gotInc.Decision.String() != want.Decision.String() || gotFull.Decision.String() != want.Decision.String() {
			t.Fatalf("trial %d (op=%s sens=%s active=%v): inc=%s full=%s oracle=%s (%s)",
				trial, op, sn, active, gotInc.Decision, gotFull.Decision, want.Decision, want.Reason)
		}
		if math.Abs(gotInc.Coverage-want.Coverage) > 1e-9 && want.Decision == oracle.Allow {
			t.Fatalf("trial %d coverage mismatch: inc=%v oracle=%v", trial, gotInc.Coverage, want.Coverage)
		}
		if want.RiskAvailable && gotInc.RiskAvailable && math.Abs(gotInc.Risk-want.Risk) > 1e-9 {
			t.Fatalf("trial %d risk mismatch: inc=%v oracle=%v", trial, gotInc.Risk, want.Risk)
		}
	}

	// 2. Active session transitions with incremental propagation & Tick expiry.
	for _, profile := range []struct{ op, sens string }{{"read", "low"}, {"admin", "high"}} {
		m, pol, _ := ztapolicy.BuildCSP(spec, profile.op, profile.sens)
		raw := map[string]secctx.Observation{
			ztapolicy.VarIdentity:    {Value: "valid", Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "idp", Freshness: 30 * time.Second},
			ztapolicy.VarDevice:      {Value: "compliant", Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "edr", Freshness: 20 * time.Second},
			ztapolicy.VarNetwork:     {Value: "trusted", Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "net-sensor", Freshness: 30 * time.Second},
			ztapolicy.VarBehavior:    {Value: "normal", Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "ueba", Freshness: 30 * time.Second},
			ztapolicy.VarSession:     {Value: "active", Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "session-mgr", Freshness: 30 * time.Second},
			ztapolicy.VarSensitivity: {Value: profile.sens, Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "catalog"},
			ztapolicy.VarOperation:   {Value: profile.op, Status: secctx.Observed, Timestamp: t0, Version: 1, Source: "gateway"},
		}
		snap := secctx.NewSnapshot()
		for k, o := range raw {
			snap.Apply(k, o)
		}
		cfg := reevaluation.Config{FallbackRatio: 0.5, ActiveSession: true}
		inc := reevaluation.New(m, snap, pol, cfg)
		ver := uint64(1)
		now := t0
		vars := []string{ztapolicy.VarIdentity, ztapolicy.VarDevice, ztapolicy.VarNetwork, ztapolicy.VarBehavior, ztapolicy.VarSession}

		for step := 0; step < 100; step++ {
			now = now.Add(5 * time.Second)
			ver++
			vn := vars[rng.Intn(len(vars))]
			st := secctx.Observed
			switch rng.Intn(6) {
			case 0:
				st = secctx.Unknown
			case 1:
				st = secctx.Invalid
			}
			o := secctx.Observation{
				Value:     valFor(vn, rng.Intn(3) != 0),
				Status:    st,
				Timestamp: now,
				Version:   ver,
				Source:    "sim",
				Freshness: 20 * time.Second,
			}
			raw[vn] = o
			rep := inc.ApplyEvent(now, vn, o)
			want := oracle.Evaluate(opol, now, true, profile.op, profile.sens, raw)
			if rep.Result.Decision.String() != want.Decision.String() {
				t.Fatalf("%s/%s step %d: inc=%s oracle=%s (%s)", profile.op, profile.sens, step, rep.Result.Decision, want.Decision, want.Reason)
			}
		}
	}
}
