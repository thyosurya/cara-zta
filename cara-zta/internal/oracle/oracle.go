// Package oracle provides an independent ground-truth policy oracle (plan §9.4).
//
// By design, this package NEVER imports internal/csp, internal/dependency,
// internal/authorization, or internal/reevaluation. It computes the expected
// decision directly from the policy specification and raw observation map.
package oracle

import (
	"time"

	"cara-zta/internal/secctx"
)

type Decision uint8

const (
	Reevaluate Decision = iota
	Deny
	Suspend
	Allow
)

func (d Decision) String() string {
	return [...]string{"REEVALUATE", "DENY", "SUSPEND", "ALLOW"}[d]
}

// Policy mirrors the declarative policy rules independently of ztapolicy/authorization.
type Policy struct {
	RiskThreshold  float64
	MinCoverage    float64
	NetworkWeight  float64
	BehaviorWeight float64
}

func DefaultPolicy() Policy {
	return Policy{
		RiskThreshold:  40.0,
		MinCoverage:    0.5,
		NetworkWeight:  1.0,
		BehaviorWeight: 2.0,
	}
}

type Output struct {
	Decision      Decision
	Risk          float64
	RiskAvailable bool
	Coverage      float64
	Reason        string
}

func effectiveStatus(o secctx.Observation, now time.Time) secctx.Status {
	if o.Status == secctx.Observed && o.Freshness > 0 && now.Sub(o.Timestamp) > o.Freshness {
		return secctx.Stale
	}
	return o.Status
}

// Evaluate directly determines the ground-truth authorization decision at time `now`
// without using any CSP graph or incremental propagation machinery.
func Evaluate(pol Policy, now time.Time, activeSession bool, operation, sensitivity string, obs map[string]secctx.Observation) Output {
	pending := func(reason string) Output {
		d := Reevaluate
		if activeSession {
			d = Suspend
		}
		return Output{Decision: d, Reason: reason}
	}

	type reqRule struct {
		name  string
		check func(string) bool
	}
	rules := []reqRule{
		{"identity", func(v string) bool { return v == "valid" }},
		{"device", func(v string) bool { return v == "compliant" }},
		{"session", func(v string) bool { return v == "active" }},
		{"resource_sensitivity", func(v string) bool { return v == "low" || v == "medium" || v == "high" }},
		{"operation", func(v string) bool { return v == "read" || v == "write" || v == "admin" }},
	}
	if operation == "admin" || sensitivity == "high" {
		rules = append(rules,
			reqRule{"network", func(v string) bool { return v == "trusted" }},
			reqRule{"behavior", func(v string) bool { return v == "normal" }},
		)
	}

	unresolved := ""
	for _, r := range rules {
		o := obs[r.name]
		st := effectiveStatus(o, now)
		switch st {
		case secctx.Invalid:
			return Output{Decision: Deny, Reason: "required signal invalid: " + r.name}
		case secctx.Observed:
			if !r.check(o.Value) {
				return Output{Decision: Deny, Reason: "required rule violated: " + r.name}
			}
		default: // Unknown, Stale, Conflicting
			if unresolved == "" {
				unresolved = r.name
			}
		}
	}
	if unresolved != "" {
		return pending("required signal unresolved: " + unresolved)
	}

	// Soft-constraint risk evaluation (plan §4.7).
	soft := []struct {
		name   string
		weight float64
		okVal  string
	}{
		{"network", pol.NetworkWeight, "trusted"},
		{"behavior", pol.BehaviorWeight, "normal"},
	}

	var wAll, wKnown, wViol float64
	for _, s := range soft {
		wAll += s.weight
		o := obs[s.name]
		if effectiveStatus(o, now) == secctx.Observed {
			wKnown += s.weight
			if o.Value != s.okVal {
				wViol += s.weight
			}
		}
	}

	if wAll == 0 {
		return Output{Decision: Allow, Coverage: 1, Reason: "all required rules satisfied"}
	}
	cov := wKnown / wAll
	if wKnown == 0 || cov < pol.MinCoverage {
		out := pending("insufficient soft coverage")
		out.Coverage = cov
		return out
	}
	risk := 100.0 * wViol / wKnown
	if risk > pol.RiskThreshold {
		return Output{Decision: Deny, Risk: risk, RiskAvailable: true, Coverage: cov, Reason: "risk above threshold"}
	}
	return Output{Decision: Allow, Risk: risk, RiskAvailable: true, Coverage: cov, Reason: "policy satisfied"}
}
