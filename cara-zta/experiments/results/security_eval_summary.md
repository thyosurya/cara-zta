# Security Evaluation Summary (S01–S10 & D1–D3)

## 1. Active Session Scenarios (S01–S09)

| Engine | Steps | TP | TN | FP | FN | FAR | FRR | Detection | Exact Match | Req-Unknown Fail-Safe | Invalid Rej/Deny | Stale Correct | Revoked / Total | Exposure Steps | Max Exposure | Mean Logical Revoke | Solver Revoke (ns) | Evaluations | Work Reduction vs B3 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| B0_static | 348 | 0 | 264 | 0 | 84 | 100.00% | 0.00% | 0.00% | 75.86% | 0.00% | 0.00% | 0.00% | 0 / 9 (unrev=9) | 84 | 16s | 0s | 0 | 0 | 100.0% |
| B1_per10s | 348 | 10 | 264 | 0 | 74 | 88.10% | 0.00% | 11.90% | 78.74% | 12.28% | 74.19% | 9.38% | 6 / 9 (unrev=3) | 74 | 10s | 5.5s | 8520 | 181 | 91.5% |
| A1_no_unk | 348 | 27 | 264 | 0 | 57 | 67.86% | 0.00% | 32.14% | 83.33% | 0.00% | 83.87% | 0.00% | 5 / 9 (unrev=4) | 57 | 12s | 0s | 7268 | 37 | 98.3% |
| B3_full | 348 | 84 | 264 | 0 | 0 | 0.00% | 0.00% | 100.00% | 100.00% | 100.00% | 100.00% | 100.00% | 9 / 9 (unrev=0) | 0 | 0s | 0s | 6133 | 2136 | 0.0% |
| P1_cara | 348 | 84 | 264 | 0 | 0 | 0.00% | 0.00% | 100.00% | 100.00% | 100.00% | 100.00% | 100.00% | 9 / 9 (unrev=0) | 0 | 0s | 0s | 4866 | 353 | 83.5% |

## 2. Initial Authorization Completeness Datasets (D1=100%, D2=75%, D3=50%, total n=1500)

| Engine | Requests | TP | TN | FP | FN | FAR | FRR | Detection | Exact Match | Req-Unknown Fail-Safe | Evaluations |
|---|---|---|---|---|---|---|---|---|---|---|---|
| B3_full | 1500 | 1115 | 385 | 0 | 0 | 0.00% | 0.00% | 100.00% | 100.00% | 100.00% | 12172 |
| P1_cara | 1500 | 1115 | 385 | 0 | 0 | 0.00% | 0.00% | 100.00% | 100.00% | 100.00% | 12172 |

## 3. Scenario S10 — Concurrent Authorization & Reevaluation

- Workers: 16, Total updates: 16000, Duration: 23.3955ms
- Throughput: 683892 updates/s
- Mean per-worker op latency: 23396 ns (note: single-op p50/p95 below ~0.5 ms OS timer granularity on Windows may read 0 ns; p99=0 ns)
- Oracle mismatches: 0
- Total evaluations: 22258
