package secctx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// SignObservation computes a deterministic HMAC-SHA256 hex tag covering all
// authenticated signal fields (§3.4).
func SignObservation(key []byte, name string, o Observation) string {
	mac := hmac.New(sha256.New, key)
	var ts int64
	if !o.Timestamp.IsZero() {
		ts = o.Timestamp.UTC().UnixNano()
	}
	fmt.Fprintf(mac, "%s|%s|%d|%d|%d|%s|%d",
		name, o.Value, o.Status, ts, o.Version, o.Source, o.Freshness.Nanoseconds())
	return hex.EncodeToString(mac.Sum(nil))
}

// Validator enforces trust-boundary checks (§3.4): basic structural rules,
// provenance allow-list, message integrity (HMAC), and future clock-skew bounds.
type Validator struct {
	// AllowedSources maps signal name -> set of authorized source IDs.
	// If nil or missing an entry for a signal, provenance allow-listing is skipped for it.
	AllowedSources map[string]map[string]bool
	// HMACKey, when non-empty, requires every incoming observation to carry a valid MAC.
	HMACKey []byte
	// MaxClockSkew, when > 0, rejects observations whose timestamp exceeds now + MaxClockSkew.
	MaxClockSkew time.Duration
}

// Validate checks o against structural rules and configured trust-boundary policies.
func (v *Validator) Validate(now time.Time, name string, o Observation) error {
	if err := ValidateObservation(o); err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	if v.AllowedSources != nil {
		if allowed, hasRule := v.AllowedSources[name]; hasRule {
			if !allowed[o.Source] {
				return fmt.Errorf("secctx: untrusted source %q for signal %q", o.Source, name)
			}
		}
	}
	if len(v.HMACKey) > 0 {
		if o.MAC == "" {
			return errors.New("secctx: missing observation MAC")
		}
		expected := SignObservation(v.HMACKey, name, o)
		gotBytes, err := hex.DecodeString(o.MAC)
		expBytes, _ := hex.DecodeString(expected)
		if err != nil || !hmac.Equal(gotBytes, expBytes) {
			return errors.New("secctx: invalid observation MAC")
		}
	}
	if v.MaxClockSkew > 0 && !o.Timestamp.IsZero() && !now.IsZero() {
		if o.Timestamp.Sub(now) > v.MaxClockSkew {
			return errors.New("secctx: observation timestamp exceeds max clock skew")
		}
	}
	return nil
}

// ConflictDetector tracks observations across distinct sources for each signal
// and marks the status Conflicting if two sources disagree within ConflictWindow
// (§4.3, §7.1: conflicting signals must not be forced to TRUE or FALSE).
type ConflictDetector struct {
	ConflictWindow time.Duration
	recent         map[string][]Observation
}

func NewConflictDetector(window time.Duration) *ConflictDetector {
	return &ConflictDetector{
		ConflictWindow: window,
	}
}

// SeedIfUnseen lazily initializes conflict tracking for name from its existing
// snapshot observation the first time name receives a live update, avoiding
// eager per-variable allocations for untouched attributes.
func (d *ConflictDetector) SeedIfUnseen(name string, prior Observation) {
	if d == nil {
		return
	}
	if _, seen := d.recent[name]; seen {
		return
	}
	if d.recent == nil {
		d.recent = make(map[string][]Observation)
	}
	if prior.Status == Observed && prior.Source != "" {
		d.recent[name] = []Observation{prior}
	} else {
		d.recent[name] = []Observation{}
	}
}

// Observe records a validated observation from o.Source and returns either the
// original observation or a Conflicting observation if another source reported a
// different value within ConflictWindow.
func (d *ConflictDetector) Observe(name string, o Observation) Observation {
	if d == nil || o.Source == "" {
		return o
	}
	if o.Status != Observed {
		if entries, ok := d.recent[name]; ok {
			for i := range entries {
				if entries[i].Source == o.Source {
					entries[i] = entries[len(entries)-1]
					d.recent[name] = entries[:len(entries)-1]
					break
				}
			}
		}
		return o
	}
	if d.recent == nil {
		d.recent = make(map[string][]Observation)
	}
	entries := d.recent[name]
	updated := false
	for i := range entries {
		if entries[i].Source == o.Source {
			entries[i] = o
			updated = true
			break
		}
	}
	if !updated {
		entries = append(entries, o)
		d.recent[name] = entries
	}
	for _, prev := range entries {
		if prev.Source == o.Source || prev.Status != Observed {
			continue
		}
		if d.ConflictWindow > 0 {
			diff := o.Timestamp.Sub(prev.Timestamp)
			if diff < 0 {
				diff = -diff
			}
			if diff > d.ConflictWindow {
				continue
			}
		}
		if prev.Value != o.Value {
			return Observation{
				Value:     "",
				Status:    Conflicting,
				Timestamp: o.Timestamp,
				Version:   o.Version,
				Source:    o.Source + "+" + prev.Source,
				Freshness: o.Freshness,
			}
		}
	}
	return o
}
