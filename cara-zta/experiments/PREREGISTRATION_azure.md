# Preregistration — Azure Multi-VM Cloud Confirmation (`E5_azure`, `E4a_azure`)

Written BEFORE provisioning any Azure cloud VM, writing cloud orchestration scripts, or executing any Azure benchmark run.

## 1. Purpose & Addressed Validity Gap
This follow-up cloud confirmation closes the final open infrastructure item (`P0 #3`) in `CARA_ZTA_Revision_Checklist.md` and `CARA_ZTA_Manuscript_IMRAD.md` (§3.4.1 / §5.5): eliminating shared physical CPU package, RAM bus contention, and local virtual loopback between the load generator and PDP server.

## 2. Cloud Topology & Resource Constraints (`eastasia`)
Subscription policy on `Azure for Students` restricts deployments to 5 regions with a 6-vCPU regional quota and 4-vCPU per-family limit (`indonesiacentral` exposes 0 quota-eligible x64 D/E/F SKUs). Accordingly, both VMs are provisioned in **`eastasia`** inside a dedicated VNet/Subnet (`10.20.1.0/24`) with **Accelerated Networking enabled**:
1. **PDP Server VM (`cara-pdp-srv`):** `Standard_D2s_v4` (`2 vCPU, 8 GB RAM`, x64, Ubuntu 24.04 LTS, Linux kernel cgroup v2).
   - Executes `authorization-server-linux` (`GOOS=linux GOARCH=amd64`, standard Linux `GOMAXPROCS`) confined per run in an isolated systemd scope via `sudo systemd-run --scope -p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0`, strictly matching `deployments/docker-compose.yml` (`cpus: "2.0", mem_limit: 512m`) while recording kernel `cpu.stat` (`usage_usec`, `nr_throttled`, `throttled_usec`) and `memory.peak`.
2. **Load Generator VM (`cara-k6-client`):** `Standard_D4ds_v4` (`4 vCPU, 16 GB RAM`, x64, Ubuntu 24.04 LTS, native Linux `k6`).
   - Sized at 2x the PDP vCPU budget (within the 6-vCPU regional cap across distinct VM families `standardDSv4Family` and `standardDDSv4Family`) so client load generation does not saturate before the PDP.
   - Communicates exclusively over the Azure VNet private IPv4 (`10.20.1.x`). Inter-VM baseline ping RTT (`min/avg/max/mdev`) is recorded in `environment_azure.json`.

## 3. Suites & Experimental Design (`n = 10` Paired Repetitions)
Minimum exact two-sided Wilcoxon signed-rank $p$-value: $p = 2 / 2^{10} \approx 0.00195 < 0.01$.
1. **`E5_azure` (Cgroup v2 Multi-VM Stress Sweep, `G5` `250 extra vars / 500 extra cons`):**
   - Load ladder: `{1000, 2000, 3500, 5000, 6500}` RPS (`EVENT_PROB = 0.5`, `PRE_VUS = 512`, `MAX_VUS = 2048`), `FallbackRatio = 0.5` (`ClosureBound`), Warm-up `3s`, Measurement `8s`.
   - Balanced run order alternating `B3_full -> P1_cara` vs `P1_cara -> B3_full` across `(stage_idx + rep) % 2`, totaling `100` isolated runs (`5 levels x 10 pairs x 2 engines`).
2. **`E4a_azure` (Cross-VM Privileged Revocation & Version Consistency, `G4` `100 extra vars / 250 extra cons`):**
   - Target `300 RPS` (`MODE = revoke`, `admin/high`, `PRE_VUS = 64`, `MAX_VUS = 256`), Warm-up `2s`, Measurement `8s`.
   - Counterbalanced 3-way engine rotation (`B3_full`, `P1_cara`, `B1_per10s`) across `rep = 0..9` (`30` isolated runs total), measuring `revoke_blocked`, `revoke_leaked`, `stale_conflict_ok` (`409` / `version_mismatch`), `revoke_rt_p50/p95/p99_ms`, `srv_evals_delta`, and kernel `cg_usage_sec` / `cg_mem_peak_mb`.

## 4. Inclusion, Exclusion & Cleanup Rules
- All runs are retained unless a server crash, cgroup setup failure, or missing `k6` JSON summary occurs (any failure is logged explicitly, never dropped silently).
- Analysis uses `cmd/sysanalyze` with run-level paired summaries (`n = 10`).
- Existing `E5_cgroup` (WSL2) and `E4a` (Windows host) datasets remain preserved as separate platform regimes for transparent cross-environment comparison.
- Upon downloading all CSVs, stats, and metadata into `cara-zta/experiments/results/system_azure/`, `rg-cara-zta-exp` is deleted immediately (`az group delete --yes`).
