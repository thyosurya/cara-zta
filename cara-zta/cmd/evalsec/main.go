// Command evalsec exports synthetic datasets (D1-D3), runs security scenarios S01-S10
// against the independent policy oracle, and writes security & revocation metrics reports.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cara-zta/internal/scenarios"
)

func main() {
	dsDir := flag.String("datasets", "experiments/datasets", "output directory for D1-D3 CSVs")
	resDir := flag.String("results", "experiments/results", "output directory for metrics reports")
	count := flag.Int("count", 500, "records per completeness dataset D1/D2/D3")
	flag.Parse()

	if err := os.MkdirAll(*dsDir, 0o755); err != nil {
		panic(err)
	}
	if err := os.MkdirAll(*resDir, 0o755); err != nil {
		panic(err)
	}

	d1 := scenarios.GenerateCompletenessDataset("D1", 1.00, *count, 101)
	d2 := scenarios.GenerateCompletenessDataset("D2", 0.75, *count, 102)
	d3 := scenarios.GenerateCompletenessDataset("D3", 0.50, *count, 103)

	for name, ds := range map[string][]scenarios.Record{"D1_100pct.csv": d1, "D2_75pct.csv": d2, "D3_50pct.csv": d3} {
		p := filepath.Join(*dsDir, name)
		if err := scenarios.WriteDatasetCSV(p, ds); err != nil {
			panic(err)
		}
	}

	spec := scenarios.DefaultSpec()
	eps := scenarios.BuildSecuritySuite()
	engines := []string{"B0_static", "B1_per10s", "A1_no_unk", "B3_full", "P1_cara"}

	sessMetrics := scenarios.EvaluateSuite(spec, engines, eps)
	dsMetrics := scenarios.EvaluateSuite(spec, []string{"B3_full", "P1_cara"}, nil, d1, d2, d3)
	s10 := scenarios.RunConcurrentS10(spec, 16, 1000)

	var sb strings.Builder
	sb.WriteString("# Security Evaluation Summary (S01–S10 & D1–D3)\n\n")
	sb.WriteString("## 1. Active Session Scenarios (S01–S09)\n\n")
	sb.WriteString("| Engine | Steps | TP | TN | FP | FN | FAR | FRR | Detection | Exact Match | Req-Unknown Fail-Safe | Invalid Rej/Deny | Stale Correct | Revoked / Total | Exposure Steps | Max Exposure | Mean Logical Revoke | Solver Revoke (ns) | Evaluations | Work Reduction vs B3 |\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, m := range sessMetrics {
		fmt.Fprintf(&sb, "| %s | %d | %d | %d | %d | %d | %s | %s | %s | %s | %s | %s | %s | %d / %d (unrev=%d) | %d | %s | %s | %.0f | %d | %.1f%% |\n",
			m.Engine, m.TotalSteps, m.TP, m.TN, m.FP, m.FN,
			m.FAR(), m.FRR(), m.DetectionRate(), m.ExactRate(),
			m.ReqUnknownRate(), m.InvalidRate(), m.StaleRate(),
			m.RevokedCount, m.RevokeTransitions, m.UnrevokedCount,
			m.ExposureSteps, m.MaxExposureDelay, m.MeanLogicalRevoke,
			m.MeanSolverRevokeNs, m.Evaluations, m.EvalReductionVsFull)
	}

	sb.WriteString("\n## 2. Initial Authorization Completeness Datasets (D1=100%, D2=75%, D3=50%, total n=1500)\n\n")
	sb.WriteString("| Engine | Requests | TP | TN | FP | FN | FAR | FRR | Detection | Exact Match | Req-Unknown Fail-Safe | Evaluations |\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, m := range dsMetrics {
		fmt.Fprintf(&sb, "| %s | %d | %d | %d | %d | %d | %s | %s | %s | %s | %s | %d |\n",
			m.Engine, m.TotalSteps, m.TP, m.TN, m.FP, m.FN,
			m.FAR(), m.FRR(), m.DetectionRate(), m.ExactRate(), m.ReqUnknownRate(), m.Evaluations)
	}

	sb.WriteString("\n## 3. Scenario S10 — Concurrent Authorization & Reevaluation\n\n")
	fmt.Fprintf(&sb, "- Workers: %d, Total updates: %d, Duration: %s\n- Throughput: %.0f updates/s\n- Mean per-worker op latency: %.0f ns (note: single-op p50/p95 below ~0.5 ms OS timer granularity on Windows may read 0 ns; p99=%d ns)\n- Oracle mismatches: %d\n- Total evaluations: %d\n",
		s10.Workers, s10.TotalOps, s10.Duration, s10.Throughput, s10.MeanOpNs, s10.P99LatNs, s10.Mismatches, s10.Evaluations)

	sumPath := filepath.Join(*resDir, "security_eval_summary.md")
	if err := os.WriteFile(sumPath, []byte(sb.String()), 0o644); err != nil {
		panic(err)
	}

	csvPath := filepath.Join(*resDir, "security_eval.csv")
	cf, err := os.Create(csvPath)
	if err != nil {
		panic(err)
	}
	defer cf.Close()
	cw := csv.NewWriter(cf)
	defer cw.Flush()
	cw.Write([]string{"suite", "engine", "steps", "tp", "tn", "fp", "fn", "far", "frr", "detection", "exact", "req_unknown_failsafe", "invalid_handled", "stale_correct", "revoked", "unrevoked", "exposure_steps", "max_exposure_ms", "mean_revoke_ms", "solver_revoke_ns", "evaluations", "eval_reduction_pct"})
	for _, m := range sessMetrics {
		cw.Write([]string{
			"S01_S09", m.Engine, strconv.Itoa(m.TotalSteps),
			strconv.Itoa(m.TP), strconv.Itoa(m.TN), strconv.Itoa(m.FP), strconv.Itoa(m.FN),
			m.FAR(), m.FRR(), m.DetectionRate(), m.ExactRate(),
			m.ReqUnknownRate(), m.InvalidRate(), m.StaleRate(),
			strconv.Itoa(m.RevokedCount), strconv.Itoa(m.UnrevokedCount), strconv.Itoa(m.ExposureSteps),
			strconv.FormatInt(m.MaxExposureDelay.Milliseconds(), 10),
			strconv.FormatInt(m.MeanLogicalRevoke.Milliseconds(), 10),
			fmt.Sprintf("%.0f", m.MeanSolverRevokeNs),
			strconv.Itoa(m.Evaluations), fmt.Sprintf("%.2f", m.EvalReductionVsFull),
		})
	}
	for _, m := range dsMetrics {
		cw.Write([]string{
			"D1_D3", m.Engine, strconv.Itoa(m.TotalSteps),
			strconv.Itoa(m.TP), strconv.Itoa(m.TN), strconv.Itoa(m.FP), strconv.Itoa(m.FN),
			m.FAR(), m.FRR(), m.DetectionRate(), m.ExactRate(),
			m.ReqUnknownRate(), "undefined", "undefined",
			"0", "0", "0", "0", "0", "0",
			strconv.Itoa(m.Evaluations), fmt.Sprintf("%.2f", m.EvalReductionVsFull),
		})
	}

	fmt.Print(sb.String())
}
