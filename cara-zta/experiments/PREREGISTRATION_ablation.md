# Preregistration — Ablation Study (A0–A3) and Baselines (B0, B1, B3)

Written BEFORE running `cmd/bench -scenario ablation`.

## 1. Operational Definitions of Variants (Plan §9.2 & §12)

All engines share the same CSP model, policy (`RiskThreshold = 40`, `MinCoverage = 0.3`, `ActiveSession = true`), and `FallbackRatio = 0.5` (`ClosureBound`). `B3_full` (merged B2/B3) serves as the exact full-solve reference oracle at every update step.

| Engine | CSP | Dependency Graph (`UseGraph`) | Unknown/Stale Trigger (`UnknownTrigger`) | Incremental Pruning (`Prune`) | Reevaluation Trigger |
|---|---|---|---|---|---|
| `B0_static` | Yes | — | — | — | Initial request only (never reevaluates during session) |
| `B1_per10s` | Yes | No | Periodic | No | Full solve every fixed interval (`10s` logical clock; updates arrive every `1s`) |
| `B3_full` | Yes | No | Yes | No | Full solve on every valid context update |
| `A0` | Yes | No | No | No | Full solve only when an `OBSERVED` value changes |
| `A1` | Yes | Yes | No | No | Reevaluates whole `Closure(trig)` only when an `OBSERVED` value changes |
| `A2` | Yes | Yes | Yes | No | Reevaluates whole `Closure(trig)` on any value or status (`UNKNOWN`/`STALE`/`INVALID`) change |
| `A3` (P1) | Yes | Yes | Yes | Yes | Status-change-pruned propagation starting from `Direct(trig)` on any value or status change |

### Planned Contrasts
- **A0 → A1:** Effect of dependency graph mapping (`Closure(trig)` vs full solve) on solver evaluations and latency.
- **A1 → A2:** Effect of explicit unknown/stale triggering on eliminating fail-open decisions (`unsafe_allows` = engine outputs `ALLOW` when `B3_full` outputs `DENY`/`SUSPEND`).
- **A2 → A3:** Effect of status-change-pruned incremental propagation (`Propagate` from `Direct(trig)` vs unpruned evaluation of `Closure(trig)`) on solver evaluations while preserving 0 decision mismatches.
- **B0 / B1 vs A3:** Quantifies the unauthorized exposure window (`unsafe_allows`) and stale-denial window (`over_denies`) of static and periodic reevaluation against event-driven incremental reevaluation.

## 2. Protocol
- **Graphs:** `G3_d0.20` (50v/100c), `G4_d0.20` (100v/250c), `G5_d0.20` (250v/500c).
- **Graph instances:** 10 independent graph seeds per size (`-graphseeds 10`, seeds 42..51), 2 repetitions per instance (`-reps 2`), 300 timed updates per run (`1s` per update, signal freshness `60s`).
- **Changed fraction:** `{0.01, 0.05}` of variables per update.
- **Unit of analysis:** Graph instance (`n = 10` per cell).

