# Preregistration — Security Scenarios (S01–S10) & Completeness Datasets (D1–D3)

Written BEFORE running `cmd/evalsec`.

## 1. Objective
Validate safety, policy fidelity against an independent specification oracle (`internal/oracle`), trust-boundary defenses, revocation latency, and exposure windows across scenarios S01–S10 (Plan §9.3) and completeness datasets D1 (100%), D2 (75%), and D3 (50%) (Plan §9.4).

## 2. Fixed Policy & Engines
- Policy (`ztapolicy.DefaultSpec`): `RiskThreshold = 40.0`, `MinCoverage = 0.5`, `NetworkWeight = 1.0`, `BehaviorWeight = 2.0`, privileged rules for `operation == "admin"` or `resource_sensitivity == "high"`, HMAC-SHA256 validation, allowed-source map, `MaxClockSkew = 5s`, `ConflictWindow = 10s`.
- `FallbackRatio = 0.5` (`ClosureBound`).
- Engines compared: `B0_static`, `B1_per10s` (10s periodic interval), `A1_no_unk` (dependency graph without unknown/stale trigger), `B3_full` (full CSP solve on every valid event), `P1_cara` (CARA-ZTA).

## 3. Outcomes & Confusion Matrix Convention (Plan §10.1 & §10.6)
- Positive class: `oracle != ALLOW` (`DENY`, `SUSPEND`, `REEVALUATE`); Negative class: `oracle == ALLOW`.
- Metrics: `TP`, `TN`, `FP`, `FN`, `FAR`, `FRR`, `DetectionRate` (reported `undefined` when denominator is 0), `ExactMatchRate` (4-class exact match), `RequiredUnknownFailSafeRate`, `InvalidSignalRejectionRate`, `StaleSignalHandlingCorrectness`, `RevokedCount`, `UnrevokedCount`, `ExposureSteps`, `MaxExposureDelay`, `MeanLogicalRevoke`, `MeanSolverRevokeNs`, `Evaluations`, `EvalReductionVsFull`.
- Concurrency S10: 16 concurrent goroutines × 1,000 updates (16,000 total) reporting mismatches, throughput, and solver p50/p95/p99 latencies.
- Hypotheses (H3, H4): `P1_cara` and `B3_full` achieve 0 `FN`/0 `FP`/100% exact match vs `oracle` across S01–S10 and D1–D3 while `P1_cara` cuts constraint evaluations compared with `B3_full`, and eliminates the exposure windows of `B0_static`, `B1_per10s`, and `A1_no_unk`.

