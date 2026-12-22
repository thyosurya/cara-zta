// Package ztapolicy defines the Zero Trust microservices authorization policy
// specification and translates it into a CARA-ZTA CSP model (plan §4.2, §4.6, §7.2).
package ztapolicy

import (
	"fmt"
	"math/rand"
	"time"

	"cara-zta/internal/authorization"
	"cara-zta/internal/csp"
	"cara-zta/internal/secctx"
)

// Standard context variable names (plan §4.2).
const (
	VarIdentity    = "identity"
	VarDevice      = "device"
	VarNetwork     = "network"
	VarBehavior    = "behavior"
	VarSession     = "session"
	VarSensitivity = "resource_sensitivity"
	VarOperation   = "operation"
)

// Spec holds declarative ZTA authorization policy parameters.
type Spec struct {
	PolicyVersion  uint64
	RiskThreshold  float64
	MinCoverage    float64
	NetworkWeight  float64
	BehaviorWeight float64
	AllowedSources map[string]map[string]bool
	HMACKey        []byte
	MaxClockSkew   time.Duration
	ConflictWindow time.Duration
}

// DefaultSpec returns the fixed ZTA policy used across S01-S12 and D1-D3.
// Privileged access (admin or high sensitivity) elevates network and behavior
// to required hard constraints (plan §7.2).
func DefaultSpec() Spec {
	return Spec{
		PolicyVersion:  1,
		RiskThreshold:  40.0,
		MinCoverage:    0.5,
		NetworkWeight:  1.0,
		BehaviorWeight: 2.0,
		AllowedSources: map[string]map[string]bool{
			VarIdentity:    {"idp": true},
			VarDevice:      {"edr": true, "mdm": true},
			VarNetwork:     {"net-sensor": true},
			VarBehavior:    {"ueba": true},
			VarSession:     {"session-mgr": true},
			VarSensitivity: {"catalog": true},
			VarOperation:   {"gateway": true},
		},
		MaxClockSkew:   5 * time.Second,
		ConflictWindow: 10 * time.Second,
	}
}

// Validator constructs the trust-boundary Validator derived from Spec (§3.4).
func (s Spec) Validator() *secctx.Validator {
	return &secctx.Validator{
		AllowedSources: s.AllowedSources,
		HMACKey:        s.HMACKey,
		MaxClockSkew:   s.MaxClockSkew,
	}
}

// IsPrivileged reports whether the requested operation/resource requires strict
// network and behavioral hard constraints (plan §7.2).
func IsPrivileged(operation, sensitivity string) bool {
	return operation == "admin" || sensitivity == "high"
}

func validSensitivity(v string) bool {
	return v == "low" || v == "medium" || v == "high"
}

func validOperation(v string) bool {
	return v == "read" || v == "write" || v == "admin"
}

// BaseConstraints returns the core ZTA constraints for a request profile.
func BaseConstraints(spec Spec, operation, sensitivity string) []csp.Constraint {
	cs := []csp.Constraint{
		{
			ID:    "h_identity",
			Scope: []string{VarIdentity},
			Hard:  true,
			Pred:  func(v map[string]string) bool { return v[VarIdentity] == "valid" },
		},
		{
			ID:    "h_device",
			Scope: []string{VarDevice},
			Hard:  true,
			Pred:  func(v map[string]string) bool { return v[VarDevice] == "compliant" },
		},
		{
			ID:        "h_session",
			Scope:     []string{VarSession},
			Hard:      true,
			DependsOn: []string{"h_identity"},
			Pred:      func(v map[string]string) bool { return v[VarSession] == "active" },
		},
		{
			ID:    "h_sensitivity",
			Scope: []string{VarSensitivity},
			Hard:  true,
			Pred:  func(v map[string]string) bool { return validSensitivity(v[VarSensitivity]) },
		},
		{
			ID:        "h_operation",
			Scope:     []string{VarOperation},
			Hard:      true,
			DependsOn: []string{"h_identity", "h_device", "h_session", "h_sensitivity"},
			Pred: func(v map[string]string) bool {
				return validOperation(v[VarOperation])
			},
		},
		{
			ID:     "s_network",
			Scope:  []string{VarNetwork},
			Hard:   false,
			Weight: spec.NetworkWeight,
			Pred:   func(v map[string]string) bool { return v[VarNetwork] == "trusted" },
		},
		{
			ID:     "s_behavior",
			Scope:  []string{VarBehavior},
			Hard:   false,
			Weight: spec.BehaviorWeight,
			Pred:   func(v map[string]string) bool { return v[VarBehavior] == "normal" },
		},
	}

	if IsPrivileged(operation, sensitivity) {
		cs = append(cs,
			csp.Constraint{
				ID:        "h_network_req",
				Scope:     []string{VarNetwork},
				Hard:      true,
				DependsOn: []string{"h_session"},
				Pred:      func(v map[string]string) bool { return v[VarNetwork] == "trusted" },
			},
			csp.Constraint{
				ID:        "h_behavior_req",
				Scope:     []string{VarBehavior},
				Hard:      true,
				DependsOn: []string{"h_identity"},
				Pred:      func(v map[string]string) bool { return v[VarBehavior] == "normal" },
			},
		)
	}
	return cs
}

// BuildCSP builds the CSP model and authorization policy for a request profile.
func BuildCSP(spec Spec, operation, sensitivity string) (*csp.Model, authorization.Policy, error) {
	return BuildExtendedCSP(spec, operation, sensitivity, 0, 0, 0)
}

// BuildExtendedCSP constructs the ZTA CSP model optionally augmented with
// extraVars/extraCons microservice compliance constraints (for G1-G5 scale HTTP tests).
func BuildExtendedCSP(spec Spec, operation, sensitivity string, extraVars, extraCons int, seed int64) (*csp.Model, authorization.Policy, error) {
	cs := BaseConstraints(spec, operation, sensitivity)
	if extraVars > 0 && extraCons > 0 {
		rng := rand.New(rand.NewSource(seed))
		allOK := func(v map[string]string) bool {
			for _, val := range v {
				if val != "ok" {
					return false
				}
			}
			return true
		}
		baseLen := len(cs)
		for i := 0; i < extraCons; i++ {
			k := 1 + rng.Intn(3)
			scope := make([]string, k)
			for j := range scope {
				scope[j] = fmt.Sprintf("attr_%d", rng.Intn(extraVars))
			}
			c := csp.Constraint{
				ID:     fmt.Sprintf("ext_c%d", i),
				Scope:  scope,
				Hard:   rng.Float64() < 0.4,
				Weight: float64(1 + rng.Intn(3)),
				Pred:   allOK,
			}
			if i > 0 && rng.Float64() < 0.2 {
				c.DependsOn = []string{cs[baseLen+rng.Intn(i)].ID}
			}
			cs = append(cs, c)
		}
	}

	m, err := csp.NewModel(spec.PolicyVersion, cs)
	if err != nil {
		return nil, authorization.Policy{}, err
	}
	return m, authorization.Policy{
		RiskThreshold: spec.RiskThreshold,
		MinCoverage:   spec.MinCoverage,
	}, nil
}
