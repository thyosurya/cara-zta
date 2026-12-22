package scenarios

import (
	"testing"
)

func TestCompletenessDatasetsAndOracle(t *testing.T) {
	d1 := GenerateCompletenessDataset("D1", 1.0, 200, 101)
	d2 := GenerateCompletenessDataset("D2", 0.75, 200, 102)
	d3 := GenerateCompletenessDataset("D3", 0.50, 200, 103)

	spec := DefaultSpec()
	res := EvaluateSuite(spec, []string{"B3_full", "P1_cara"}, nil, d1, d2, d3)
	for _, r := range res {
		if r.FN != 0 || r.FP != 0 || r.ExactMatches != r.TotalSteps {
			t.Fatalf("%s mismatch on D1-D3: TP=%d TN=%d FP=%d FN=%d exact=%d/%d",
				r.Engine, r.TP, r.TN, r.FP, r.FN, r.ExactMatches, r.TotalSteps)
		}
		if r.ReqUnknownFailSaf != r.ReqUnknownTotal || r.ReqUnknownTotal == 0 {
			t.Fatalf("%s incomplete fail-safe unexpected: %d/%d", r.Engine, r.ReqUnknownFailSaf, r.ReqUnknownTotal)
		}
	}
}

func TestSecuritySuiteS01ToS09(t *testing.T) {
	spec := DefaultSpec()
	eps := BuildSecuritySuite()
	if len(eps) < 9 {
		t.Fatalf("expected >=9 episodes for S01-S09, got %d", len(eps))
	}
	// Ensure S08 step #4 actually triggers ConflictDetector (<10s window) -> SUSPEND.
	for _, ep := range eps {
		if ep.ID == "S08" {
			if len(ep.Steps) < 4 || ep.Steps[3].Expected.Decision.String() != "SUSPEND" || !ep.Steps[3].HasReqUnknown {
				t.Fatalf("S08 step #4 expected CONFLICTING -> SUSPEND with HasReqUnknown=true, got %+v", ep.Steps[3].Expected)
			}
		}
	}
	res := EvaluateSuite(spec, []string{"B0_static", "B1_per10s", "A1_no_unk", "B3_full", "P1_cara"}, eps)
	byName := map[string]SecurityMetrics{}
	for _, r := range res {
		byName[r.Engine] = r
	}

	for _, name := range []string{"B3_full", "P1_cara"} {
		m := byName[name]
		if m.FN != 0 || m.FP != 0 || m.ExactMatches != m.TotalSteps {
			t.Fatalf("%s must match oracle 100%% on S01-S09: TP=%d TN=%d FP=%d FN=%d exact=%d/%d",
				name, m.TP, m.TN, m.FP, m.FN, m.ExactMatches, m.TotalSteps)
		}
		if m.ReqUnknownFailSaf != m.ReqUnknownTotal || m.ReqUnknownTotal == 0 {
			t.Fatalf("%s req unknown fail-safe: %d/%d", name, m.ReqUnknownFailSaf, m.ReqUnknownTotal)
		}
		if m.InvalidHandled != m.InvalidTotal || m.InvalidTotal == 0 {
			t.Fatalf("%s invalid signal rejection: %d/%d", name, m.InvalidHandled, m.InvalidTotal)
		}
		if m.StaleCorrect != m.StaleTotal || m.StaleTotal == 0 {
			t.Fatalf("%s stale correctness: %d/%d", name, m.StaleCorrect, m.StaleTotal)
		}
		if m.UnrevokedCount != 0 || m.ExposureSteps != 0 {
			t.Fatalf("%s exposure must be 0: unrevoked=%d steps=%d", name, m.UnrevokedCount, m.ExposureSteps)
		}
	}

	p1 := byName["P1_cara"]
	b3 := byName["B3_full"]
	if p1.Evaluations >= b3.Evaluations {
		t.Fatalf("expected P1 evaluations (%d) < B3 (%d)", p1.Evaluations, b3.Evaluations)
	}

	// Baselines B0, B1, and ablated A1 must show measurable security gaps on S01-S09.
	if byName["B0_static"].UnrevokedCount == 0 || byName["B0_static"].FN == 0 {
		t.Fatal("B0_static expected to miss mid-session violations")
	}
	if byName["B1_per10s"].ExposureSteps == 0 {
		t.Fatal("B1_per10s expected to exhibit exposure window between periodic ticks")
	}
	if byName["A1_no_unk"].FN == 0 {
		t.Fatal("A1_no_unk expected to fail open on unknown/stale transitions")
	}
}

func TestConcurrentS10RaceFree(t *testing.T) {
	res := RunConcurrentS10(DefaultSpec(), 8, 250)
	if res.Mismatches != 0 || res.TotalOps != 2000 {
		t.Fatalf("S10 unexpected result: %+v", res)
	}
}
