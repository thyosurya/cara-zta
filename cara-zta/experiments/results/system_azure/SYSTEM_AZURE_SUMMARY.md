# Azure Multi-VM Cloud Confirmation Summary (`E5_azure` & `E4a_azure`)

All Azure experiments followed `PREREGISTRATION_azure.md`, using `n = 10` balanced paired repetitions (`Wilcoxon exact minimum p = 0.0020`).

## 1. Provisioned Cloud Topology (`eastasia`, Zone 1, Accelerated Networking)
- **PDP Server VM (`cara-pdp-srv`):** Azure `Standard_D2s_v4` (`2 vCPU, 7,932 MB RAM`, `Intel Xeon Platinum 8272CL @ 2.60GHz`, Ubuntu 24.04 Linux `7.0.0-1020-azure`). Constrained per run under systemd cgroup v2 (`cpu.max = 200000 100000`, `memory.max = 536870912`, `memory.swap.max = 0`).
- **Load Generator VM (`cara-k6-client`):** Azure `Standard_D4ds_v4` (`4 vCPU, 15,983 MB RAM`, `Intel Xeon Platinum 8272CL @ 2.60GHz`), native Linux Grafana `k6 v2.0.0`.
- **Network Path:** Azure VNet Private IPv4 (`10.20.1.5 -> 10.20.1.4`); 30-packet ICMP baseline: `0% loss`, RTT `min/avg/max/mdev = 0.765 / 1.043 / 2.459 / 0.395 ms`.
- **Clean Teardown:** `rg-cara-zta-exp` verified deleted (`RG_EXISTS=false`) immediately after artifact retrieval.

## 2. `E5_azure` — Multi-VM Cloud Stress Sweep (`G5`, `1.000–6.500 RPS`, `n = 10`, `100` runs)
Zero HTTP request errors (`0.00%` error rate) across all `100` runs (`B3_full` and `P1_cara`):
- **S1 (`1.000 RPS`):** Kernel cgroup CPU `3.599 -> 2.185 s` (`0.607x`, `p = 0.0020`), `HTTP p50` `0.465 -> 0.295 ms` (`0.633x`), `Event p95` `1.415 -> 0.802 ms` (`0.549x`, `p = 0.0020`).
- **S2 (`2.000 RPS`):** Kernel CPU `6.214 -> 3.234 s` (`0.517x`, `p = 0.0020`), `Event p95` `3.263 -> 1.683 ms` (`0.572x`, `p = 0.0020`), `Enforce p95` `2.847 -> 1.764 ms` (`0.585x`, `p = 0.0098`).
- **S3 (`3.500 RPS`):** Kernel CPU `10.136 -> 5.314 s` (`0.526x`, `p = 0.0020`), `HTTP p95` `65.341 -> 35.669 ms` (`0.555x`, `p = 0.0098`), `Enforce p95` `41.192 -> 1.478 ms` (`0.041x`, `p = 0.0020`).
- **S4 (`5.000 RPS`):** Kernel CPU `13.749 -> 6.979 s` (`0.509x`, `p = 0.0020`), `HTTP p50` `6.483 -> 0.275 ms` (`0.042x`), `HTTP p95` `102.953 -> 28.271 ms` (`0.280x`, `p = 0.0020`), `Enforce p95` `84.150 -> 22.553 ms` (`0.286x`, `p = 0.0020`).
- **S5 (`6.500 RPS`, Full 2-vCPU Saturation of `B3_full`):**
  - `Achieved it/s`: `6307.36` vs `5441.26` (`1.159x`, `+15.9%`, `p = 0.0020`, `r_rb = +1.00`); `Dropped iters`: `1532.0` vs `7372.5` (`0.211x`, `p = 0.0020`).
  - `HTTP p50 / p95 / p99`: `0.294 / 57.223 / 172.151 ms` vs `161.912 / 243.211 / 284.582 ms` (`0.002x / 0.228x / 0.601x`, all `p = 0.0020`).
  - `Enforce p95`: `50.204` vs `241.907 ms` (`0.201x`, `p = 0.0020`); `Cgroup CPU`: `8.285` vs `16.323 s` (`0.507x`, `p = 0.0020`); CFS Throttles `0.0` vs `7.5` (`p = 0.0039`).
  - **Saturation Memory Reversal (`Cgroup Peak Mem`):** Under lower loads (`S1–S4`), `P1_cara` uses `+24.1%` to `+38.2%` more peak memory (`151.43–199.51 MB` vs `110.10–165.39 MB`); at `S5_6500` saturation, queueing/GC pressure on `B3_full` pushes its peak memory to **`289.32 MB`** vs **`206.26 MB`** on `P1_cara` (`0.726x`, `-27.4%`, `p = 0.0020`). Note: `HTTP p99` is modestly higher on `P1_cara` at `S1–S4` (`7.274` vs `4.488 ms` at `S1`, `187.368` vs `159.986 ms` at `S4`) due to live per-session dependency heap retention before inverting sharply in `P1_cara`'s favor at `S5_6500` (`0.601x`).

## 3. `E4a_azure` — Cross-VM Privileged Revocation (`G4`, `300 RPS`, `n = 10`, `30` runs)
- **`P1_cara` vs `B1_per10s`:** `Revoke Blocked` `2401.0` vs `0.0`, `Revoke Leaked` `0.0` vs `2401.0` (`p = 0.0020`), `Stale Conflict OK` `2401.0` (`100%`).
- **`P1_cara` vs `B3_full`:** Identical `0.0` leaks (`2401.0` vs `2400.5` blocked), while `P1_cara` reduces `Revoke RT p95` to **`0.752` vs `1.119 ms` (`0.676x [0.628, 0.726]`, `p = 0.0020`)**, `Evals` to **`26,180` vs `1,260,035` (`0.021x`, `p = 0.0020`)**, and `Cgroup CPU` to **`1.979` vs `3.047 s` (`0.654x`, `p = 0.0020`)** at `10.61` vs `9.27 MB` peak cgroup memory.
