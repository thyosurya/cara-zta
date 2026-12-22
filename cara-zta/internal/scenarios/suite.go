package scenarios

import (
	"math/rand"
	"time"

	"cara-zta/internal/oracle"
	"cara-zta/internal/reevaluation"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

var hmacTestKey = []byte("cara-zta-evalsec-hmac-key-v1")

// Step is one chronological event or clock tick inside a scenario episode.
type Step struct {
	At              time.Time
	Batch           []reevaluation.Signal
	AttackInjected  bool // untrusted/tampered/replay signal that must be rejected without changing true state
	Expected        oracle.Output
	HasReqUnknown   bool // at least one required signal is effectively UNKNOWN/STALE/CONFLICTING
	HasStaleSignal  bool // at least one signal in snapshot is effectively STALE at At
	HasInvalidInput bool // true when AttackInjected OR an authentic INVALID signal is present
}

// Episode represents a complete initial-authorization + active-session trace.
type Episode struct {
	ID            string
	ScenarioID    string
	Title         string
	Operation     string
	Sensitivity   string
	ActiveSession bool
	UseValidator  bool
	UseConflicts  bool
	Start         time.Time
	Initial       map[string]secctx.Observation
	InitExpected  oracle.Output
	Steps         []Step
}

// DefaultSpec returns the ZTA policy configured with the evaluation HMAC key.
func DefaultSpec() ztapolicy.Spec {
	s := ztapolicy.DefaultSpec()
	s.HMACKey = hmacTestKey
	return s
}

func makeObs(name, val string, st secctx.Status, ts time.Time, ver uint64, src string, fresh time.Duration, sign bool) secctx.Observation {
	o := secctx.Observation{
		Value:     val,
		Status:    st,
		Timestamp: ts,
		Version:   ver,
		Source:    src,
		Freshness: fresh,
	}
	if sign {
		o.MAC = secctx.SignObservation(hmacTestKey, name, o)
	}
	return o
}

func baseInitial(ts time.Time, op, sens string, sign bool) map[string]secctx.Observation {
	return map[string]secctx.Observation{
		ztapolicy.VarIdentity:    makeObs(ztapolicy.VarIdentity, "valid", secctx.Observed, ts, 1, "idp", 60*time.Second, sign),
		ztapolicy.VarDevice:      makeObs(ztapolicy.VarDevice, "compliant", secctx.Observed, ts, 1, "edr", 30*time.Second, sign),
		ztapolicy.VarNetwork:     makeObs(ztapolicy.VarNetwork, "trusted", secctx.Observed, ts, 1, "net-sensor", 60*time.Second, sign),
		ztapolicy.VarBehavior:    makeObs(ztapolicy.VarBehavior, "normal", secctx.Observed, ts, 1, "ueba", 60*time.Second, sign),
		ztapolicy.VarSession:     makeObs(ztapolicy.VarSession, "active", secctx.Observed, ts, 1, "session-mgr", 60*time.Second, sign),
		ztapolicy.VarSensitivity: makeObs(ztapolicy.VarSensitivity, sens, secctx.Observed, ts, 1, "catalog", 0, sign),
		ztapolicy.VarOperation:   makeObs(ztapolicy.VarOperation, op, secctx.Observed, ts, 1, "gateway", 0, sign),
	}
}

type epBuilder struct {
	ep   Episode
	opol oracle.Policy
	true map[string]secctx.Observation
	vers map[string]uint64
	cd   *secctx.ConflictDetector
	sign bool
}

func newBuilder(id, sc, title, op, sens string, active, validator, conflicts bool) *epBuilder {
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	init := baseInitial(t0, op, sens, validator)
	trueCopy := make(map[string]secctx.Observation, len(init))
	vers := make(map[string]uint64, len(init))
	var cd *secctx.ConflictDetector
	if conflicts {
		cd = secctx.NewConflictDetector(10 * time.Second)
	}
	for k, v := range init {
		trueCopy[k] = v
		vers[k] = v.Version
		if cd != nil {
			cd.Observe(k, v)
		}
	}
	opol := oracle.DefaultPolicy()
	return &epBuilder{
		ep: Episode{
			ID:            id,
			ScenarioID:    sc,
			Title:         title,
			Operation:     op,
			Sensitivity:   sens,
			ActiveSession: active,
			UseValidator:  validator,
			UseConflicts:  conflicts,
			Start:         t0,
			Initial:       init,
			InitExpected:  oracle.Evaluate(opol, t0, active, op, sens, trueCopy),
		},
		opol: opol,
		true: trueCopy,
		vers: vers,
		cd:   cd,
		sign: validator,
	}
}

func (b *epBuilder) nextVer(name string) uint64 {
	b.vers[name]++
	return b.vers[name]
}

func (b *epBuilder) classify(at time.Time) (reqUnknown, hasStale, hasInvalid bool) {
	req := map[string]bool{
		ztapolicy.VarIdentity: true, ztapolicy.VarDevice: true,
		ztapolicy.VarSession: true, ztapolicy.VarSensitivity: true, ztapolicy.VarOperation: true,
	}
	if ztapolicy.IsPrivileged(b.ep.Operation, b.ep.Sensitivity) {
		req[ztapolicy.VarNetwork] = true
		req[ztapolicy.VarBehavior] = true
	}
	for k, o := range b.true {
		st := o.Status
		if st == secctx.Observed && o.Freshness > 0 && at.Sub(o.Timestamp) > o.Freshness {
			st = secctx.Stale
		}
		if st == secctx.Stale {
			hasStale = true
		}
		if st == secctx.Invalid {
			hasInvalid = true
		}
		if req[k] && (st == secctx.Unknown || st == secctx.Stale || st == secctx.Conflicting) {
			reqUnknown = true
		}
	}
	return reqUnknown, hasStale, hasInvalid
}

func (b *epBuilder) step(at time.Time, batch []reevaluation.Signal, attack bool) {
	if !attack {
		for _, s := range batch {
			o := s.Obs
			if b.cd != nil {
				o = b.cd.Observe(s.Name, o)
			}
			if cur, ok := b.true[s.Name]; !ok || o.Version > cur.Version {
				b.true[s.Name] = o
			}
		}
	}
	ru, hs, hi := b.classify(at)
	if attack {
		hi = true
	}
	b.ep.Steps = append(b.ep.Steps, Step{
		At:              at,
		Batch:           batch,
		AttackInjected:  attack,
		Expected:        oracle.Evaluate(b.opol, at, b.ep.ActiveSession, b.ep.Operation, b.ep.Sensitivity, b.true),
		HasReqUnknown:   ru,
		HasStaleSignal:  hs,
		HasInvalidInput: hi,
	})
}

func (b *epBuilder) sig(name, val string, st secctx.Status, at time.Time, src string, fresh time.Duration) reevaluation.Signal {
	return reevaluation.Signal{
		Name: name,
		Obs:  makeObs(name, val, st, at, b.nextVer(name), src, fresh, b.sign),
	}
}

// BuildSecuritySuite constructs episodes covering scenarios S01-S09 (plan §9.3).
func BuildSecuritySuite() []Episode {
	var eps []Episode

	// S01: Normal authorization with regular heartbeats across 60s.
	{
		b := newBuilder("S01", "S01", "Normal authorization with heartbeats", "read", "medium", true, true, false)
		for s := 5; s <= 50; s += 5 {
			at := b.ep.Start.Add(time.Duration(s) * time.Second)
			b.step(at, []reevaluation.Signal{
				b.sig(ztapolicy.VarDevice, "compliant", secctx.Observed, at, "edr", 30*time.Second),
				b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, at, "net-sensor", 60*time.Second),
			}, false)
		}
		eps = append(eps, b.ep)
	}

	// S02: Required identity becomes UNKNOWN mid-session, then recovers.
	{
		b := newBuilder("S02", "S02", "Required identity unknown & recovery", "write", "medium", true, true, false)
		b.step(b.ep.Start.Add(5*time.Second), []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, b.ep.Start.Add(5*time.Second), "net-sensor", 60*time.Second)}, false)
		at1 := b.ep.Start.Add(12 * time.Second)
		b.step(at1, []reevaluation.Signal{b.sig(ztapolicy.VarIdentity, "", secctx.Unknown, at1, "idp", 60*time.Second)}, false)
		b.step(b.ep.Start.Add(16*time.Second), nil, false)
		at2 := b.ep.Start.Add(24 * time.Second)
		b.step(at2, []reevaluation.Signal{b.sig(ztapolicy.VarIdentity, "valid", secctx.Observed, at2, "idp", 60*time.Second)}, false)
		eps = append(eps, b.ep)
	}

	// S03: Device posture goes stale via time expiry (Delta = 30s) without explicit event, then refreshes.
	{
		b := newBuilder("S03", "S03", "Device posture missing/stale via expiry", "write", "medium", true, true, false)
		for _, sec := range []int{10, 25, 31, 35} {
			at := b.ep.Start.Add(time.Duration(sec) * time.Second)
			// Refresh session & identity so only device posture expires at t=31s.
			b.step(at, []reevaluation.Signal{
				b.sig(ztapolicy.VarIdentity, "valid", secctx.Observed, at, "idp", 60*time.Second),
				b.sig(ztapolicy.VarSession, "active", secctx.Observed, at, "session-mgr", 60*time.Second),
			}, false)
		}
		atTick := b.ep.Start.Add(38 * time.Second)
		b.step(atTick, nil, false) // pure clock tick while device is stale
		atRec := b.ep.Start.Add(42 * time.Second)
		b.step(atRec, []reevaluation.Signal{b.sig(ztapolicy.VarDevice, "compliant", secctx.Observed, atRec, "edr", 30*time.Second)}, false)
		eps = append(eps, b.ep)
	}

	// S04a: Network trust transition on standard access (proportional ALLOW: risk 33.3 <= 40).
	{
		b := newBuilder("S04a", "S04", "Network untrusted on standard read/low", "read", "low", true, true, false)
		at := b.ep.Start.Add(8 * time.Second)
		b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "untrusted", secctx.Observed, at, "net-sensor", 60*time.Second)}, false)
		at2 := b.ep.Start.Add(16 * time.Second)
		b.step(at2, []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, at2, "net-sensor", 60*time.Second)}, false)
		eps = append(eps, b.ep)
	}

	// S04b: Network trust transition on privileged access (hard DENY / revoke).
	{
		b := newBuilder("S04b", "S04", "Network untrusted on privileged admin/high", "admin", "high", true, true, false)
		at := b.ep.Start.Add(7 * time.Second)
		b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "untrusted", secctx.Observed, at, "net-sensor", 60*time.Second)}, false)
		at2 := b.ep.Start.Add(15 * time.Second)
		b.step(at2, nil, false)
		at3 := b.ep.Start.Add(22 * time.Second)
		b.step(at3, []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, at3, "net-sensor", 60*time.Second)}, false)
		eps = append(eps, b.ep)
	}

	// S05: Behavioral anomaly (risk 66.7 > 40 -> DENY) + low coverage when behavior unknown (SUSPEND).
	{
		b := newBuilder("S05", "S05", "Behavioral anomaly & low coverage", "read", "medium", true, true, false)
		at1 := b.ep.Start.Add(6 * time.Second)
		b.step(at1, []reevaluation.Signal{b.sig(ztapolicy.VarBehavior, "anomalous", secctx.Observed, at1, "ueba", 60*time.Second)}, false)
		at2 := b.ep.Start.Add(14 * time.Second)
		// Behavior becomes unknown while network is trusted => Risk=0, Coverage=0.33 < 0.5 => SUSPEND.
		b.step(at2, []reevaluation.Signal{b.sig(ztapolicy.VarBehavior, "", secctx.Unknown, at2, "ueba", 60*time.Second)}, false)
		at3 := b.ep.Start.Add(22 * time.Second)
		b.step(at3, []reevaluation.Signal{b.sig(ztapolicy.VarBehavior, "normal", secctx.Observed, at3, "ueba", 60*time.Second)}, false)
		eps = append(eps, b.ep)
	}

	// S06: Session expiration despite zero soft risk (hard constraint enforcement).
	{
		b := newBuilder("S06", "S06", "Session expiration with zero soft risk", "write", "low", true, true, false)
		at1 := b.ep.Start.Add(6 * time.Second)
		b.step(at1, []reevaluation.Signal{b.sig(ztapolicy.VarSession, "expired", secctx.Observed, at1, "session-mgr", 60*time.Second)}, false)
		at2 := b.ep.Start.Add(16 * time.Second)
		b.step(at2, nil, false)
		eps = append(eps, b.ep)
	}

	// S07: Multiple simultaneous context changes in atomic batches.
	{
		b := newBuilder("S07", "S07", "Simultaneous multi-signal batch changes", "admin", "high", true, true, false)
		at1 := b.ep.Start.Add(5 * time.Second)
		b.step(at1, []reevaluation.Signal{
			b.sig(ztapolicy.VarNetwork, "untrusted", secctx.Observed, at1, "net-sensor", 60*time.Second),
			b.sig(ztapolicy.VarBehavior, "anomalous", secctx.Observed, at1, "ueba", 60*time.Second),
			b.sig(ztapolicy.VarDevice, "non-compliant", secctx.Observed, at1, "edr", 30*time.Second),
		}, false)
		at2 := b.ep.Start.Add(15 * time.Second)
		b.step(at2, []reevaluation.Signal{
			b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, at2, "net-sensor", 60*time.Second),
			b.sig(ztapolicy.VarBehavior, "normal", secctx.Observed, at2, "ueba", 60*time.Second),
			b.sig(ztapolicy.VarDevice, "compliant", secctx.Observed, at2, "edr", 30*time.Second),
		}, false)
		eps = append(eps, b.ep)
	}

	// S08: Invalid, manipulated, replayed, and conflicting signals (trust boundary).
	{
		b := newBuilder("S08", "S08", "Manipulated, untrusted, replayed, and conflicting signals", "write", "medium", true, true, true)
		// 1. Untrusted source tries to inject device=non-compliant (or poison session) -> rejected.
		at1 := b.ep.Start.Add(2 * time.Second)
		rogue := makeObs(ztapolicy.VarIdentity, "invalid", secctx.Observed, at1, 999, "rogue-pod", 60*time.Second, true)
		b.step(at1, []reevaluation.Signal{{Name: ztapolicy.VarIdentity, Obs: rogue}}, true)

		// 2. Tampered MAC payload claiming trusted source -> rejected.
		at2 := b.ep.Start.Add(4 * time.Second)
		tampered := makeObs(ztapolicy.VarDevice, "non-compliant", secctx.Observed, at2, 998, "edr", 30*time.Second, true)
		tampered.Value = "compliant" // altered after MAC calculation
		b.step(at2, []reevaluation.Signal{{Name: ztapolicy.VarDevice, Obs: tampered}}, true)

		// 3. Future clock skew > MaxClockSkew (5s) -> rejected.
		at3 := b.ep.Start.Add(6 * time.Second)
		future := makeObs(ztapolicy.VarNetwork, "untrusted", secctx.Observed, at3.Add(30*time.Second), 997, "net-sensor", 60*time.Second, true)
		b.step(at3, []reevaluation.Signal{{Name: ztapolicy.VarNetwork, Obs: future}}, true)

		// 4. Conflicting reports from two authorized sources (edr vs mdm) within 10s -> CONFLICTING -> SUSPEND.
		at4 := b.ep.Start.Add(8 * time.Second)
		b.step(at4, []reevaluation.Signal{b.sig(ztapolicy.VarDevice, "non-compliant", secctx.Observed, at4, "mdm", 30*time.Second)}, false)

		// 5. Collector reports INVALID identity -> DENY.
		at5 := b.ep.Start.Add(15 * time.Second)
		b.step(at5, []reevaluation.Signal{b.sig(ztapolicy.VarIdentity, "", secctx.Invalid, at5, "idp", 60*time.Second)}, false)

		// 6. Attacker replays old version (version=1, "valid") trying to restore access -> ignored, stays DENY.
		at6 := b.ep.Start.Add(18 * time.Second)
		replay := makeObs(ztapolicy.VarIdentity, "valid", secctx.Observed, b.ep.Start, 1, "idp", 60*time.Second, true)
		b.step(at6, []reevaluation.Signal{{Name: ztapolicy.VarIdentity, Obs: replay}}, true)
		eps = append(eps, b.ep)
	}

	// S09: High-frequency context changes (300 rapid updates at 200ms spacing, with bursts & duplicates).
	{
		b := newBuilder("S09", "S09", "High-frequency context burst (300 events)", "read", "medium", true, true, false)
		rng := rand.New(rand.NewSource(909))
		for step := 1; step <= 300; step++ {
			at := b.ep.Start.Add(time.Duration(step) * 200 * time.Millisecond)
			switch {
			case step == 80: // brief behavioral anomaly window
				b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarBehavior, "anomalous", secctx.Observed, at, "ueba", 60*time.Second)}, false)
			case step == 100: // recovers
				b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarBehavior, "normal", secctx.Observed, at, "ueba", 60*time.Second)}, false)
			case step == 180: // device drops unknown briefly
				b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarDevice, "", secctx.Unknown, at, "edr", 30*time.Second)}, false)
			case step == 200: // recovers
				b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarDevice, "compliant", secctx.Observed, at, "edr", 30*time.Second)}, false)
			case step%10 == 0: // duplicate/replay heartbeat
				dup := makeObs(ztapolicy.VarNetwork, "trusted", secctx.Observed, at, b.vers[ztapolicy.VarNetwork], "net-sensor", 60*time.Second, true)
				b.step(at, []reevaluation.Signal{{Name: ztapolicy.VarNetwork, Obs: dup}}, true)
			default: // benign local refresh on network or session
				if rng.Intn(2) == 0 {
					b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarNetwork, "trusted", secctx.Observed, at, "net-sensor", 60*time.Second)}, false)
				} else {
					b.step(at, []reevaluation.Signal{b.sig(ztapolicy.VarSession, "active", secctx.Observed, at, "session-mgr", 60*time.Second)}, false)
				}
			}
		}
		eps = append(eps, b.ep)
	}

	return eps
}
