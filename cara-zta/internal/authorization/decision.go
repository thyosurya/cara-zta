// Package authorization turns constraint statuses into decisions (plan §4.7-4.9, 7).
package authorization

import "cara-zta/internal/csp"

type Decision uint8

const (
	Reevaluate Decision = iota // zero value is never ALLOW
	Deny
	Suspend
	Allow
)

func (d Decision) String() string {
	return [...]string{"REEVALUATE", "DENY", "SUSPEND", "ALLOW"}[d]
}

// Policy parameters; must be fixed before experiments.
type Policy struct {
	RiskThreshold float64 // tau_R, 0..100
	MinCoverage   float64 // 0..1
}

type Result struct {
	Decision       Decision
	Reason         string
	Risk           float64
	RiskAvailable  bool
	Coverage       float64
	ContextVersion uint64
	PolicyVersion  uint64
}

// Decide applies the rules in strict order: hard FALSE -> DENY, hard UNKNOWN ->
// REEVALUATE, and only then soft risk. Risk can never compensate a hard constraint.
func Decide(m *csp.Model, st []csp.Tri, p Policy, ctxVersion uint64) Result {
	r := Result{ContextVersion: ctxVersion, PolicyVersion: m.PolicyVersion}
	unresolved := ""
	for i, c := range m.Constraints {
		if !c.Hard {
			continue
		}
		switch st[i] {
		case csp.False:
			r.Decision, r.Reason = Deny, "hard constraint violated: "+c.ID
			return r
		case csp.Unknown:
			if unresolved == "" {
				unresolved = c.ID
			}
		}
	}
	if unresolved != "" {
		r.Decision, r.Reason = Reevaluate, "hard constraint unresolved: "+unresolved
		return r
	}

	var wAll, wKnown, wViol float64
	for i, c := range m.Constraints {
		if c.Hard {
			continue
		}
		wAll += c.Weight
		switch st[i] {
		case csp.True:
			wKnown += c.Weight
		case csp.False:
			wKnown += c.Weight
			wViol += c.Weight
		}
	}
	if wAll == 0 { // no soft constraints configured
		r.Coverage = 1
		r.Decision, r.Reason = Allow, "all hard constraints satisfied"
		return r
	}
	r.Coverage = wKnown / wAll
	if wKnown == 0 || r.Coverage < p.MinCoverage {
		r.Decision, r.Reason = Reevaluate, "insufficient soft-constraint coverage"
		return r
	}
	r.RiskAvailable = true
	r.Risk = 100 * wViol / wKnown
	if r.Risk > p.RiskThreshold {
		r.Decision, r.Reason = Deny, "risk above threshold"
		return r
	}
	r.Decision, r.Reason = Allow, "hard constraints satisfied, risk within policy"
	return r
}
