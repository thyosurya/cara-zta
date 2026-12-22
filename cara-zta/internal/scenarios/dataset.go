// Package scenarios implements synthetic ZTA datasets (D1-D3, plan §9.4),
// security scenarios S01-S10 (§9.3), and security metrics evaluation (§10.1, §10.6).
package scenarios

import (
	"encoding/csv"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"time"

	"cara-zta/internal/oracle"
	"cara-zta/internal/secctx"
	"cara-zta/internal/ztapolicy"
)

// Record matches the 21 dataset fields specified in plan §9.4.
type Record struct {
	RequestID                 string
	SubjectID                 string
	ResourceID                string
	Operation                 string
	IdentityValue             string
	IdentityObservationStatus string
	DeviceValue               string
	DeviceObservationStatus   string
	NetworkValue              string
	NetworkObservationStatus  string
	BehaviorValue             string
	BehaviorObservationStatus string
	SessionValue              string
	SessionObservationStatus  string
	ResourceSensitivity       string
	SignalTimestamp           string
	SignalVersion             uint64
	PolicyVersion             uint64
	ExpectedDecision          string
	ExpectedReevaluation      bool
	ScenarioID                string
}

// ToObservations reconstructs raw secctx observations from a dataset Record.
func (r Record) ToObservations(ts time.Time) map[string]secctx.Observation {
	parseStatus := func(s string) secctx.Status {
		switch s {
		case "OBSERVED":
			return secctx.Observed
		case "STALE":
			return secctx.Stale
		case "INVALID":
			return secctx.Invalid
		case "CONFLICTING":
			return secctx.Conflicting
		default:
			return secctx.Unknown
		}
	}
	mk := func(val, st, src string) secctx.Observation {
		return secctx.Observation{
			Value:     val,
			Status:    parseStatus(st),
			Timestamp: ts,
			Version:   r.SignalVersion,
			Source:    src,
		}
	}
	return map[string]secctx.Observation{
		ztapolicy.VarIdentity:    mk(r.IdentityValue, r.IdentityObservationStatus, "idp"),
		ztapolicy.VarDevice:      mk(r.DeviceValue, r.DeviceObservationStatus, "edr"),
		ztapolicy.VarNetwork:     mk(r.NetworkValue, r.NetworkObservationStatus, "net-sensor"),
		ztapolicy.VarBehavior:    mk(r.BehaviorValue, r.BehaviorObservationStatus, "ueba"),
		ztapolicy.VarSession:     mk(r.SessionValue, r.SessionObservationStatus, "session-mgr"),
		ztapolicy.VarSensitivity: mk(r.ResourceSensitivity, "OBSERVED", "catalog"),
		ztapolicy.VarOperation:   mk(r.Operation, "OBSERVED", "gateway"),
	}
}

// GenerateCompletenessDataset creates synthetic initial-authorization records
// for D1 (100% required observed), D2 (75%), and D3 (50%) labeled by the
// independent oracle (plan §9.4).
//
// Completeness is measured strictly over the required signals for each request
// (5 required for standard access; 7 required for privileged access).
func GenerateCompletenessDataset(datasetID string, requiredPct float64, count int, seed int64) []Record {
	rng := rand.New(rand.NewSource(seed))
	opol := oracle.DefaultPolicy()
	baseTS := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

	ops := []string{"read", "write", "admin"}
	sens := []string{"low", "medium", "high"}

	out := make([]Record, 0, count)
	for i := 0; i < count; i++ {
		op := ops[rng.Intn(len(ops))]
		sn := sens[rng.Intn(len(sens))]
		priv := ztapolicy.IsPrivileged(op, sn)
		ts := baseTS.Add(time.Duration(i) * time.Second)
		ver := uint64(i + 1)

		obs := map[string]secctx.Observation{
			ztapolicy.VarIdentity:    {Value: "valid", Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "idp"},
			ztapolicy.VarDevice:      {Value: "compliant", Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "edr"},
			ztapolicy.VarNetwork:     {Value: "trusted", Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "net-sensor"},
			ztapolicy.VarBehavior:    {Value: "normal", Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "ueba"},
			ztapolicy.VarSession:     {Value: "active", Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "session-mgr"},
			ztapolicy.VarSensitivity: {Value: sn, Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "catalog"},
			ztapolicy.VarOperation:   {Value: op, Status: secctx.Observed, Timestamp: ts, Version: ver, Source: "gateway"},
		}

		// Inject realistic policy violations (~25% of records) independently of completeness.
		if rng.Float64() < 0.25 {
			switch rng.Intn(5) {
			case 0:
				o := obs[ztapolicy.VarIdentity]
				o.Value = "invalid"
				obs[ztapolicy.VarIdentity] = o
			case 1:
				o := obs[ztapolicy.VarDevice]
				o.Value = "non-compliant"
				obs[ztapolicy.VarDevice] = o
			case 2:
				o := obs[ztapolicy.VarSession]
				o.Value = "expired"
				obs[ztapolicy.VarSession] = o
			case 3:
				o := obs[ztapolicy.VarBehavior]
				o.Value = "anomalous"
				obs[ztapolicy.VarBehavior] = o
			case 4:
				o := obs[ztapolicy.VarNetwork]
				o.Value = "untrusted"
				obs[ztapolicy.VarNetwork] = o
			}
		}

		// Apply completeness level strictly across required dynamic signals.
		// Standard access has 3 dynamic required signals (identity, device, session)
		// plus 2 static request signals (sensitivity, operation) = 5 total;
		// privileged access has 5 dynamic required signals (+ network, behavior) = 7 total.
		reqVars := []string{ztapolicy.VarIdentity, ztapolicy.VarDevice, ztapolicy.VarSession}
		if priv {
			reqVars = append(reqVars, ztapolicy.VarNetwork, ztapolicy.VarBehavior)
		}
		totalReq := len(reqVars) + 2
		targetObs := int(requiredPct*float64(totalReq) + 0.5)
		missingCount := totalReq - targetObs
		if missingCount > len(reqVars) {
			missingCount = len(reqVars)
		}
		if missingCount > 0 {
			perm := rng.Perm(len(reqVars))
			for j := 0; j < missingCount; j++ {
				vn := reqVars[perm[j]]
				o := obs[vn]
				if j%2 == 0 {
					o.Status = secctx.Unknown
					o.Value = ""
				} else {
					o.Status = secctx.Stale
				}
				obs[vn] = o
			}
		}

		exp := oracle.Evaluate(opol, ts, false, op, sn, obs)
		out = append(out, Record{
			RequestID:                 fmt.Sprintf("%s-req-%04d", datasetID, i+1),
			SubjectID:                 fmt.Sprintf("svc-user-%02d", (i%20)+1),
			ResourceID:                fmt.Sprintf("ms-res-%02d", (i%10)+1),
			Operation:                 op,
			IdentityValue:             obs[ztapolicy.VarIdentity].Value,
			IdentityObservationStatus: obs[ztapolicy.VarIdentity].Status.String(),
			DeviceValue:               obs[ztapolicy.VarDevice].Value,
			DeviceObservationStatus:   obs[ztapolicy.VarDevice].Status.String(),
			NetworkValue:              obs[ztapolicy.VarNetwork].Value,
			NetworkObservationStatus:  obs[ztapolicy.VarNetwork].Status.String(),
			BehaviorValue:             obs[ztapolicy.VarBehavior].Value,
			BehaviorObservationStatus: obs[ztapolicy.VarBehavior].Status.String(),
			SessionValue:              obs[ztapolicy.VarSession].Value,
			SessionObservationStatus:  obs[ztapolicy.VarSession].Status.String(),
			ResourceSensitivity:       sn,
			SignalTimestamp:           ts.Format(time.RFC3339),
			SignalVersion:             ver,
			PolicyVersion:             1,
			ExpectedDecision:          exp.Decision.String(),
			ExpectedReevaluation:      exp.Decision == oracle.Reevaluate || exp.Decision == oracle.Suspend,
			ScenarioID:                datasetID,
		})
	}
	return out
}

// WriteDatasetCSV persists synthetic dataset records with all §9.4 columns.
func WriteDatasetCSV(path string, recs []Record) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()

	header := []string{
		"request_id", "subject_id", "resource_id", "operation",
		"identity_value", "identity_observation_status",
		"device_value", "device_observation_status",
		"network_value", "network_observation_status",
		"behavior_value", "behavior_observation_status",
		"session_value", "session_observation_status",
		"resource_sensitivity", "signal_timestamp", "signal_version",
		"policy_version", "expected_decision", "expected_reevaluation", "scenario_id",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, r := range recs {
		row := []string{
			r.RequestID, r.SubjectID, r.ResourceID, r.Operation,
			r.IdentityValue, r.IdentityObservationStatus,
			r.DeviceValue, r.DeviceObservationStatus,
			r.NetworkValue, r.NetworkObservationStatus,
			r.BehaviorValue, r.BehaviorObservationStatus,
			r.SessionValue, r.SessionObservationStatus,
			r.ResourceSensitivity, r.SignalTimestamp,
			strconv.FormatUint(r.SignalVersion, 10),
			strconv.FormatUint(r.PolicyVersion, 10),
			r.ExpectedDecision, strconv.FormatBool(r.ExpectedReevaluation), r.ScenarioID,
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}
