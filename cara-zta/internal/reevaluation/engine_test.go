package reevaluation

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/secctx"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func okAll(vals map[string]string) bool {
	for _, v := range vals {
		if v != "ok" {
			return false
		}
	}
	return true
}

func obs(v string, ver uint64) secctx.Observation {
	return secctx.Observation{Value: v, Status: secctx.Observed, Timestamp: t0, Version: ver, Source: "t"}
}

// Gate-2 style safety tests on a small hand-written model.
func smallModel(t *testing.T) *csp.Model {
	m, err := csp.NewModel(1, []csp.Constraint{
		{ID: "h_identity", Scope: []string{"identity"}, Hard: true, Pred: okAll},
		{ID: "h_device", Scope: []string{"device"}, Hard: true, Pred: okAll},
		{ID: "h_admin", Scope: []string{"identity", "session"}, Hard: true, DependsOn: []string{"h_identity"}, Pred: okAll},
		{ID: "s_net", Scope: []string{"network"}, Weight: 1, Pred: okAll},
		{ID: "s_beh", Scope: []string{"behavior"}, Weight: 1, Pred: okAll},
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func fullSnap() *secctx.Snapshot {
	s := secctx.NewSnapshot()
	for i, n := range []string{"identity", "device", "session", "network", "behavior"} {
		s.Apply(n, obs("ok", uint64(i+1)))
	}
	return s
}

var pol = authorization.Policy{RiskThreshold: 50, MinCoverage: 0.5}

func TestAllowWhenEverythingObservedOK(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	if d := e.Current().Decision; d != authorization.Allow {
		t.Fatalf("want ALLOW got %v", d)
	}
}

func TestUnknownRequiredNeverAllows(t *testing.T) {
	m := smallModel(t)
	s := fullSnap()
	e := New(m, s, pol, Config{ActiveSession: true})
	rep := e.ApplyEvent(t0, "device", secctx.Observation{Status: secctx.Unknown, Version: 100})
	if rep.Result.Decision != authorization.Suspend {
		t.Fatalf("want SUSPEND got %v", rep.Result.Decision)
	}
	// Missing signal at start is also never allow.
	e2 := New(m, secctx.NewSnapshot(), pol, Config{})
	if e2.Current().Decision == authorization.Allow {
		t.Fatal("empty context must not allow")
	}
}

func TestInvalidHardDenies(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	rep := e.ApplyEvent(t0, "identity", secctx.Observation{Status: secctx.Invalid, Version: 100})
	if rep.Result.Decision != authorization.Deny {
		t.Fatalf("want DENY got %v", rep.Result.Decision)
	}
}

func TestLowRiskCannotCompensateHardViolation(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	rep := e.ApplyEvent(t0, "device", obs("bad", 100))
	if rep.Result.Decision != authorization.Deny || rep.Result.Risk != 0 {
		t.Fatalf("got %+v", rep.Result)
	}
}

func TestStaleViaTickSuspends(t *testing.T) {
	s := secctx.NewSnapshot()
	for i, n := range []string{"identity", "device", "session", "network", "behavior"} {
		o := obs("ok", uint64(i+1))
		if n == "device" {
			o.Freshness = time.Minute
		}
		s.Apply(n, o)
	}
	e := New(smallModel(t), s, pol, Config{ActiveSession: true})
	if rep := e.Tick(t0.Add(30 * time.Second)); rep.Outcome != NoChange {
		t.Fatal("should still be fresh")
	}
	rep := e.Tick(t0.Add(2 * time.Minute))
	if rep.Result.Decision != authorization.Suspend {
		t.Fatalf("want SUSPEND got %v", rep.Result.Decision)
	}
}

func TestStaleOnArrivalIsNotTrusted(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	o := obs("ok", 100)
	o.Freshness = time.Second
	rep := e.ApplyEvent(t0.Add(time.Hour), "device", o)
	if rep.Result.Decision == authorization.Allow {
		t.Fatal("stale-on-arrival signal must not allow")
	}
}

func TestOutOfOrderAndDuplicateIgnored(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	e.ApplyEvent(t0, "device", obs("bad", 50))
	if rep := e.ApplyEvent(t0, "device", obs("ok", 40)); rep.Outcome != IgnoredOld {
		t.Fatal("older event must be ignored")
	}
	if rep := e.ApplyEvent(t0, "device", obs("ok", 50)); rep.Outcome != IgnoredOld {
		t.Fatal("duplicate must be ignored")
	}
	if e.Current().Decision != authorization.Deny {
		t.Fatal("replay must not restore access")
	}
}

func TestInvalidEventRejected(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{})
	bad := secctx.Observation{Value: "ok", Status: secctx.Observed, Version: 99} // no source/timestamp
	if rep := e.ApplyEvent(t0, "device", bad); rep.Outcome != Rejected {
		t.Fatal("unauthenticated observation must be rejected")
	}
}

func TestConflictSeededFromInitialSnapshotSuspends(t *testing.T) {
	s := fullSnap()
	devInit := obs("ok", 1)
	devInit.Source = "edr"
	devInit.Version = 10
	s.Apply("device", devInit)

	e := New(smallModel(t), s, pol, Config{
		ActiveSession:  true,
		ConflictWindow: 10 * time.Second,
	})
	mdm := secctx.Observation{
		Value:     "bad",
		Status:    secctx.Observed,
		Timestamp: t0.Add(5 * time.Second),
		Version:   11,
		Source:    "mdm",
	}
	rep := e.ApplyEvent(t0.Add(5*time.Second), "device", mdm)
	if rep.Result.Decision != authorization.Suspend {
		t.Fatalf("contradicting initial snapshot within ConflictWindow must SUSPEND, got %v", rep.Result.Decision)
	}
}

func TestSoftCoverageAndRisk(t *testing.T) {
	s := fullSnap()
	e := New(smallModel(t), s, pol, Config{})
	// one soft violated of two => risk 50, not > 50 => allow
	if r := e.ApplyEvent(t0, "network", obs("bad", 100)).Result; r.Decision != authorization.Allow || r.Risk != 50 {
		t.Fatalf("got %+v", r)
	}
	// both soft unknown => coverage 0 => not allow (risk unavailable, not 0)
	e.ApplyEvent(t0, "network", secctx.Observation{Status: secctx.Unknown, Version: 101})
	r := e.ApplyEvent(t0, "behavior", secctx.Observation{Status: secctx.Unknown, Version: 101}).Result
	if r.Decision == authorization.Allow || r.RiskAvailable {
		t.Fatalf("got %+v", r)
	}
}

func TestDependencyPropagation(t *testing.T) {
	e := New(smallModel(t), fullSnap(), pol, Config{FallbackRatio: 1})
	rep := e.ApplyEvent(t0, "identity", obs("bad", 100))
	if rep.Mode != ModeIncremental {
		t.Fatal("expected incremental")
	}
	// h_identity and h_admin (depends on it) both false
	for _, id := range []string{"h_identity", "h_admin"} {
		i, _ := smallModel(t).Index(id)
		if e.States()[i] != csp.False {
			t.Fatalf("%s should be FALSE", id)
		}
	}
}

// Randomised equivalence: incremental state must always equal a fresh full solve.
func TestIncrementalEqualsFull(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		rng := rand.New(rand.NewSource(seed))
		nv, nc := 20, 60
		vars := make([]string, nv)
		for i := range vars {
			vars[i] = fmt.Sprintf("v%d", i)
		}
		cs := make([]csp.Constraint, nc)
		for i := range cs {
			k := 1 + rng.Intn(3)
			scope := make([]string, k)
			for j := range scope {
				scope[j] = vars[rng.Intn(nv)]
			}
			c := csp.Constraint{ID: fmt.Sprintf("c%d", i), Scope: scope, Hard: rng.Intn(3) == 0, Weight: float64(1 + rng.Intn(3)), Pred: okAll}
			if i > 0 && rng.Intn(4) == 0 {
				c.DependsOn = []string{fmt.Sprintf("c%d", rng.Intn(i))}
			}
			cs[i] = c
		}
		m, err := csp.NewModel(1, cs)
		if err != nil {
			t.Fatal(err)
		}
		snap := secctx.NewSnapshot()
		ver := map[string]uint64{}
		for _, v := range vars {
			ver[v]++
			o := obs("ok", ver[v])
			o.Freshness = time.Duration(1+rng.Intn(50)) * time.Second
			snap.Apply(v, o)
		}
		p := authorization.Policy{RiskThreshold: 40, MinCoverage: 0.3}
		e := New(m, snap, p, Config{FallbackRatio: 0.6, ActiveSession: seed%2 == 0, Rule: FallbackRule(seed / 2 % 2)})
		now := t0
		for step := 0; step < 300; step++ {
			now = now.Add(time.Duration(rng.Intn(3)) * time.Second)
			v := vars[rng.Intn(nv)]
			ver[v]++
			if rng.Intn(8) == 0 {
				ver[v] -= 2 // sometimes replay an old version
				if ver[v] == 0 {
					ver[v] = 1
				}
			}
			o := obs([]string{"ok", "ok", "bad"}[rng.Intn(3)], ver[v])
			o.Timestamp = now
			o.Freshness = time.Duration(1+rng.Intn(50)) * time.Second
			switch rng.Intn(10) {
			case 0:
				o = secctx.Observation{Status: secctx.Unknown, Version: ver[v]}
			case 1:
				o = secctx.Observation{Status: secctx.Invalid, Version: ver[v]}
			case 2:
				o = secctx.Observation{Status: secctx.Conflicting, Version: ver[v]}
			}
			if rng.Intn(5) == 0 {
				e.Tick(now)
			}
			rep := e.ApplyEvent(now, v, o)

			want, _ := m.Full(e.snap)
			got := e.States()
			for i := range want {
				if want[i] != got[i] {
					t.Fatalf("seed %d step %d: constraint %s incr=%v full=%v (mode %v)", seed, step, m.Constraints[i].ID, got[i], want[i], rep.Mode)
				}
			}
			wd := authorization.Decide(m, want, p, e.snap.Version)
			if e.cfg.ActiveSession && wd.Decision == authorization.Reevaluate {
				wd.Decision = authorization.Suspend
			}
			if rep.Result.Decision != wd.Decision {
				t.Fatalf("seed %d step %d: decision mismatch", seed, step)
			}
		}
	}
}

// Locality: a single local change should cost far fewer evaluations than a full solve.
func TestLocalChangeCheaperThanFull(t *testing.T) {
	nc := 200
	cs := make([]csp.Constraint, nc)
	snap := secctx.NewSnapshot()
	for i := 0; i < nc; i++ {
		v := fmt.Sprintf("v%d", i)
		cs[i] = csp.Constraint{ID: fmt.Sprintf("c%d", i), Scope: []string{v}, Hard: i%2 == 0, Weight: 1, Pred: okAll}
		snap.Apply(v, obs("ok", 1))
	}
	m, _ := csp.NewModel(1, cs)
	e := New(m, snap, pol, Config{})
	rep := e.ApplyEvent(t0, "v7", obs("bad", 2))
	if rep.Mode != ModeIncremental || rep.Stats.Evaluations != 1 {
		t.Fatalf("mode=%v evals=%d", rep.Mode, rep.Stats.Evaluations)
	}
}

func TestFallbackWhenRegionLarge(t *testing.T) {
	cs := []csp.Constraint{}
	snap := secctx.NewSnapshot()
	snap.Apply("g", obs("ok", 1))
	for i := 0; i < 10; i++ {
		cs = append(cs, csp.Constraint{ID: fmt.Sprintf("c%d", i), Scope: []string{"g"}, Hard: true, Pred: okAll})
	}
	m, _ := csp.NewModel(1, cs)
	e := New(m, snap, pol, Config{FallbackRatio: 0.5})
	if rep := e.ApplyEvent(t0, "g", obs("bad", 2)); rep.Mode != ModeFull || e.Fallbacks != 1 {
		t.Fatalf("expected fallback, mode=%v", rep.Mode)
	}
}

func TestModelRejectsCycleAndUnknownDep(t *testing.T) {
	p := func(map[string]string) bool { return true }
	if _, err := csp.NewModel(1, []csp.Constraint{
		{ID: "a", Hard: true, DependsOn: []string{"b"}, Pred: p},
		{ID: "b", Hard: true, DependsOn: []string{"a"}, Pred: p},
	}); err == nil {
		t.Fatal("cycle must be rejected")
	}
	if _, err := csp.NewModel(1, []csp.Constraint{{ID: "a", DependsOn: []string{"zz"}, Pred: p}}); err == nil {
		t.Fatal("unknown dep must be rejected")
	}
}

func TestBatchEqualsFull(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		rng := rand.New(rand.NewSource(seed))
		cs := make([]csp.Constraint, 40)
		for i := range cs {
			cs[i] = csp.Constraint{ID: fmt.Sprintf("c%d", i), Hard: i%3 == 0, Weight: 1, Pred: okAll,
				Scope: []string{fmt.Sprintf("v%d", rng.Intn(12)), fmt.Sprintf("v%d", rng.Intn(12))}}
			if i > 0 && rng.Intn(3) == 0 {
				cs[i].DependsOn = []string{fmt.Sprintf("c%d", rng.Intn(i))}
			}
		}
		m, _ := csp.NewModel(1, cs)
		mk := func() *secctx.Snapshot {
			s := secctx.NewSnapshot()
			for i := 0; i < 12; i++ {
				s.Apply(fmt.Sprintf("v%d", i), obs("ok", 1))
			}
			return s
		}
		for _, rule := range []FallbackRule{ClosureBound, WorkBudget} {
			e := New(m, mk(), pol, Config{FallbackRatio: 0.4, Rule: rule})
			f := NewFull(m, mk(), pol, Config{})
			for step := uint64(2); step < 100; step++ {
				var b []Signal
				for _, i := range rng.Perm(12)[:1+rng.Intn(12)] {
					b = append(b, Signal{fmt.Sprintf("v%d", i), obs([]string{"ok", "bad"}[rng.Intn(2)], step)})
				}
				a, c := e.ApplyBatch(t0, b), f.ApplyBatch(t0, b)
				if a.Result.Decision != c.Result.Decision {
					t.Fatalf("seed %d rule %v step %d decision mismatch", seed, rule, step)
				}
				x, y := e.States(), f.States()
				for i := range x {
					if x[i] != y[i] {
						t.Fatalf("seed %d rule %v step %d state mismatch", seed, rule, step)
					}
				}
			}
		}
	}
}

func TestReplayDoesNotPoisonConflictDetector(t *testing.T) {
	s := fullSnap()
	edr1 := secctx.Observation{Value: "ok", Status: secctx.Observed, Timestamp: t0, Version: 10, Source: "edr"}
	s.Apply("device", edr1)

	e := New(smallModel(t), s, pol, Config{ActiveSession: true, ConflictWindow: 10 * time.Second})

	// 1. edr transitions device to "bad" at v=11.
	edr2 := secctx.Observation{Value: "bad", Status: secctx.Observed, Timestamp: t0.Add(2 * time.Second), Version: 11, Source: "edr"}
	if rep := e.ApplyEvent(t0.Add(2*time.Second), "device", edr2); rep.Result.Decision != authorization.Deny {
		t.Fatalf("expected DENY after edr=bad, got %v", rep.Result.Decision)
	}

	// 2. Attacker replays older valid edr observation (v=10, "ok") -> must be IgnoredOld and must NOT poison ConflictDetector.
	if rep := e.ApplyEvent(t0.Add(3*time.Second), "device", edr1); rep.Outcome != IgnoredOld {
		t.Fatalf("expected IgnoredOld on replay, got %v", rep.Outcome)
	}

	// 3. mdm confirms "bad" at v=12 within 10s -> agrees with edr v=11, must remain DENY (not spurious CONFLICTING/SUSPEND).
	mdm := secctx.Observation{Value: "bad", Status: secctx.Observed, Timestamp: t0.Add(4 * time.Second), Version: 12, Source: "mdm"}
	rep := e.ApplyEvent(t0.Add(4*time.Second), "device", mdm)
	if rep.Result.Decision != authorization.Deny {
		t.Fatalf("replay poisoned ConflictDetector: expected DENY, got %v", rep.Result.Decision)
	}
}

func TestApplyBatchExpiresStaleEvenWhenBatchRejected(t *testing.T) {
	s := secctx.NewSnapshot()
	for i, n := range []string{"identity", "device", "session", "network", "behavior"} {
		o := obs("ok", uint64(i+1))
		if n == "device" {
			o.Freshness = 30 * time.Second
		}
		s.Apply(n, o)
	}
	e := New(smallModel(t), s, pol, Config{ActiveSession: true})

	// At t0+35s device is stale; send a rejected observation (missing source/timestamp).
	bad := secctx.Observation{Value: "ok", Status: secctx.Observed, Version: 99}
	rep := e.ApplyEvent(t0.Add(35*time.Second), "network", bad)
	if rep.Result.Decision != authorization.Suspend {
		t.Fatalf("expected SUSPEND from passive expiry even when incoming batch rejected, got %v", rep.Result.Decision)
	}
	if rep.Err == nil {
		t.Fatal("expected validation error to be preserved on Report.Err")
	}
}
