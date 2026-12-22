package reevaluation

import (
	"time"

	"cara-zta/internal/secctx"
)

// newConflictDetector constructs a lazy ConflictDetector; pre-existing
// snapshot observations are seeded on demand when a variable receives an update.
func newConflictDetector(_ *secctx.Snapshot, window time.Duration) *secctx.ConflictDetector {
	if window <= 0 {
		return nil
	}
	return secctx.NewConflictDetector(window)
}

// Signal is one named observation inside an atomic context update.
type Signal struct {
	Name string
	Obs  secctx.Observation
}

// applySignals validates and applies each signal (skipping invalid/old ones),
// optionally detects multi-source conflicts, then folds in time-based expiry.
// It returns the changed variable names; when none changed it returns the
// outcome (and first error) explaining why.
func applySignals(snap *secctx.Snapshot, v *secctx.Validator, cd *secctx.ConflictDetector, now time.Time, batch []Signal) ([]string, Outcome, error) {
	var changed []string
	out := IgnoredOld
	var firstErr error
	for _, s := range batch {
		if err := v.Validate(now, s.Name, s.Obs); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		o := s.Obs
		if !snap.IsNewer(s.Name, o.Version) {
			continue
		}
		if cd != nil {
			cd.SeedIfUnseen(s.Name, snap.Get(s.Name))
			o = cd.Observe(s.Name, o)
		}
		if snap.Apply(s.Name, o) {
			changed = append(changed, s.Name)
		}
	}
	exp := snap.Expire(now)
	if len(changed) == 0 {
		if len(exp) > 0 {
			return exp, Applied, firstErr
		}
		if firstErr != nil {
			out = Rejected
		}
		return nil, out, firstErr
	}
	changed = append(changed, exp...)
	return changed, Applied, firstErr
}
