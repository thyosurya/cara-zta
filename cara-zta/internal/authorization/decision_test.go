package authorization

import (
	"testing"

	"cara-zta/internal/csp"
)

func model(t *testing.T) *csp.Model {
	p := func(map[string]string) bool { return true }
	m, err := csp.NewModel(7, []csp.Constraint{
		{ID: "h", Hard: true, Pred: p},
		{ID: "s1", Weight: 3, Pred: p},
		{ID: "s2", Weight: 1, Pred: p},
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

var pol = Policy{RiskThreshold: 50, MinCoverage: 0.5}

func TestZeroDecisionIsNotAllow(t *testing.T) {
	var d Decision
	if d == Allow {
		t.Fatal("zero Decision must not be ALLOW")
	}
}

func TestOrderingHardFirst(t *testing.T) {
	m := model(t)
	// hard FALSE beats everything, even zero risk
	r := Decide(m, []csp.Tri{csp.False, csp.True, csp.True}, pol, 3)
	if r.Decision != Deny {
		t.Fatalf("%+v", r)
	}
	// hard UNKNOWN + violated soft: unresolved wins over risk-deny
	r = Decide(m, []csp.Tri{csp.Unknown, csp.False, csp.False}, pol, 3)
	if r.Decision != Reevaluate {
		t.Fatalf("%+v", r)
	}
	// hard FALSE + hard UNKNOWN would need two hard constraints; FALSE must win (covered by single-pass scan)
}

func TestRiskAndCoverage(t *testing.T) {
	m := model(t)
	r := Decide(m, []csp.Tri{csp.True, csp.True, csp.True}, pol, 3)
	if r.Decision != Allow || r.Risk != 0 || r.Coverage != 1 || !r.RiskAvailable {
		t.Fatalf("%+v", r)
	}
	// s1(w3) violated, s2(w1) satisfied -> risk 75 > 50
	r = Decide(m, []csp.Tri{csp.True, csp.False, csp.True}, pol, 3)
	if r.Decision != Deny || r.Risk != 75 {
		t.Fatalf("%+v", r)
	}
	// only s2 known (coverage 0.25 < 0.5) -> REEVALUATE even though risk 0
	r = Decide(m, []csp.Tri{csp.True, csp.Unknown, csp.True}, pol, 3)
	if r.Decision != Reevaluate || r.Coverage != 0.25 {
		t.Fatalf("%+v", r)
	}
	// nothing known -> risk unavailable (not 0), never ALLOW even with MinCoverage 0
	r = Decide(m, []csp.Tri{csp.True, csp.Unknown, csp.Unknown}, Policy{RiskThreshold: 50}, 3)
	if r.Decision == Allow || r.RiskAvailable {
		t.Fatalf("%+v", r)
	}
	// boundary: risk == threshold is allowed
	r = Decide(m, []csp.Tri{csp.True, csp.True, csp.True}, Policy{RiskThreshold: 0, MinCoverage: 1}, 3)
	if r.Decision != Allow {
		t.Fatalf("%+v", r)
	}
}

func TestVersionsRecorded(t *testing.T) {
	r := Decide(model(t), []csp.Tri{csp.True, csp.True, csp.True}, pol, 42)
	if r.ContextVersion != 42 || r.PolicyVersion != 7 {
		t.Fatalf("%+v", r)
	}
}

func TestNoSoftConstraints(t *testing.T) {
	m, _ := csp.NewModel(1, []csp.Constraint{{ID: "h", Hard: true, Pred: func(map[string]string) bool { return true }}})
	if r := Decide(m, []csp.Tri{csp.True}, pol, 1); r.Decision != Allow || r.RiskAvailable {
		t.Fatalf("%+v", r)
	}
	if r := Decide(m, []csp.Tri{csp.Unknown}, pol, 1); r.Decision == Allow {
		t.Fatal("unknown hard must never allow")
	}
}
