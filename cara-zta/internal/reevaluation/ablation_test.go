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

// A2 and A3 (unknown trigger on) must always equal the full-solve oracle.
// A0/A1 (trigger off) may be unsafe; A3 must equal the production Engine.
func TestAblationVariants(t *testing.T) {
	for seed := int64(1); seed <= 15; seed++ {
		rng := rand.New(rand.NewSource(seed))
		nv, nc := 16, 40
		cs := make([]csp.Constraint, nc)
		for i := range cs {
			cs[i] = csp.Constraint{ID: fmt.Sprintf("c%d", i), Hard: i%3 == 0, Weight: 1, Pred: okAll,
				Scope: []string{fmt.Sprintf("v%d", rng.Intn(nv)), fmt.Sprintf("v%d", rng.Intn(nv))}}
			if i > 0 && rng.Intn(4) == 0 {
				cs[i].DependsOn = []string{fmt.Sprintf("c%d", rng.Intn(i))}
			}
		}
		m, _ := csp.NewModel(1, cs)
		mk := func() *secctx.Snapshot {
			s := secctx.NewSnapshot()
			for i := 0; i < nv; i++ {
				s.Apply(fmt.Sprintf("v%d", i), obs("ok", 1))
			}
			return s
		}
		p := authorization.Policy{RiskThreshold: 40, MinCoverage: 0.3}
		cfg := Config{FallbackRatio: 0.5, ActiveSession: true}
		oracle := NewFull(m, mk(), p, cfg)
		prod := New(m, mk(), p, cfg)
		eng := map[string]*AblationEngine{}
		for _, v := range []Variant{A0, A1, A2, A3} {
			eng[v.Name] = NewAblation(m, mk(), p, cfg, v)
		}
		unsafe := 0
		now := t0
		for step := uint64(2); step < 200; step++ {
			now = now.Add(time.Second)
			var b []Signal
			for _, i := range rng.Perm(nv)[:1+rng.Intn(4)] {
				o := obs([]string{"ok", "bad"}[rng.Intn(2)], step)
				o.Timestamp, o.Freshness = now, 10*time.Second
				switch rng.Intn(8) {
				case 0:
					o = secctx.Observation{Status: secctx.Unknown, Version: step}
				case 1:
					o = secctx.Observation{Status: secctx.Invalid, Version: step}
				}
				b = append(b, Signal{fmt.Sprintf("v%d", i), o})
			}
			want := oracle.ApplyBatch(now, b).Result.Decision
			if got := prod.ApplyBatch(now, b).Result.Decision; got != want {
				t.Fatalf("engine mismatch seed %d step %d", seed, step)
			}
			for name, e := range eng {
				got := e.ApplyBatch(now, b).Result.Decision
				if (name == "A2" || name == "A3") && got != want {
					t.Fatalf("%s must equal oracle: seed %d step %d got %v want %v", name, seed, step, got, want)
				}
				if name == "A0" && got == authorization.Allow && want != authorization.Allow {
					unsafe++
				}
			}
			for i, s := range eng["A3"].States() {
				if s != prod.States()[i] {
					t.Fatalf("A3 state differs from Engine, seed %d", seed)
				}
			}
		}
		_ = unsafe
	}
}

// Without the unknown trigger the system fails open on an UNKNOWN transition.
func TestNoUnknownTriggerFailsOpen(t *testing.T) {
	m := smallModel(t)
	cfg := Config{FallbackRatio: 1, ActiveSession: true}
	a1 := NewAblation(m, fullSnap(), pol, cfg, A1)
	a2 := NewAblation(m, fullSnap(), pol, cfg, A2)
	u := secctx.Observation{Status: secctx.Unknown, Version: 100}
	if r := a1.ApplyEvent(t0, "device", u).Result.Decision; r != authorization.Allow {
		t.Fatalf("A1 is expected to keep stale ALLOW (documented fail-open), got %v", r)
	}
	if r := a2.ApplyEvent(t0, "device", u).Result.Decision; r == authorization.Allow {
		t.Fatal("A2 must not allow after required signal became UNKNOWN")
	}
}

func TestStaticAndPeriodicBaselines(t *testing.T) {
	m := smallModel(t)
	cfg := Config{ActiveSession: true}
	st := NewStatic(m, fullSnap(), pol, cfg)
	baseWork := st.Work().Evaluations
	// StaticEngine (B0) keeps initial ALLOW even when device becomes invalid.
	rep := st.ApplyEvent(t0.Add(time.Second), "device", obs("bad", 99))
	if rep.Result.Decision != authorization.Allow || st.Work().Evaluations != baseWork {
		t.Fatalf("B0 should not reevaluate: decision=%v work=%d", rep.Result.Decision, st.Work().Evaluations)
	}

	// PeriodicEngine (B1) with 10s interval: absorbs event at t=5s without solving,
	// then solves and denies once clock reaches t=10s.
	per := NewPeriodic(m, fullSnap(), pol, cfg, t0, 10*time.Second)
	pBase := per.Work().Evaluations
	if r := per.ApplyEvent(t0.Add(5*time.Second), "device", obs("bad", 99)); r.Result.Decision != authorization.Allow || per.Work().Evaluations != pBase {
		t.Fatalf("B1 before interval should hold cached ALLOW: decision=%v work=%d", r.Result.Decision, per.Work().Evaluations)
	}
	if r := per.Tick(t0.Add(10 * time.Second)); r.Result.Decision != authorization.Deny || per.Work().Evaluations <= pBase {
		t.Fatalf("B1 at interval boundary must reevaluate and DENY: decision=%v work=%d", r.Result.Decision, per.Work().Evaluations)
	}
}
