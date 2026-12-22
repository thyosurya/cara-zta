# Preregistration — Confirmatory Experiment Expansion (`S14`, `E2–E4` `n=10`, `E3` Fine Sweep & Threshold Isolation, `E5_cgroup`)

Written BEFORE implementing `S14` graph generators, editing `k6` scripts, or executing any confirmatory expansion runs.

## 1. Purpose & Addressed Checklist Gaps
This expansion resolves the remaining open empirical items in `CARA_ZTA_Revision_Checklist.md` and `CARA_ZTA_Master_Research_Plan.md` (§9.5–§9.7, §11.2, §6.4):
1. **Confirmatory Repetition Power (`P0 #4`):** Upgrade HTTP paired experiments `E2`, `E3`, `E4a`, and `E4b` from exploratory `n = 3` to **`n = 10`** paired repetitions (minimum exact two-sided Wilcoxon signed-rank $p = 2 / 2^{10} \approx 0.00195 < 0.01$).
2. **Unconfounded `E3` Threshold Isolation & Fine `1 <= K < 10` Sweep (`P1 #11`):**
   - Inspection of `BuildExtendedCSP(..., 250, 500, seed=42)` (`dependency.Graph.Knows`) revealed that `4` out of `250` random attributes (`attr_1, attr_35, attr_202, attr_234`) appear in `0` constraints. Sequential indexing (`attr_0..attr_{K-1}`) in initial `E3` (`n=3`) triggered `!graph.Knows("attr_1")` (`engine.go` incomplete-metadata safety rule, Plan §6.4 Condition 3) at every $K \ge 2$, rather than isolating the `ClosureBound` size cutoff (`|Closure| > 0.5 * 507 = 253.5`, Plan §6.4 Condition 2).
   - Expanded `E3` (`n = 10`, `500 RPS`, `G5`, `GOMAXPROCS=2`) cleanly separates both mechanisms:
     - **Track A (`SKIP_ATTRS=1,35,202,234`, `K ∈ {0, 1, 2, 5, 8, 10, 40, 65, 66, 120, 200}`):** Sweeps fine $1 \le K < 10$ plus the exact mathematical `ClosureBound` transition boundary (`K=65` gives `|Closure|=253 <= 253.5` incremental vs `K=66` gives `|Closure|=256 > 253.5` full fallback).
     - **Track B (`U002_unindexed`, `K=2` sequential `attr_0, attr_1` with `SKIP_ATTRS=""`):** Explicitly verifies Plan §6.4 Condition 3 (conservative `FULL` fallback upon unindexed context attributes despite `|Closure|=3`).
3. **Diverse Policy Graph Topologies (`S14`, `P1 #11`):** Evaluate `B3_full`, `P1_closure`, and `P1_budget` (`FallbackRatio = 0.5`) across four `G5`-scale (`250 vars / 500 cons`) topologies over `n = 10` independent graph instances (`graphseeds=10`, `3` event reps/instance, `500` updates/run) at `changed_fraction ∈ {0.01, 0.05, 0.25}`:
   - `T1_uniform`: Baseline uniform random DAG (`MaxArity=3, DepProb=0.20`).
   - `T2_zipf_hub`: Power-law variable popularity ($P(v_i) \propto (i+1)^{-1.2}$ across all `250` variables).
   - `T3_multiparent_dag`: Layered multi-parent diamond DAG (`MaxDeps=3, DepProb=0.35`, up to `3` upstream constraint dependencies per node).
   - `T4_clustered`: Modular `10`-cluster microservice partition (`25v/50c` per service module, `10%` cross-module coupling).
4. **Actual Linux Cgroup v2 Quota + Client/Server VM Isolation (`E5_cgroup`, `P0 #3`):**
   - Run `authorization-server` (`GOOS=linux GOARCH=amd64`) inside **WSL2 Debian (`Linux 6.6.87.2-WSL2`, systemd cgroup v2)** confined via `systemd-run --user --scope -p CPUQuota=200% -p MemoryMax=512M` (verified kernel limits: `cpu.max = 200000 100000`, `memory.max = 536870912`, matching `deployments/docker-compose.yml`).
   - Drive load from Windows `k6.exe` over the virtualized WSL2 network interface (`172.17.209.133`), sweeping the full `E2` stress ladder (`1000, 2000, 3500, 5000, 6500` RPS, `G5`, `n = 10` balanced pairs = `100` runs).
   - Record per-run kernel cgroup v2 deltas (`cg_usage_sec`, `cg_nr_throttled`, `cg_throttled_sec`, `cg_mem_peak_mb`).
   - Explicit validity boundary: While OS kernel, Go runtime, TCP VM bridge, and Linux CFS bandwidth throttling are genuinely separated, the Windows host and WSL2 Linux guest share the same physical CPU package and RAM.

## 2. Protocol & Exclusion Controls
- Same protocol as `PREREGISTRATION_system_extended.md`: `FallbackRatio = 0.5` (`ClosureBound`), `WarmupDuration = 3s` (`2s` for `E4a`), `MeasureDuration = 8s` (`10s` for `E1`, `60s` for `E4c` preserved unchanged), `EVENT_PROB = 0.5`, balanced baseline order alternating on `rep` and stage index.
- All runs are retained unless a server crash or failed `k6` JSON export occurs (any failure is reported explicitly, never dropped silently).
- Existing `E1` (`n=6`, unconstrained host) and `E4c` (`60s` sustained load) datasets remain preserved as part of the complete experimental suite.
