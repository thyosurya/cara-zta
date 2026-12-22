// Package secctx models security-context signals (CARA-ZTA plan §4.2-4.4, 4.11).
//
// Fail-safe: the zero value of Status is Unknown, and a missing signal is Unknown.
package secctx

import (
	"errors"
	"sort"
	"time"
)

// Status is the observation status s_i (kept separate from the value domain D_i).
type Status uint8

const (
	Unknown Status = iota // zero value: not available
	Observed
	Stale
	Invalid
	Conflicting
)

func (s Status) String() string {
	switch s {
	case Observed:
		return "OBSERVED"
	case Stale:
		return "STALE"
	case Invalid:
		return "INVALID"
	case Conflicting:
		return "CONFLICTING"
	}
	return "UNKNOWN"
}

// Observation is o_i = (v, s, tau, nu, sigma) plus a freshness limit Delta
// and optional message authentication tag MAC.
type Observation struct {
	Value     string
	Status    Status
	Timestamp time.Time     // tau_i
	Version   uint64        // nu_i, must be strictly increasing per signal
	Source    string        // sigma_i provenance
	Freshness time.Duration // Delta_i; 0 means the signal never expires
	MAC       string        // optional HMAC-SHA256 hex tag for integrity (§3.4)
}

// ValidateObservation performs the minimal trust-boundary checks (§3.4).
// Integrity/authenticity of the channel is assumed to be enforced upstream.
func ValidateObservation(o Observation) error {
	if o.Version == 0 {
		return errors.New("secctx: observation version must be > 0")
	}
	if o.Status == Observed {
		if o.Source == "" {
			return errors.New("secctx: observed signal requires a source")
		}
		if o.Value == "" {
			return errors.New("secctx: observed signal requires a value")
		}
		if o.Timestamp.IsZero() {
			return errors.New("secctx: observed signal requires a timestamp")
		}
	}
	return nil
}

// Snapshot is the versioned context state V_c.
type Snapshot struct {
	Version uint64
	obs     map[string]Observation
}

func NewSnapshot() *Snapshot { return &Snapshot{obs: map[string]Observation{}} }

// Get returns the observation; a missing signal is Unknown.
func (s *Snapshot) Get(name string) Observation {
	if o, ok := s.obs[name]; ok {
		return o
	}
	return Observation{Status: Unknown}
}

// IsNewer reports whether version is strictly newer than any stored observation
// for name (used before mutating auxiliary state such as ConflictDetector).
func (s *Snapshot) IsNewer(name string, version uint64) bool {
	if cur, ok := s.obs[name]; ok && version <= cur.Version {
		return false
	}
	return true
}

// Apply installs an observation if its version is newer than the stored one.
// Duplicate and out-of-order observations return false and never overwrite state.
func (s *Snapshot) Apply(name string, o Observation) bool {
	if !s.IsNewer(name, o.Version) {
		return false
	}
	s.obs[name] = o
	s.Version++
	return true
}

// Expire marks Observed signals whose age exceeds Freshness as Stale and
// returns the names that changed (sorted). Condition: t - tau > Delta.
func (s *Snapshot) Expire(now time.Time) []string {
	var changed []string
	for name, o := range s.obs {
		if o.Status == Observed && o.Freshness > 0 && now.Sub(o.Timestamp) > o.Freshness {
			o.Status = Stale
			s.obs[name] = o
			changed = append(changed, name)
		}
	}
	if len(changed) > 0 {
		s.Version++
		sort.Strings(changed)
	}
	return changed
}

func (s *Snapshot) Clone() *Snapshot {
	c := &Snapshot{Version: s.Version, obs: make(map[string]Observation, len(s.obs))}
	for k, v := range s.obs {
		c.obs[k] = v
	}
	return c
}

// Range iterates over every stored observation currently held in the snapshot.
func (s *Snapshot) Range(fn func(name string, o Observation)) {
	for k, v := range s.obs {
		fn(k, v)
	}
}
