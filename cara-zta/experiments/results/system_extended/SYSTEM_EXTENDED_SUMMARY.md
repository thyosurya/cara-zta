# CARA-ZTA Extended System-Level Evaluation Summary (`E1–E4c`)

Preregistered in `experiments/PREREGISTRATION_system_extended.md` and `experiments/PREREGISTRATION_expansion.md`. (Linux cgroup v2 and client/server isolation are validated separately on dedicated Azure VMs under `experiments/results/system_azure/`.)

## Environment & Validity Boundaries (`environment.json`)
- **Host:** Microsoft Windows 11 Home Single Language, 13th Gen Intel(R) Core(TM) i7-13700HX (16 cores / 24 logical CPUs), 15.7 GB RAM.
- **Software:** Go `go1.25.3 windows/amd64`, Grafana `k6.exe v2.0.0 (go1.26.3, windows/amd64)`.
- **Windows Host Mode (`E1–E4c`):** Used for controlled single-host HTTP evaluation (`E1` baseline, `E2` loopback stress, `E3` fallback boundary sweep, `E4a` local revocation, `E4b` HMAC+audit tax, and `E4c` 60s sustained load). `deployments/docker-compose.yml` (`cpus: "2.0"`) is modeled in `E2`, `E3`, `E4b`, and `E4c` via `GOMAXPROCS=2` on `authorization-server.exe` while `k6.exe` runs unconstrained over `127.0.0.1` loopback. True Linux cgroup v2 (`CPUQuota=200%, MemoryMax=512M`) and physically separated client/server VMs are confirmed in `experiments/results/system_azure/` (`E5_azure` & `E4a_azure`).

---

## E1 — Multi-Repetition Statistical Validation (`G4`, `n = 6` Balanced Pairs, Loopback)
Full statistical table: `e1_stats.md` (`e1_multirep.csv`, 36 runs; `extra-vars=100, extra-cons=250`, 257 constraints).
At `n = 6`, exact two-sided Wilcoxon minimum achievable $p$-value is $2 / 2^6 = 0.03125$.

| Stage | Metric | `B3_full` Mean ± SD (Med) | `P1_cara` Mean ± SD (Med) | Ratio (`P1/B3`) [95% Boot CI] | Wilcoxon $p$ ($r_{\text{rb}}$) | Paired $t$ $p$ (Hedges' $g_z$) |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `L1_100` | Evals | 139,465 ± 4,489 (140,194) | 8,724 ± 10 (8,726) | 0.062x [0.061, 0.065] | 0.0312 (-1.00) | 0.0000 (-24.55) |
| `L1_100` | Solver Sum (ms) | 254.43 ± 146.70 (236.09) | 52.32 ± 18.90 (53.93) | 0.243x [0.115, 0.444] | 0.0312 (-1.00) | 0.0157 (-1.23) |
| `L1_100` | HTTP p95 (ms) | 4.287 ± 2.866 (3.732) | 2.970 ± 1.573 (3.237) | 0.912x [0.310, 1.379] | 0.5625 (-0.33) | 0.3348 (-0.37) |
| `L3_500` | Evals | 685,419 ± 8,219 (684,134) | 35,400 ± 39 (35,407) | 0.052x [0.051, 0.052] | 0.0312 (-1.00) | 0.0000 (-66.75) |
| `L3_500` | Solver Sum (ms) | 614.37 ± 56.43 (599.55) | 154.82 ± 31.97 (139.60) | 0.238x [0.226, 0.287] | 0.0312 (-1.00) | 0.0000 (-12.72) |
| `L3_500` | Event p99 (ms) | 2.002 ± 0.223 (1.881) | 1.219 ± 0.207 (1.137) | 0.595x [0.564, 0.663] | 0.0312 (-1.00) | 0.0000 (-5.55) |
| `L3_500` | HTTP p99 (ms) | 1.754 ± 0.234 (1.655) | 1.231 ± 0.211 (1.144) | 0.695x [0.652, 0.755] | 0.0312 (-1.00) | 0.0001 (-4.05) |
| `L3_500` | CPU Delta (s) | 3.253 ± 0.430 (3.211) | 2.646 ± 0.559 (2.305) | 0.813x [0.713, 0.901] | 0.0312 (-1.00) | 0.0028 (-1.88) |
| `L5_1000` | Evals | 1,350,578 ± 5,275 (1,350,920) | 70,794 ± 45 (70,814) | 0.052x [0.052, 0.053] | 0.0312 (-1.00) | 0.0000 (-203.34) |
| `L5_1000` | Solver Sum (ms) | 1,438.86 ± 406.80 (1,623.53) | 259.32 ± 93.71 (286.72) | 0.177x [0.143, 0.202] | 0.0312 (-1.00) | 0.0003 (-3.13) |
| `L5_1000` | Event p99 (ms) | 2.296 ± 0.210 (2.285) | 1.260 ± 0.117 (1.258) | 0.550x [0.531, 0.566] | 0.0312 (-1.00) | 0.0000 (-8.03) |
| `L5_1000` | HTTP p99 (ms) | 2.085 ± 0.289 (2.136) | 1.542 ± 0.223 (1.632) | 0.748x [0.686, 0.786] | 0.0312 (-1.00) | 0.0002 (-3.34) |
| `L5_1000` | CPU Delta (s) | 6.414 ± 1.020 (6.734) | 4.609 ± 0.449 (4.781) | 0.712x [0.678, 0.790] | 0.0312 (-1.00) | 0.0007 (-2.56) |
| `L5_1000` | Sys (MB) | 38.76 ± 0.21 (38.89) | 47.22 ± 1.28 (47.64) | 1.229x [1.186, 1.239] | 0.0312 (+1.00) | 0.0000 (+5.29) |

Negative control (`Enforce p95`): no statistically significant difference (`L3_500`: `0.987x`, $p=0.8438$; `L5_1000`: `0.974x`, $p=0.3125$).

---

## E2 — Confirmatory G5 Stress Sweep Under `GOMAXPROCS=2` (`n = 10` Balanced Pairs)
Full statistical table: `e2_stats.md` (`e2_stress_g5.csv`, 100 runs; `extra-vars=250, extra-cons=500`, 507 constraints). Exact two-sided Wilcoxon minimum achievable $p = 2/2^{10} \approx 0.0020$.

| Stress Level | Achieved it/s Med (`B3` vs `P1`) | Dropped Iters Med (`B3` vs `P1`) | HTTP p95 Med (`B3` vs `P1`, ms) | Enforce p95 Med (`B3` vs `P1`, ms) | CPU Delta Med (`B3` vs `P1`, s) | Evals Med (`B3` vs `P1`) | Wilcoxon $p$ (`HTTP p95` / `CPU` / `Evals`) |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `S1_1000` | 999.95 vs 999.96 | 0.0 vs 0.0 | 0.579 vs 0.548 | 0.524 vs 0.532 | 3.328 vs 2.375 | 2,279,979 vs 263,574 (`0.116x`) | `0.0020 / 0.0020 / 0.0020` |
| `S2_2000` | 1,999.84 vs 1,999.84 | 0.0 vs 0.0 | 3.081 vs 2.492 | 1.566 vs 1.479 | 5.445 vs 3.500 | 4,334,343 vs 267,580 (`0.062x`) | `0.0273 / 0.0020 / 0.0020` |
| `S3_3500` | 3,499.42 vs 3,499.72 | 0.0 vs 0.0 | 12.960 vs 1.181 (`0.242x`) | 10.504 vs 0.831 (`0.084x`) | 9.391 vs 4.852 (`0.579x`) | 7,322,601 vs 273,610 (`0.037x`) | `0.0020 / 0.0020 / 0.0020` |
| `S4_5000` | 4,687.32 vs **4,996.88** | 1,401.0 vs **0.0** | 133.227 vs **10.945** (`0.100x`) | 128.820 vs **9.255** (`0.082x`) | 14.109 vs **7.445** (`0.534x`) | 9,992,716 vs **279,362** (`0.028x`) | `0.0039 / 0.0020 / 0.0020` |
| `S5_6500` | 6,119.12 vs **6,494.15** | 1,825.5 vs **0.0** (`10/10`) | 99.293 vs **20.156** (`0.201x`) | 100.060 vs **17.602** (`0.176x`) | 14.266 vs **8.914** (`0.619x`) | 9,827,434 vs **285,308** (`0.029x`) | `0.0020 / 0.0020 / 0.0020` |

Confirmatory finding: under `GOMAXPROCS=2`, `B3_full` saturates CPU starting at `3,500–5,000 RPS`, spilling tail latency onto `/enforce` (`128.82 ms` vs `9.26 ms` median at `5,000 RPS`, $p=0.0039$) and dropping `1,825.5` median iterations (`25.07%` median / `24.76%` mean HTTP connect errors) at `6,500 RPS`, whereas `P1_cara` achieves **`0.0 ± 0.0` dropped iterations across all `10/10` runs** at `6,500 RPS` ($p=0.0020$).

---

## E3 — Fine Sweep (`1 <= K < 10`) & Exact Fallback Trigger Isolation (`G5`, `500` RPS, `n = 10`)
Full statistical table: `e3_stats.md` (`e3_broad_h5.csv`, 240 runs, 12 stages).

- **Track A (`SKIP_ATTRS=1,35,202,234`, Indexed Attributes, `ClosureBound` Cutoff):**
  - **`K=0..10` (`K ∈ {0, 1, 2, 5, 8, 10}`):** `k6_fallback_rate = 0.0000` across all `60` `P1_cara` runs (`60` pairs, and `80` pairs through `K=65`); `Evals` scales monotonically from `0.062x` (`K=0`, $p=0.0020$) -> `0.066x` (`K=1`, $p=0.0020$) -> `0.075x` (`K=2`) -> `0.106x` (`K=5`) -> `0.112x` (`K=8`) -> `0.121x` (`K=10`, $p=0.0020$); `Solver Sum` stays `0.204x–0.499x` ($p \le 0.0098$).
  - **`K=40` & `K=65` (`|Closure| = 155` and `253 <= 0.5*507 = 253.5`):** Remains `100%` incremental (`k6_fallback_rate = 0.0000`, `Evals = 0.343x` and `0.526x`, $p=0.0020$). Crucially, right at **`K=65`**, heap-propagation overhead raises `Solver Sum` slightly above full scan (`1.187x`, `366.18` vs `309.97 ms`, $p=0.0039$), empirically validating a conservative `FallbackRatio = 0.5` cutoff.
  - **`K=66..200` (`|Closure| = 256..473 > 253.5`):** Transitions instantaneously at **`K=66`** (`|Closure|=256/507=0.505`) to **`k6_fallback_rate = 1.0000`** (`Evals = 1.032x`, `1.014x`, `0.993x`), tracking `B3_full` HTTP/event p95 closely (`1.025x–1.109x`).
- **Track B (`U002_unindexed`, sequential `attr_0, attr_1`, Unindexed-Attribute Fallback Rule):**
  - Including `attr_1` (`!graph.Knows("attr_1")`) triggers **`k6_fallback_rate = 1.0000`** (`10/10` runs) despite `|Closure|=3`, confirming conservative `FULL` fallback under incomplete dependency metadata independently of closure size.

---

## E4 — ZTA Revocation (`E4a`), Hardening Tax (`E4b`), & 60s Sustained Load (`E4c`)

### E4a — Privileged HTTP Revocation (`300` RPS, `G4`, `n = 10`, `30` runs) (`e4a_revoke.csv`, `e4a_stats.md`)
- `P1_cara`: `blocked = 2,399–2,401` (`Med 2,401.0`), **`leaked = 0.0 ± 0.0` (`leak_rate = 0%`)**, `stale_conflict_ok = 100%`, **`T_revoke p95` median `2.582 ms`** vs `3.782 ms` for `B3_full` (**ratio `0.732x`, $p = 0.0020, r_{\text{rb}} = -1.00$**), **`Evals = 26,180` vs `1,260,294` (`-97.9%`, `0.021x`, $p = 0.0020$)**, `CPU = 0.683x` ($p = 0.0020$).
- `B1_per10s`: **`blocked = 0`, `leaked = 2,400–2,401` (`leak_rate = 100%` within the 10s interval)**.

### E4b — Security Hardening Overhead (`1,000` RPS, `G4`, `GOMAXPROCS=2`, `n = 10`, `40` runs) (`e4b_security_overhead.csv`, `e4b_stats_engines.md`, `e4b_stats_tax.md`)
- Enabling full `-hmac-secret` + JSONL `-audit-log` (`11,512–11,524` lines, `4.10–4.12 MB` per 8s run, `0` dropped iters, `0.00%` errors) introduces a moderate tax (`HTTP p95`: `1.277x` for `B3_full`, $p=0.0488$; `1.279x` for `P1_cara`, $p=0.0840$; `CPU Delta`: `1.147x` $p=0.0098$ and `1.175x` $p=0.0020$).
- Under full hardening, `P1_cara` still significantly outperforms hardened `B3_full` on **`Evals` (`0.064x`, $p=0.0020$)**, **`Solver Sum` (`0.255x`, $p=0.0020$)**, **`CPU` (`0.773x`, $p=0.0020$)**, **`HTTP p95` (`3.571` vs `4.552 ms`, `0.775x`, $p=0.0098$)**, and **`Event p95` (`3.452` vs `4.629 ms`, `0.728x`, $p=0.0195$)**.

### E4c — 60-Second Sustained-Load Test (`1,000` RPS, `G5`, `GOMAXPROCS=2`, `n = 1`) (`e4c_soak_series.csv`, `e4c_soak_summary.csv`)
- Bounded goroutines (`262–263 -> 6`) & sawtooth heap (`25.3–39.6 MB` vs `28.2–45.2 MB`), `0` dropped iters, `0.00%` HTTP error.
- `P1_cara` cuts total 60s `Evals` by **`98.96%`** (`159,849` vs `15,331,173`), `CPU` by **`35.3%`** (`14.52 s` vs `22.44 s`), and `HTTP p99` (`0.583` vs `1.058 ms`).
