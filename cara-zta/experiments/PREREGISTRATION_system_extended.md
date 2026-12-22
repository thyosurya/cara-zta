# Preregistration — Extended System-Level Evaluation (E1–E4)

Written BEFORE executing extended system experiments against `cmd/authorization-server`.
Pilot calibration (`pilot_g5`, 2000/4000/6000 RPS on `B3_full` under `GOMAXPROCS=2`) was run solely to select the stress-test RPS ladder (`1000..6500` RPS) and is excluded from confirmatory analysis.

## 1. Environment & Validity Boundaries (§9.6)
- **Host Hardware & OS:** Microsoft Windows 11 Home Single Language, 13th Gen Intel(R) Core(TM) i7-13700HX (16C / 24T), 15.7 GB RAM.
- **Runtime & Tools:** Go `go1.25.3 windows/amd64`, Grafana `k6.exe v2.0.0 (go1.26.3, windows/amd64)`.
- **Container Note:** Docker Desktop Linux engine daemon is unavailable on this host; `deployments/docker-compose.yml` resource constraint (`cpus: "2.0"`) is modeled on the PDP process via `GOMAXPROCS=2` for bounded-capacity stress, broad-impact, security-overhead, and soak tests (leaving remaining host logical cores for `k6`).
- **Single-Host Loopback Limitation:** Load generator (`k6.exe`) and `authorization-server.exe` share the same Windows host over `127.0.0.1`, creating shared memory bus and OS scheduler contention at high RPS.

## 2. Fixed Protocol Parameters
- `FallbackRatio = 0.5` (`P1_cara`, `ClosureBound`), `DecisionTTL = 10m`, `EVENT_PROB = 0.5` (for standard/stress/H5/soak suites).
- Warm-up (`3s`) runs prior to resetting/snapshotting pre-measurement `/metrics`; all reported deltas isolate the measurement window (`10s` for E1/E4a/E4b, `8s` for E2/E3, `60s` for E4c).
- Execution order is balanced across repetitions (`rep % 2 == 0` runs `B3_full` first; `rep % 2 == 1` runs `P1_cara` first).
- Exclusion criterion: Runs are excluded only if the server exits prematurely or k6 fails to write valid summary output (any such failure is logged, not silently dropped).

## 3. Sub-Experiments
- **E1 — Multi-Repetition Statistical Validation (`G4`, unconstrained host, §9.7 & §11.2):**
  - Stages: `L1 (100)`, `L3 (500)`, `L5 (1,000)` RPS; `extra-vars=100`, `extra-cons=250` (257 constraints); `n = 6` paired balanced reps per stage (`36` runs).
  - Why `n = 6`: satisfies `n >= 5` and yields exact two-sided Wilcoxon signed-rank minimum achievable $p = 2/2^6 = 0.03125 < 0.05$.
  - Inference unit: run-level summaries (paired across `(stage, rep)`), reporting `median [IQR]`, `mean ± SD`, paired ratio median + bootstrap 95% CI, exact two-sided Wilcoxon $p$, rank-biserial $r$, paired $t$-test, and Hedges' $g_z$.
- **E2 — G5 Scale + Resource-Bounded Stress Sweep (`GOMAXPROCS=2`, §9.5 & §9.6):**
  - Policy: `G5` (`extra-vars=250`, `extra-cons=500`, 507 constraints total).
  - Stages: `1000`, `2000`, `3500`, `5000`, `6500` RPS (`PRE_VUS=512`, `MAX_VUS=2048`), `n = 3` balanced reps per stage (`30` runs).
  - Outcome: throughput ceiling, `dropped_iterations`, `HTTP p50/p95/p99`, `Event p95/p99`, CPU seconds, constraint evaluations.
- **E3 — Broad-Impact Context Shift Curve (H5 at HTTP Layer, §11.1):**
  - Policy: `G5` (`250` vars / `500` cons), `GOMAXPROCS=2`, `500` RPS, `n = 3` balanced reps (`30` runs).
  - Independent variable: `BATCH_ATTRS` mutated per `/events` call (`K ∈ {0 (network-only), 10, 40, 120, 200}`).
  - Expectation (H5): as `|Closure(changed)| / 507` crosses `FallbackRatio = 0.5`, `P1_cara` triggers controlled `FULL` fallback (`cara_event_mode_full`) and converges cleanly to `B3_full` latency/eval cost.
- **E4 — ZTA Lifecycle, Security Hardening Cost, & Soak Stability (§9.6, §10.6, §14.2):**
  - **E4a (Privileged Revocation `T_revoke` & Consistency, `G4`, `300` RPS, `n = 3`):** Compares `B3_full`, `P1_cara`, and `B1_per10s` (`10s` periodic interval) on privileged sessions (`operation=admin`, `resource_sensitivity=high`). Measures HTTP `T_revoke` (`Event` compromise -> `Enforce` `403 Forbidden`), unauthorized allows after compromise, and stale `(V_c - 1)` `409 Conflict` enforcement rate.
  - **E4b (Security Hardening Overhead, `G4`, `GOMAXPROCS=2`, `1,000` RPS, `n = 3`):** Compares `{baseline (NopLogger, no HMAC)}` vs `{hardened (-hmac-secret + -audit-log JSONL)}` for both `B3_full` and `P1_cara`.
  - **E4c (60-second Steady Soak, `G5`, `GOMAXPROCS=2`, `1,000` RPS):** Compares `B3_full` vs `P1_cara` over `60s` with `/metrics` sampled every `10s` (`heap_alloc_bytes`, `sys_bytes`, `goroutines`, cumulative CPU, latency).

