# CARA-ZTA: Constraint-Aware Incremental Authorization Reevaluation for Risk-Adaptive Zero Trust Microservices

[![Go Version](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero External Dependencies](https://img.shields.io/badge/Go_Dependencies-0-brightgreen)](#architecture--repository-layout)
[![Code License](https://img.shields.io/badge/Code_License-Apache_2.0-blue.svg)](LICENSE)
[![Data & Figures License](https://img.shields.io/badge/Data_%26_Figures-CC_BY_4.0-lightgrey.svg)](LICENSE-DATA)

Official research artifact and reproducibility repository for **CARA-ZTA**, a three-valued, dependency-aware incremental constraint reevaluation engine and PDP/PEP authorization service for Zero Trust microservices under incomplete, stale, invalid, or conflicting security telemetry.

---

## Overview

Continuous authorization in Zero Trust Architecture (ZTA) faces a fundamental security–performance trade-off:
- **Static or periodic reevaluation** leaves open exposure windows when device posture, identity validity, or behavioral risk degrades mid-session.
- **Event-driven full reevaluation** scans the entire policy constraint set on every telemetry update, saturating Policy Decision Point (PDP) CPU capacity and causing tail-latency contagion to lightweight Policy Enforcement Point (PEP) checks.
- **Naive uncertainty handling** treats missing (`UNKNOWN`), expired (`STALE`), rejected (`INVALID`), or contradictory (`CONFLICTING`) telemetry as implicitly safe (*fail-open*) or allows heuristic risk scores to compensate for violated mandatory policies.

**CARA-ZTA** resolves these issues through four core mechanisms implemented in zero-dependency Go 1.25:
1. **Five-Status Observation Model & Three-Valued Kleene Evaluation (`{T, F, U}`):** Separates transport/integrity validation (HMAC-SHA256, trusted source allow-list, clock-skew guard, conflict window) from observation states (`OBSERVED`, `UNKNOWN`, `STALE`, `INVALID`, `CONFLICTING`) with non-compensatory hard-constraint gating.
2. **DAG-Ordered Incremental Propagation with Status-Change Pruning:** Maps bipartite variable–constraint policies onto a topologically ordered dependency DAG, reevaluating only the affected closure and skipping downstream propagation whenever a constraint's three-valued status does not change.
3. **Deterministic Pre-Execution Fallback (`ClosureBound`):** Switches cleanly to full evaluation before executing wasted solver work whenever the affected closure exceeds `FallbackRatio` (`0.5`) or an unindexed attribute arrives (`!graph.Knows`), avoiding the double-work penalty observed in work-budget abort schemes.
4. **Version-Bound PEP–PDP Contract `(V_c, V_p)`:** Binds session decisions to context and policy versions, deterministically rejecting stale enforcement checks (`409 Conflict`).

---

## Key Empirical Highlights

All claims in the accompanying study are backed by preregistered, four-layer experiments whose aggregated per-run CSVs, statistical reports, and 300 DPI figures are included in this repository:

| Evaluation Layer | Suite / Scenario | Key Verified Findings (`P1_cara` vs. Baselines) | Artifact Location |
| :--- | :--- | :--- | :--- |
| **Layer 1: Security & Correctness** | `S01–S10`, `D1–D3` (vs. independent oracle) | **0.00% FAR / 0.00% FRR**, **100.00% Exact Match** across 348 active-session steps and 1,500 incomplete-context initial requests (`D1–D3`), **83.5% fewer evaluations** than `B3_full`; `0` mismatches across 16,000 concurrent events (`S10`). | [`security_eval_summary.md`](cara-zta/experiments/results/security_eval_summary.md) |
| **Layer 2: Component Ablation** | `A-Rand`, `A-Sess` (n=10 graph seeds) | Graph indexing without `UnknownTrigger` (`A1`) leaks **30.8–121.7 unsafe allows/run**; enabling `UnknownTrigger` (`A2`, `A3`) drives unsafe allows to **0.0** across all scales (`G3–G5`). | [`pilot5b_ablation_session_summary.md`](cara-zta/experiments/results/pilot5b_ablation_session_summary.md) |
| **Layer 3: Scale, Crossover & Topologies** | `S11–S14` (`G1–G5`, 4 topologies) | Up to **97.9% fewer evaluations** (`S11 G4`); crossover near `changed_fraction >= 0.25` (`S12`); `WorkBudget` incurs up to **1.500x evals / 2.330x time** vs. `ClosureBound` (`1.000x`); negative result on single-parent `DepProb <= 0.40` (`S13`, n=20); 4 topologies (`S14`, n=10) confirm `0` mismatches and graceful parity on Zipf hubs (`T2_zipf_hub`). | [`s14_topologies_summary.md`](cara-zta/experiments/results/s14_topologies_summary.md) |
| **Layer 4a: Local HTTP Extended** | `E1` (n=6), `E2`/`E3`/`E4a`/`E4b` (n=10), `E4c` (60s) | `E2` (`6,500 RPS`, `GOMAXPROCS=2`): **0.0 ± 0.0 dropped iters** across 10/10 runs vs. 1,825.5 on `B3_full` (`p=0.0020`), `Enforce p95` **17.6 vs. 100.1 ms**; `E3`: clean `0.0000 -> 1.0000` fallback transition at exact boundary `K=65 -> 66` and `!Knows` (`U002`); `E4b` (HMAC + JSONL audit): retains CPU/latency gains (`p <= 0.0098`); `E4c` (60s): **-98.96% evals**, **-35.3% CPU**, goroutines cleanly return to `6`. | [`SYSTEM_EXTENDED_SUMMARY.md`](cara-zta/experiments/results/system_extended/SYSTEM_EXTENDED_SUMMARY.md) |
| **Layer 4b: Multi-VM Cloud Azure** | `E5_azure`, `E4a_azure` (n=10, Linux cgroup v2) | Separate VMs (`Standard_D4ds_v4 -> Standard_D2s_v4`, `eastasia` Zone 1, `CPUQuota=200%, MemoryMax=512M`, **0.00% HTTP errors** across 130 runs). At `6,500 RPS`: **-50.0% kernel CPU** (`8.09` vs. `16.14 s`), **+7.4% throughput**, `HTTP p50` **0.30 vs. 99.80 ms**, `Enforce p95` **51.5 vs. 151.4 ms**, `HTTP p99` **154.1 vs. 181.0 ms** (`p=0.0020`), peak memory gap narrows to **+5.8%** (`Heap` `0.967x`). Cross-VM revocation (`E4a_azure`): **0.0 leaks**, `T_revoke p95` **0.485 vs. 0.811 ms** (`p=0.0020`). | [`SYSTEM_AZURE_SUMMARY.md`](cara-zta/experiments/results/system_azure/SYSTEM_AZURE_SUMMARY.md) |

---

## Architecture & Repository Layout

```text
.
├── LICENSE                                  # Apache License 2.0 (source code)
├── LICENSE-DATA                             # CC BY 4.0 (datasets, results, docs, figures)
├── NOTICE                                   # Copyright & dual-license attribution notice
├── CITATION.cff                             # Machine-readable citation metadata
├── README.md                                # This reproducibility guide
├── figures/                                 # Publication-grade 300 DPI figures (fig1–fig8)
└── cara-zta/                                # Go 1.25 module (zero external dependencies)
    ├── go.mod
    ├── cmd/
    │   ├── authorization-server/            # HTTP PDP/PEP server
    │   ├── evalsec/                         # Layer 1 security & completeness evaluator (S01–S10, D1–D3)
    │   ├── bench/                           # Layers 2–3 algorithm & ablation benchmark (S11–S14, A-Rand/A-Sess)
    │   ├── analyze/                         # Layer 2–3 paired statistical & bootstrap CI analyzer
    │   └── sysanalyze/                      # Layer 4 paired Wilcoxon / t-test / Hedges' g analyzer
    ├── internal/
    │   ├── secctx/                          # Context model, 5 observation statuses, HMAC/skew/conflict validator
    │   ├── csp/                             # Three-valued Kleene constraint solver & full/incremental modes
    │   ├── dependency/                      # Bipartite-to-DAG dependency graph & topological closure builder
    │   ├── authorization/                   # Risk score, coverage, and non-compensatory decision engine
    │   ├── reevaluation/                    # CARA-ZTA engine, ClosureBound/WorkBudget fallback, B0/B1/B3 & A0–A3
    │   ├── session/                         # Versioned session controller (V_c, V_p) & OS-specific CPU readers
    │   ├── server/                          # HTTP API handlers & JSON/Prometheus metrics endpoints
    │   ├── audit/                           # Structured JSONL audit logger & NopLogger
    │   ├── ztapolicy/                       # Default ZTA microservice policy specification
    │   ├── oracle/                          # Completely independent reference policy oracle
    │   ├── gen/                             # Deterministic graph topology & workload generators (T1–T4)
    │   └── scenarios/                       # S01–S10 attack/staleness suites & D1–D3 generators
    ├── deployments/
    │   ├── Dockerfile                       # Multi-stage Alpine container build
    │   └── docker-compose.yml               # Constrained PDP container (2.0 CPUs, 512 MB RAM)
    └── experiments/
        ├── AZURE_TESTBED_GUIDE.md           # Step-by-step manual & automated Azure 2-VM reproduction guide
        ├── PREREGISTRATION_*.md             # Written preregistration protocols (security, ablation, S13, S14, E1–E5)
        ├── datasets/                        # Generated D1 (100%), D2 (75%), D3 (50%) completeness CSVs
        ├── k6/                              # k6 HTTP load script, local PowerShell & Azure SSH/cgroup runners
        ├── scripts/                         # Publication figure generator (300 DPI)
        └── results/                         # Aggregated per-run CSVs, environment metadata & statistical reports
```

---

## Requirements

| Component | Required For | Version Used in Paper |
| :--- | :--- | :--- |
| **Go** | Unit tests, Layers 1–3, HTTP PDP server, analyzers | Go 1.25.3 (`go.mod` targets `go 1.25`, 0 external deps) |
| **k6** | Layer 4 HTTP benchmarks (`E1–E4c`, `E5_azure`, `E4a_azure`) | k6 v2.0.0 |
| **Python 3** | Figure regeneration (`numpy`, `pandas`, `matplotlib`) & Azure runner (`azure_runner.py`) | Python 3.10+ (tested on Python 3.14 / Ubuntu 24.04 Python 3.12) |
| **Docker** *(optional)* | Containerized PDP deployment | Docker / Compose v2 |
| **Azure CLI + OpenSSH** *(optional)* | Multi-VM Azure cloud confirmation (`E5_azure`, `E4a_azure`) | `az` CLI + Ubuntu 24.04 VMs |

---

## Quick Start & Verification

### 1. Run All Go Unit & Integration Tests
From the repository root:

```bash
cd cara-zta
go test -v ./...
```

This verifies the three-valued Kleene solver, HMAC/clock-skew/conflict validation, DAG closure construction, non-compensatory decision rules, independent oracle parity across all scenarios, session version consistency (`409 Conflict`), and HTTP handlers.

### 2. Run the HTTP PDP/PEP Server Locally (or via Docker)

```bash
cd cara-zta
go run ./cmd/authorization-server -addr :8080 -engine P1_cara -fallback 0.5 -extra-vars 100 -extra-cons 250
```

Or build and run with Docker Compose (`cpus: "2.0"`, `mem_limit: 512m`):

```bash
cd cara-zta/deployments
docker compose up --build
```

**Exposed HTTP API Endpoints:**
- `GET  /healthz` — Liveness probe
- `GET  /metrics` / `GET /metrics/prom` — Engine evaluation counts, solver timing, fallback rate, CPU & memory telemetry (JSON / Prometheus format)
- `POST /api/v1/authorize` — Initial authorization & session creation (returns decision + `(V_c, V_p)`)
- `POST /api/v1/sessions/{id}/events` — Context signal ingestion (triggers incremental/full reevaluation)
- `POST /api/v1/sessions/{id}/enforce` — Version-checked PEP enforcement (returns `409 Conflict` on stale `V_c`/`V_p`)
- `GET  /api/v1/sessions/{id}` — Inspect active session state & versions
- `POST /api/v1/policy/bump` — Increment global policy version `V_p`

---

## Reproducing All Four Experimental Layers

All commands below assume your working directory is `cara-zta/` unless noted otherwise.

### Layer 1: Security Evaluation (`S01–S10`) & Incomplete Context Datasets (`D1–D3`)

```bash
go run ./cmd/evalsec -datasets experiments/datasets -results experiments/results -count 500
```

Generates `D1_100pct.csv`, `D2_75pct.csv`, `D3_50pct.csv`, `security_eval.csv`, and `security_eval_summary.md`.

### Layers 2–3: Component Ablation (`A-Rand`, `A-Sess`) & Algorithm Benchmarks (`S11–S14`)

```bash
# Layer 2: Component ablation (random updates & multi-phase active sessions, n=10 graph seeds x 2 reps)
go run ./cmd/bench -scenario ablation -reps 2 -graphseeds 10 -out experiments/results/pilot5_ablation.csv
go run ./cmd/bench -scenario ablation_session -reps 2 -graphseeds 10 -out experiments/results/pilot5b_ablation_session.csv

# Layer 3: Scaling (S11), hub crossover (S12), single-parent density (S13, n=20), 4 topologies (S14, n=10)
go run ./cmd/bench -scenario s11 -reps 5 -out experiments/results/pilot2_s11.csv
go run ./cmd/bench -scenario s12 -reps 5 -out experiments/results/pilot2_s12.csv
go run ./cmd/bench -scenario s13 -n 150 -reps 2 -graphseeds 20 -out experiments/results/pilot4_s13.csv
go run ./cmd/bench -scenario s14 -reps 3 -graphseeds 10 -out experiments/results/s14_topologies.csv
```

Run paired ratio and 95% bootstrap CI analysis on any benchmark CSV:

```bash
go run ./cmd/analyze -in experiments/results/s14_topologies.csv -out experiments/results/s14_topologies_summary.md
```

### Layer 4a: End-to-End HTTP System Benchmarks (`E1–E4c`, Local Host)

On Windows PowerShell (requires `k6.exe` installed; pass `-K6Path` if located elsewhere):

```powershell
# Run an individual suite (E1, E2, E3, E4a, E4b, E4c) or All
.\experiments\k6\run_system_extended.ps1 -Suite E2
.\experiments\k6\run_system_extended.ps1 -Suite All
```

Paired statistical reports (`e1_stats.md` – `e4b_stats_*.md`) are automatically computed via `cmd/sysanalyze` using exact two-sided Wilcoxon signed-rank tests, paired t-tests, rank-biserial `r_rb`, Hedges' `g_z`, and 95% bootstrap CIs.

### Layer 4b: Multi-VM Azure Cloud Confirmation (`E5_azure`, `E4a_azure`)

Full manual provisioning and automated execution instructions (including Azure VNet, NSG lockdown, Accelerated Networking, Linux systemd `cgroup v2` verification for `CPUQuota=200%` / `MemoryMax=512M`, and safe resource-group cleanup) are documented in:

- [`cara-zta/experiments/AZURE_TESTBED_GUIDE.md`](cara-zta/experiments/AZURE_TESTBED_GUIDE.md)

Automated end-to-end orchestration (Provision → Deploy → Run → Pull → Cleanup):

```powershell
.\experiments\k6\run_azure.ps1 -Action All -Suite All
```

> **Note on Raw Logs:** Large per-request raw trace dumps (`raw/*.log`, `*_k6.json`, `dbg_audit*.jsonl`) and transient VM state files (`azure_state.json`) are intentionally excluded via `.gitignore` to keep the repository lightweight. All aggregated per-run CSVs and statistical summaries needed to audit every table and figure in the manuscript are committed under `cara-zta/experiments/results/`.

### Regenerating All 8 Publication Figures (300 DPI)

From the **repository root** (requires Python 3 with `numpy`, `pandas`, and `matplotlib`):

```bash
python cara-zta/experiments/scripts/generate_figures.py
```

This deterministically regenerates `figures/fig1_architecture.png` through `figures/fig8_e5_azure.png` directly from the empirical CSV files under `cara-zta/experiments/results/`.

---

## Acknowledgments

No external institutional grant funding was received for this study. The author gratefully acknowledges **Microsoft** for providing cloud computing credits through the **Microsoft Azure for Students** program, which enabled the provisioning of physically isolated multi-VM Linux testbeds for empirical cloud experimentation, validation, and synthesis in this research. The author also thanks **M.R.T.** for personal material support throughout this research.

---

## Licensing

This repository uses a **dual-licensing model** to maximize software reusability while preserving proper academic attribution for empirical data and figures:

- **Source Code (`*.go`, `*.py`, `*.ps1`, `*.js`, `Dockerfile`, `docker-compose.yml`):** Licensed under the **Apache License 2.0** — see [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
- **Datasets, Experimental Results, Documentation & Figures (`cara-zta/experiments/datasets/`, `cara-zta/experiments/results/`, `cara-zta/experiments/*.md`, `figures/`):** Licensed under **Creative Commons Attribution 4.0 International (CC BY 4.0)** — see [`LICENSE-DATA`](LICENSE-DATA).

---

## Citation

If you use **CARA-ZTA**, its benchmark harness, or its empirical datasets in your work, please cite this repository (see also [`CITATION.cff`](CITATION.cff)):

```bibtex
@software{martuah2026carazta,
  author       = {Martuah, Moh. Radithyo Surya},
  title        = {{CARA-ZTA}: Constraint-Aware Incremental Authorization Reevaluation for Risk-Adaptive Zero Trust Microservices},
  year         = {2026},
  publisher    = {GitHub},
  url          = {https://github.com/thyosurya/cara-zta}
}
```
