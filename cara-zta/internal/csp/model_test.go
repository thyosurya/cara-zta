package csp

import (
	"testing"
	"time"

	"cara-zta/internal/secctx"
)

func eq(want string) func(map[string]string) bool {
	return func(v map[string]string) bool {
		for _, x := range v {
			if x != want {
				return false
			}
		}
		return true
	}
}

func snap(kv map[string]secctx.Observation) *secctx.Snapshot {
	s := secctx.NewSnapshot()
	var ver uint64
	for k, o := range kv {
		ver++
		o.Version = ver
		s.Apply(k, o)
	}
	return s
}

func ok(v string) secctx.Observation {
	return secctx.Observation{Value: v, Status: secctx.Observed, Timestamp: time.Unix(1, 0), Source: "s"}
}

func TestAnd3Table(t *testing.T) {
	cases := []struct{ a, b, w Tri }{
		{True, True, True}, {True, False, False}, {False, Unknown, False},
		{Unknown, True, Unknown}, {Unknown, Unknown, Unknown}, {False, False, False},
	}
	for _, c := range cases {
		if got := And3(c.a, c.b); got != c.w {
			t.Errorf("And3(%v,%v)=%v want %v", c.a, c.b, got, c.w)
		}
		if And3(c.a, c.b) != And3(c.b, c.a) {
			t.Errorf("And3 not commutative for %v,%v", c.a, c.b)
		}
	}
	var z Tri
	if z != Unknown {
		t.Fatal("zero Tri must be Unknown")
	}
}

func TestEvalStatusSemantics(t *testing.T) {
	hard, _ := NewModel(1, []Constraint{{ID: "h", Scope: []string{"a"}, Hard: true, Pred: eq("ok")}})
	soft, _ := NewModel(1, []Constraint{{ID: "s", Scope: []string{"a"}, Weight: 1, Pred: eq("ok")}})
	for _, tc := range []struct {
		name  string
		o     secctx.Observation
		hardW Tri
		softW Tri
	}{
		{"observed ok", ok("ok"), True, True},
		{"observed bad", ok("bad"), False, False},
		{"unknown", secctx.Observation{Status: secctx.Unknown}, Unknown, Unknown},
		{"stale", secctx.Observation{Status: secctx.Stale, Value: "ok"}, Unknown, Unknown},
		{"conflicting", secctx.Observation{Status: secctx.Conflicting}, Unknown, Unknown},
		{"invalid", secctx.Observation{Status: secctx.Invalid}, False, Unknown},
	} {
		s := snap(map[string]secctx.Observation{"a": tc.o})
		if st, _ := hard.Full(s); st[0] != tc.hardW {
			t.Errorf("%s hard=%v want %v", tc.name, st[0], tc.hardW)
		}
		if st, _ := soft.Full(s); st[0] != tc.softW {
			t.Errorf("%s soft=%v want %v", tc.name, st[0], tc.softW)
		}
	}
	// Missing variable is Unknown.
	if st, _ := hard.Full(secctx.NewSnapshot()); st[0] != Unknown {
		t.Fatal("missing variable must be Unknown")
	}
}

func TestDependencyRequiresPrereq(t *testing.T) {
	m, _ := NewModel(1, []Constraint{
		{ID: "base", Scope: []string{"a"}, Hard: true, Pred: eq("ok")},
		{ID: "top", Scope: []string{"b"}, Hard: true, DependsOn: []string{"base"}, Pred: eq("ok")},
	})
	st, _ := m.Full(snap(map[string]secctx.Observation{"a": ok("bad"), "b": ok("ok")}))
	if st[1] != False {
		t.Fatal("dependent must be FALSE when prerequisite is FALSE")
	}
	st, _ = m.Full(snap(map[string]secctx.Observation{"b": ok("ok")}))
	if st[1] != Unknown {
		t.Fatal("dependent must be UNKNOWN when prerequisite is UNKNOWN")
	}
	st, _ = m.Full(snap(map[string]secctx.Observation{"a": ok("ok"), "b": ok("ok")}))
	if st[0] != True || st[1] != True {
		t.Fatal("both true expected")
	}
}

func TestNewModelValidation(t *testing.T) {
	p := eq("ok")
	bad := [][]Constraint{
		{{ID: "", Pred: p}},
		{{ID: "a"}},
		{{ID: "a", Pred: p}, {ID: "a", Pred: p}},
		{{ID: "a", Pred: p, Weight: -1}},
		{{ID: "a", Pred: p, DependsOn: []string{"nope"}}},
		{{ID: "a", Pred: p, DependsOn: []string{"a"}}},
	}
	for i, cs := range bad {
		if _, err := NewModel(1, cs); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

func TestPropagateMatchesFullAndCounts(t *testing.T) {
	m, _ := NewModel(1, []Constraint{
		{ID: "c0", Scope: []string{"a"}, Hard: true, Pred: eq("ok")},
		{ID: "c1", Scope: []string{"b"}, Hard: true, DependsOn: []string{"c0"}, Pred: eq("ok")},
		{ID: "c2", Scope: []string{"c"}, Hard: true, Pred: eq("ok")},
	})
	s := snap(map[string]secctx.Observation{"a": ok("ok"), "b": ok("ok"), "c": ok("ok")})
	st, _ := m.Full(s)
	s.Apply("a", func() secctx.Observation { o := ok("bad"); o.Version = 99; return o }())
	stats := m.Propagate(s, st, []int{0})
	want, _ := m.Full(s)
	for i := range want {
		if st[i] != want[i] {
			t.Fatalf("c%d: %v vs %v", i, st[i], want[i])
		}
	}
	if stats.Evaluations != 2 { // c0, then dependent c1; c2 untouched
		t.Fatalf("evals=%d want 2", stats.Evaluations)
	}
	// No status change => dependents not re-queued.
	s2 := snap(map[string]secctx.Observation{"a": ok("ok"), "b": ok("ok"), "c": ok("ok")})
	st2, _ := m.Full(s2)
	o := ok("ok")
	o.Version = 99
	s2.Apply("a", o)
	if got := m.Propagate(s2, st2, []int{0}); got.Evaluations != 1 {
		t.Fatalf("unchanged status must not propagate, evals=%d", got.Evaluations)
	}
}

func TestPropagateBudgetAbort(t *testing.T) {
	cs := []Constraint{{ID: "c0", Scope: []string{"a"}, Hard: true, Pred: eq("ok")}}
	for i := 1; i < 6; i++ {
		cs = append(cs, Constraint{ID: "c" + string(rune('0'+i)), Scope: []string{"a"}, Hard: true,
			DependsOn: []string{"c" + string(rune('0'+i-1))}, Pred: eq("ok")})
	}
	m, _ := NewModel(1, cs)
	s := snap(map[string]secctx.Observation{"a": ok("ok")})
	st, _ := m.Full(s)
	o := ok("bad")
	o.Version = 99
	s.Apply("a", o)
	if _, done := m.PropagateBudget(s, st, []int{0}, 3); done {
		t.Fatal("budget 3 must abort a 6-long cascade")
	}
	st, _ = m.Full(s)
	if _, done := m.PropagateBudget(s, st, []int{0}, -1); !done {
		t.Fatal("unlimited budget must finish")
	}
}

func TestNewModelDeduplicatesDependsOn(t *testing.T) {
	m, err := NewModel(1, []Constraint{
		{ID: "c0", Scope: []string{"a"}, Hard: true, Pred: eq("ok")},
		{ID: "c1", Scope: []string{"b"}, Hard: true, DependsOn: []string{"c0", "c0"}, Pred: eq("ok")},
	})
	if err != nil {
		t.Fatalf("duplicate DependsOn should be deduplicated cleanly: %v", err)
	}
	if got := len(m.Dependents(0)); got != 1 {
		t.Fatalf("expected 1 deduplicated dependent edge, got %d", got)
	}
	s := snap(map[string]secctx.Observation{"a": ok("ok"), "b": ok("ok")})
	st, _ := m.Full(s)
	o := ok("bad")
	o.Version = 99
	s.Apply("a", o)
	m.Propagate(s, st, []int{0})
	want, _ := m.Full(s)
	for i := range want {
		if st[i] != want[i] {
			t.Fatalf("c%d: %v vs %v", i, st[i], want[i])
		}
	}
}
