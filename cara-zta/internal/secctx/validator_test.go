package secctx

import (
	"testing"
	"time"
)

func TestValidatorTrustBoundary(t *testing.T) {
	key := []byte("test-zta-hmac-secret-key")
	v := &Validator{
		AllowedSources: map[string]map[string]bool{
			"identity": {"idp-core": true},
			"device":   {"edr-agent": true},
		},
		HMACKey:      key,
		MaxClockSkew: 5 * time.Second,
	}

	o := Observation{
		Value:     "valid",
		Status:    Observed,
		Timestamp: t0,
		Version:   1,
		Source:    "idp-core",
		Freshness: time.Minute,
	}
	o.MAC = SignObservation(key, "identity", o)
	if err := v.Validate(t0, "identity", o); err != nil {
		t.Fatalf("valid signed observation rejected: %v", err)
	}

	// Untrusted source (S08)
	rogue := o
	rogue.Source = "rogue-pod"
	rogue.MAC = SignObservation(key, "identity", rogue)
	if err := v.Validate(t0, "identity", rogue); err == nil {
		t.Fatal("untrusted source must be rejected")
	}

	// Tampered value without re-signing (S08)
	tampered := o
	tampered.Value = "admin-bypass"
	if err := v.Validate(t0, "identity", tampered); err == nil {
		t.Fatal("tampered MAC must be rejected")
	}

	// Missing MAC
	noMAC := o
	noMAC.MAC = ""
	if err := v.Validate(t0, "identity", noMAC); err == nil {
		t.Fatal("missing MAC must be rejected")
	}

	// Excessive future clock skew
	future := o
	future.Timestamp = t0.Add(30 * time.Second)
	future.MAC = SignObservation(key, "identity", future)
	if err := v.Validate(t0, "identity", future); err == nil {
		t.Fatal("future timestamp beyond clock skew must be rejected")
	}
}

func TestConflictDetector(t *testing.T) {
	cd := NewConflictDetector(10 * time.Second)
	o1 := Observation{Value: "compliant", Status: Observed, Timestamp: t0, Version: 1, Source: "mdm"}
	o2 := Observation{Value: "non-compliant", Status: Observed, Timestamp: t0.Add(3 * time.Second), Version: 2, Source: "edr"}

	if got := cd.Observe("device", o1); got.Status != Observed {
		t.Fatalf("first observation should stay Observed, got %v", got.Status)
	}
	if got := cd.Observe("device", o2); got.Status != Conflicting {
		t.Fatalf("contradicting source within window should yield Conflicting, got %v", got.Status)
	}
	// Outside window: should not conflict with stale report from other source
	o3 := Observation{Value: "compliant", Status: Observed, Timestamp: t0.Add(time.Minute), Version: 3, Source: "mdm"}
	if got := cd.Observe("device", o3); got.Status != Observed {
		t.Fatalf("observation outside conflict window should stay Observed, got %v", got.Status)
	}
}

func TestConflictDetectorClearsOnNonObserved(t *testing.T) {
	cd := NewConflictDetector(10 * time.Second)
	edr1 := Observation{Value: "compliant", Status: Observed, Timestamp: t0, Version: 1, Source: "edr"}
	if got := cd.Observe("device", edr1); got.Status != Observed {
		t.Fatalf("got %v", got.Status)
	}
	// edr retracts to UNKNOWN -> must clear its cached OBSERVED entry.
	edrUnk := Observation{Status: Unknown, Timestamp: t0.Add(2 * time.Second), Version: 2, Source: "edr"}
	if got := cd.Observe("device", edrUnk); got.Status != Unknown {
		t.Fatalf("got %v", got.Status)
	}
	// mdm reports non-compliant within 10s -> must NOT spuriously conflict with retracted edr entry.
	mdm := Observation{Value: "non-compliant", Status: Observed, Timestamp: t0.Add(4 * time.Second), Version: 3, Source: "mdm"}
	if got := cd.Observe("device", mdm); got.Status != Observed {
		t.Fatalf("expected Observed after other source moved to Unknown, got %v", got.Status)
	}
}
