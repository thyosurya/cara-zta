# Preregistration — System-Level Load Test (k6, L1–L5)

Written BEFORE running the k6 load test against `cmd/authorization-server`.

## 1. Objective
Measure end-to-end HTTP authorization/reevaluation/PEP latency (`p50`, `p95`, `p99`), achieved throughput, component-level breakdown (`solver_ns`, `store_ns`), server CPU seconds, and Go heap/sys memory across workload stages L1 (100 RPS), L2 (250 RPS), L3 (500 RPS), L4 (750 RPS), and L5 (1,000 RPS) (Plan §9.6 & §10.2).

## 2. Experimental Setup
- Target server: `cmd/authorization-server` compiled binary (`go build`), comparing `B3_full` vs `P1_cara` (`FallbackRatio = 0.5`).
- Policy model: ZTA core policy augmented to G4 scale (`-extra-vars 100 -extra-cons 250`, ~257 constraints total) so solver cost inside a realistic microservice policy network is observable alongside HTTP serialization.
- Workload (`experiments/k6/load_test.js`): `constant-arrival-rate`, `DURATION = 10s` per stage after a `3s` smoke/warm-up, `EVENT_PROB = 0.5` (50% context change events updating `network`, 50% PEP enforcement requests checking `(V_c, V_p)` consistency).
- Single-machine limitation stated upfront: load generator (`k6.exe`) and `authorization-server` run on the same Windows host (`127.0.0.1`), so CPU contention is documented as a validity boundary (§9.6).
- Engines tested in balanced order per stage; raw k6 JSON summary and server `/metrics` snapshots saved under `experiments/results/system/`.

