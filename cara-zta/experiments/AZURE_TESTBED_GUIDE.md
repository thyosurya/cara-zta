# Complete Multi-VM Microsoft Azure Cloud Testbed Guide (`CARA-ZTA`)

This guide documents the cloud topology, hardware/kernel specifications, automated execution workflow (`run_azure.ps1`), and **step-by-step manual provisioning and execution procedures** on Microsoft Azure for the **`E5_azure`** and **`E4a_azure`** confirmation suites ([`PREREGISTRATION_azure.md`](PREREGISTRATION_azure.md)).

It is designed so that any researcher or practitioner can rebuild the entire two-VM testbed from scratch, reproduce every measurement under kernel-enforced Linux `cgroup v2` quotas, and cleanly tear down all cloud resources to avoid idle charges.

---

## 1. Topology Architecture & Design Rationale

The purpose of this Azure testbed is to physically separate the load generator (`k6`) and the Policy Decision Point server (`cara-pdp`) across **two dedicated VMs** inside the same Availability Zone and private Virtual Network, eliminating shared physical CPU package contention, memory bus sharing, local socket backlog artifacts, and virtual loopback shortcuts.

```text
+-----------------------------------------------------------------------+
|  Azure Resource Group: rg-cara-zta-exp (Region: eastasia, Zone: 1)    |
|  VNet: vnet-cara-zta (10.20.0.0/16) | Subnet: snet-exp (10.20.1.0/24) |
|  NSG : nsg-cara-zta (Inbound TCP 22 restricted to <MY_PUBLIC_IP>/32)  |
|                                                                       |
|   +-------------------------------+    HTTP VNet (10.20.1.4:18300+)   |
|   | Client VM: cara-k6-client     | =================================>+
|   | SKU : Standard_D4ds_v4        |                                   |
|   | vCPU: 4 (NUMA0 0-3), 15983 MB |    SSH ControlMaster (exp_key)    |
|   | IP  : 10.20.1.5               | --------------------------------->+
|   | App : k6 v2.0.0 (linux/amd64) |                                   |
|   +-------------------------------+                                   |
|                                     +-------------------------------+ |
|                                     | Server VM: cara-pdp-srv       | |
|                                     | SKU : Standard_D2s_v4         | |
|                                     | vCPU: 2 (NUMA0 0,1), 7932 MB  | |
|                                     | IP  : 10.20.1.4               | |
|                                     | Scope: systemd cgroup v2      | |
|                                     |  CPUQuota=200%, MemMax=512M   | |
|                                     |  MemorySwapMax=0, NOFILE=64k  | |
|                                     +-------------------------------+ |
+-----------------------------------------------------------------------+
```

### Quota & Region/SKU Selection (e.g., Microsoft Azure for Students)
1. Educational and quota-constrained Azure subscriptions (such as **Microsoft Azure for Students**) typically enforce a **6-vCPU regional cap** and **4-vCPU per-VM-family cap** across eligible regions.
2. Pairing **`Standard_D2s_v4` (`2 vCPU`, `standardDSv4Family`)** with **`Standard_D4ds_v4` (`4 vCPU`, `standardDDSv4Family`)** uses the exact `2 + 4 = 6 vCPU` regional budget in **`eastasia` Zone `1`** without exceeding the 4-vCPU per-family ceiling.
3. Sizing the load generator at `2x` the PDP server's vCPU budget (`4 vCPU` vs. `2 vCPU`) ensures `k6` does not saturate before the PDP at up to `2,048` VUs / `6,500 RPS`.
4. Both VMs enable **`--accelerated-networking true`** (SR-IOV) within the same Availability Zone (`zone 1`). The 30-packet idle VNet ICMP ping baseline measured `0%` packet loss with RTT `min/avg/max/mdev = 0.929 / 1.101 / 1.317 / 0.113 ms`, while sustained HTTP/1.1 keep-alive traffic over SR-IOV achieves ~0.24–0.28 ms active RTT.

---

## 2. Node & Runtime Specifications

| Component | Server VM (`cara-pdp-srv`) | Client VM (`cara-k6-client`) | Local Control Workstation |
| :--- | :--- | :--- | :--- |
| **Platform / SKU** | Azure `Standard_D2s_v4` | Azure `Standard_D4ds_v4` | Local host (`go` cross-build + `az`) |
| **Region & Zone** | `eastasia`, Zone `1` | `eastasia`, Zone `1` | Local |
| **CPU & Architecture** | `Intel(R) Xeon(R) Platinum 8272CL CPU @ 2.60GHz` (`x86_64`) | `Intel(R) Xeon(R) Platinum 8272CL CPU @ 2.60GHz` (`x86_64`) | `i7-13700HX` (`amd64`) |
| **vCPU / OS Memory** | `2 vCPU` (NUMA node0: `0,1`), `7,932 MB` RAM | `4 vCPU` (NUMA node0: `0-3`), `15,983 MB` RAM | `16` cores / `24` logical, `15.7 GB` RAM |
| **OS Image & Kernel** | `Canonical:ubuntu-24_04-lts:server:latest`, Kernel `7.0.0-1020-azure` (`#21~24.04.2-Ubuntu SMP PREEMPT`) | `Canonical:ubuntu-24_04-lts:server:latest`, Kernel `7.0.0-1020-azure` (`#21~24.04.2-Ubuntu SMP PREEMPT`) | Windows 11 + Go `1.25.3` |
| **OS Disk** | `30 GB` `StandardSSD_LRS` | `30 GB` `StandardSSD_LRS` | Local SSD |
| **Private Network** | `10.20.1.4` (`snet-exp`, Accelerated Networking) | `10.20.1.5` (`snet-exp`, Accelerated Networking) | SSH access only (`/32` operator IP) |
| **Isolation / Runtime** | `sudo systemd-run`: `CPUQuota=200%`, `MemoryMax=512M`, `MemorySwapMax=0`, `LimitNOFILE=65536` | `k6 v2.0.0` (`linux/amd64`), `RLIMIT_NOFILE=65536`, `python3` (`azure_runner.py`) | `az` CLI, `ssh`, `scp` |

---

## 3. Local Workstation Prerequisites

1. **Go toolchain (`go 1.25+`)** for cross-compiling the Linux server binary (`GOOS=linux GOARCH=amd64`) and building `cmd/sysanalyze`.
2. **Authenticated Azure CLI (`az`):**
   ```powershell
   az login
   az account show --query "{name:name, id:id, state:state}" -o table
   ```
3. **SSH key pair** at `%USERPROFILE%\.ssh\id_rsa` and `id_rsa.pub` (or generate via `ssh-keygen -t rsa -b 4096`).
4. **Verify Regional vCPU Quota in `eastasia`** (recommended before provisioning):
   ```powershell
   az vm list-usage --location eastasia --output table
   ```
   Confirm available quota of at least `6` for `Total Regional vCPUs`, `2` for `Standard DSv4 Family vCPUs`, and `4` for `Standard DDSv4 Family vCPUs`.

---

## 4. Path A: Automated End-to-End Execution (`run_azure.ps1`)

The fastest deterministic way to run the full lifecycle (`Provision -> Deploy -> Run -> Pull -> Cleanup`) is via [`experiments/k6/run_azure.ps1`](k6/run_azure.ps1) and [`experiments/k6/azure_runner.py`](k6/azure_runner.py).

From the `cara-zta/` directory:

```powershell
# Full automated run: provision VMs -> deploy -> E5_azure + E4a_azure -> pull CSVs & stats -> delete RG
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action All
```

Granular stage-by-stage execution (useful for inspection or resuming with `-Resume`):

```powershell
# 1. Create Resource Group, VNet, NSG, and 2 VMs (stores transient IPs in experiments/results/system_azure/azure_state.json)
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Provision

# 2. Cross-compile binaries, upload server/scripts, install k6 v2.0.0, and set up ephemeral intra-VNet SSH key
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Deploy

# 3. Execute benchmark suites (All | E5_azure | E4a_azure); supports -Resume after disconnects
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Run -Suite All
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Run -Suite E5_azure -Resume

# 4. Download environment JSON & CSV outputs to experiments/results/system_azure/ and run sysanalyze
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Pull

# 5. Delete Resource Group rg-cara-zta-exp
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Cleanup
```

> **Repository hygiene note:** `experiments/results/system_azure/azure_state.json` stores ephemeral public IPs during provisioning and is excluded via `.gitignore`.

---

## 5. Path B: Manual Step-by-Step Provisioning & Execution

To build and audit the entire testbed manually via Azure CLI without `run_azure.ps1` (for example, when changing region, SKU, or inspecting individual components), follow the 9 steps below.

### Step 1: Set Session Parameters & Operator Public IP

```powershell
$RG         = "rg-cara-zta-exp"
$LOC        = "eastasia"
$ZONE       = "1"
$USER       = "azureuser"
$SRV_SKU    = "Standard_D2s_v4"
$CLI_SKU    = "Standard_D4ds_v4"
$SSH_KEY    = "$env:USERPROFILE\.ssh\id_rsa"
$SSH_PUB    = "${SSH_KEY}.pub"
$MY_IP      = (Invoke-RestMethod -Uri "https://api.ipify.org" -TimeoutSec 5).Trim()
```

### Step 2: Create Resource Group, VNet, Subnet, and Locked-Down NSG

Block all inbound internet ports except **TCP 22 (SSH)** from your single `/32` public IP:

```powershell
az group create -n $RG -l $LOC

az network vnet create -g $RG -n "vnet-cara-zta" --location $LOC `
  --address-prefix "10.20.0.0/16" `
  --subnet-name "snet-exp" --subnet-prefix "10.20.1.0/24"

az network nsg create -g $RG -n "nsg-cara-zta" --location $LOC

az network nsg rule create -g $RG --nsg-name "nsg-cara-zta" -n "AllowSSHMyIP" `
  --priority 100 --direction Inbound --access Allow --protocol Tcp `
  --source-address-prefixes "${MY_IP}/32" --destination-port-ranges 22

az network vnet subnet update -g $RG --vnet-name "vnet-cara-zta" -n "snet-exp" `
  --network-security-group "nsg-cara-zta"
```

### Step 3: Provision Server VM & Client VM

Ensure both VMs are placed in `--zone 1` with `--accelerated-networking true`:

```powershell
$IMG = "Canonical:ubuntu-24_04-lts:server:latest"

# PDP Server VM (2 vCPU, ~8 GB RAM)
az vm create -g $RG -n "cara-pdp-srv" --location $LOC --zone $ZONE `
  --size $SRV_SKU --image $IMG --security-type Standard `
  --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
  --public-ip-sku Standard --accelerated-networking true `
  --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
  --admin-username $USER --ssh-key-values $SSH_PUB

# Load Generator Client VM (4 vCPU, ~16 GB RAM)
az vm create -g $RG -n "cara-k6-client" --location $LOC --zone $ZONE `
  --size $CLI_SKU --image $IMG --security-type Standard `
  --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
  --public-ip-sku Standard --accelerated-networking true `
  --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
  --admin-username $USER --ssh-key-values $SSH_PUB
```

Record the assigned public and private IPs:

```powershell
az vm list-ip-addresses -g $RG -o table
# Typical subnet 10.20.1.0/24 assignment: cara-pdp-srv = 10.20.1.4, cara-k6-client = 10.20.1.5
```

### Step 4: Cross-Compile Binaries & Upload Artifacts

From `cara-zta/`:

```powershell
New-Item -ItemType Directory -Force -Path ".\bin" | Out-Null

# Cross-compile Linux PDP binary
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -o .\bin\authorization-server-linux ./cmd/authorization-server
Remove-Item Env:GOOS, Env:GOARCH

# Build local statistical analyzer
go build -o .\bin\sysanalyze.exe ./cmd/sysanalyze

# Upload PDP binary to Server VM
scp -i $SSH_KEY .\bin\authorization-server-linux "${USER}@${SRV_PUB}:~/cara-pdp"
ssh -i $SSH_KEY "${USER}@${SRV_PUB}" "chmod +x ~/cara-pdp"

# Upload benchmark scripts to Client VM
ssh -i $SSH_KEY "${USER}@${CLI_PUB}" "mkdir -p ~/azure_bench/out"
scp -i $SSH_KEY .\experiments\k6\azure_runner.py "${USER}@${CLI_PUB}:~/azure_bench/azure_runner.py"
scp -i $SSH_KEY .\experiments\k6\load_test.js "${USER}@${CLI_PUB}:~/azure_bench/load_test.js"
```

### Step 5: Configure Client VM & Intra-VNet SSH Control Key

SSH into `cara-k6-client` (`ssh -i $SSH_KEY azureuser@<CLI_PUB>`) and run:

```bash
# 1. Normalize line endings (if uploaded from Windows)
sed -i 's/\r$//' ~/azure_bench/azure_runner.py ~/azure_bench/load_test.js
chmod +x ~/azure_bench/azure_runner.py

# 2. Install Grafana k6 v2.0.0 (linux/amd64)
curl -fsSL https://github.com/grafana/k6/releases/download/v2.0.0/k6-v2.0.0-linux-amd64.tar.gz -o /tmp/k6.tgz
tar -xzf /tmp/k6.tgz -C /tmp
sudo mv /tmp/k6-v2.0.0-linux-amd64/k6 /usr/local/bin/k6
sudo chmod +x /usr/local/bin/k6
rm -rf /tmp/k6.tgz /tmp/k6-v2.0.0-linux-amd64
k6 version

# 3. Generate ephemeral ed25519 key for client -> server intra-VNet control
ssh-keygen -t ed25519 -N "" -f ~/.ssh/exp_key
cat ~/.ssh/exp_key.pub
```

Copy the output of `cat ~/.ssh/exp_key.pub`, SSH into `cara-pdp-srv` (`ssh -i $SSH_KEY azureuser@<SRV_PUB>`), and authorize it:

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys
echo "<PASTE_SSH_ED25519_PUBKEY>" >> ~/.ssh/authorized_keys
```

Verify intra-VNet connectivity and idle ICMP RTT from **`cara-k6-client`**:

```bash
ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "lscpu | grep -E 'Model name|CPU\(s\)|NUMA|Architecture'; free -m"
ping -c 30 -i 0.05 10.20.1.4
```

### Step 6: Verify Linux Cgroup v2 Kernel Quotas on Server VM

Confirm unified `cgroup v2` enforcement (`cpu.max`, `memory.max`, `memory.swap.max`) through `systemd-run`:

```bash
sudo systemd-run --unit=cara-verify-cg --collect \
  -p CPUAccounting=yes -p MemoryAccounting=yes \
  -p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 \
  /bin/sh -c 'sleep 10' >/dev/null 2>&1

cg=$(systemctl show cara-verify-cg.service -p ControlGroup --value)
cat /sys/fs/cgroup${cg}/cpu.max         # Expected: 200000 100000
cat /sys/fs/cgroup${cg}/memory.max      # Expected: 536870912
cat /sys/fs/cgroup${cg}/memory.swap.max # Expected: 0
sudo systemctl stop cara-verify-cg.service || true
```

### Step 7: Execute Benchmarks

#### Option 7A: Full Preregistered Suites via `azure_runner.py` (on `cara-k6-client`)

Run under `nohup` so execution survives local SSH disconnects:

```bash
nohup python3 -u ~/azure_bench/azure_runner.py \
  --suite All \
  --srv-priv-ip 10.20.1.4 \
  --srv-user azureuser \
  --key ~/.ssh/exp_key \
  --load-js ~/azure_bench/load_test.js \
  --out-dir ~/azure_bench/out \
  --base-port 18300 \
  --e5-reps 10 \
  --e4a-reps 10 \
  --region eastasia \
  --server-sku Standard_D2s_v4 \
  --client-sku Standard_D4ds_v4 \
  > ~/azure_bench/run.log 2>&1 < /dev/null &

# Monitor progress:
tail -f ~/azure_bench/run.log
```

- Pass `--suite E5_azure` (`100` runs: `1,000–6,500 RPS`, `G5` `250v/500c`, `3s` warm-up + `8s` measurement) or `--suite E4a_azure` (`30` runs: `300 RPS`, `MODE=revoke`, `G4` `100v/250c`, `2s` warm-up + `8s` measurement).
- Pass `--resume` to resume an interrupted run without re-executing completed `(stage, rep)` pairs.

#### Option 7B: Single Ad-Hoc Manual Run (Without Python Runner)

1. **On `cara-pdp-srv`**, launch an isolated PDP instance inside `systemd-run`:
   ```bash
   sudo systemd-run --unit=cara-manual --collect \
     -p CPUAccounting=yes -p MemoryAccounting=yes \
     -p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 \
     /home/azureuser/cara-pdp -addr 0.0.0.0:18300 -engine P1_cara -fallback 0.5 -extra-vars 250 -extra-cons 500
   CG=$(systemctl show cara-manual.service -p ControlGroup --value)
   ```
2. **On `cara-k6-client`**, raise the file-descriptor limit, warm up (`3s`), snapshot pre-state, run the `8s` measurement window, and snapshot post-state:
   ```bash
   ulimit -n 65536

   # 1. Warm-up (3s)
   k6 run -e BASE_URL=http://10.20.1.4:18300 -e TARGET_RPS=6500 -e DURATION=3s \
     -e PRE_VUS=512 -e MAX_VUS=2048 -e EVENT_PROB=0.5 ~/azure_bench/load_test.js

   # 2. Pre-measurement snapshot (/metrics + kernel cpu.stat)
   sleep 0.25
   curl -s http://10.20.1.4:18300/metrics > /tmp/pre_metrics.json
   ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "cat /sys/fs/cgroup${CG}/cpu.stat" > /tmp/pre_cpu.stat

   # 3. Measurement window (8s)
   k6 run --summary-export /tmp/k6_out.json \
     --summary-trend-stats "avg,min,med,max,p(90),p(95),p(99)" \
     -e BASE_URL=http://10.20.1.4:18300 -e TARGET_RPS=6500 -e DURATION=8s \
     -e PRE_VUS=512 -e MAX_VUS=2048 -e EVENT_PROB=0.5 ~/azure_bench/load_test.js

   # 4. Post-measurement snapshot (/metrics + kernel cpu.stat + memory.peak)
   curl -s http://10.20.1.4:18300/metrics > /tmp/post_metrics.json
   ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "cat /sys/fs/cgroup${CG}/cpu.stat && echo PEAK=\$(cat /sys/fs/cgroup${CG}/memory.peak)" > /tmp/post_cg.txt
   ```
   For the `E4a` revocation mode (`300 RPS`, `G4`), launch the server with `-extra-vars 100 -extra-cons 250` and set `k6` flags to `-e MODE=revoke -e TARGET_RPS=300 -e PRE_VUS=64 -e MAX_VUS=256`.
3. **On `cara-pdp-srv`**, stop and reset the transient systemd unit:
   ```bash
   sudo systemctl stop cara-manual.service
   sudo systemctl reset-failed cara-manual.service || true
   ```

### Step 8: Retrieve Artifacts & Run Paired Statistical Analysis (`sysanalyze`)

From `cara-zta/` on the local workstation:

```powershell
$OUT = ".\experiments\results\system_azure"
New-Item -ItemType Directory -Force -Path $OUT | Out-Null

scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/environment_azure.json" "$OUT\environment_azure.json"
scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/e5_azure_stress_g5.csv" "$OUT\e5_azure_stress_g5.csv"
scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/e4a_azure_revoke.csv" "$OUT\e4a_azure_revoke.csv"

# Paired statistical reports (exact Wilcoxon, 95% bootstrap CI, Hedges' g_z)
.\bin\sysanalyze.exe -in "$OUT\e5_azure_stress_g5.csv" -out "$OUT\e5_azure_stats.md" -group "stage" `
  -title "E5_azure: Multi-VM Azure Cloud Cgroup v2 Stress Sweep (CPUQuota=200%, MemoryMax=512M, n=10)"

.\bin\sysanalyze.exe -in "$OUT\e4a_azure_revoke.csv" -out "$OUT\e4a_azure_stats.md" -group "stage" `
  -title "E4a_azure: Cross-VM Azure Privileged HTTP Revocation (G4, 300 RPS, n=10)"

.\bin\sysanalyze.exe -in "$OUT\e4a_azure_revoke.csv" -out "$OUT\e4a_azure_stats_vs_b1.md" -group "stage" `
  -base "B1_per10s" -comp "P1_cara" -title "E4a_azure: P1_cara vs B1_per10s Cross-VM Revocation (n=10)"

# (Optional) Regenerate all 8 publication figures from repository root
python ..\cara-zta\experiments\scripts\generate_figures.py
```

### Step 9: Mandatory Cleanup & Zero-Leak Billing Verification

Delete the entire Resource Group immediately after downloading results:

```powershell
az group delete -n rg-cara-zta-exp --yes
```

Verify zero orphaned cloud resources remain:

```powershell
az group exists -n rg-cara-zta-exp     # Must return: false
az vm list -o table                    # Must be empty
az disk list -o table                  # Confirm no orphaned 30 GB OS disks
az network public-ip list -o table     # Confirm no orphaned Public IPs
az group list -o table                 # Only default system RGs (e.g., NetworkWatcherRG)
```

---

## 6. Troubleshooting & Measurement Notes

1. **`QuotaExceeded` / unavailable x64 SKUs in certain regions:**
   Quota-constrained subscriptions (such as Microsoft Azure for Students) cap regional allocation at `6 vCPU` and per-family allocation at `4 vCPU`. Always run `az vm list-usage -l eastasia -o table` first and pair two distinct VM families (`Standard_D2s_v4` + `Standard_D4ds_v4`).
2. **Python / `k6` CRLF (`\r` / `^M`) syntax issues after `scp` from Windows:**
   Run `sed -i 's/\r$//'` on `azure_runner.py` and `load_test.js` on the Linux client VM before execution.
3. **`socket: too many open files` at `5,000–6,500 RPS` (`2,048` VUs):**
   Ensure `LimitNOFILE=65536` is active on the server `systemd-run` unit and `ulimit -n 65536` (`RLIMIT_NOFILE=65536`) is set on the client VM.
4. **Kernel `Cgroup CPU` reading slightly above `16.0 s` (`16.138 s` on `B3_full S5_6500`):**
   Expected behavior. `azure_runner.py` brackets `cpu.stat usage_usec` from right before `subprocess.run(k6)` until right after `GET /metrics` and SSH teardown (wall-clock span ~8.2–8.5 s, slightly exceeding the 8.0 s `k6` arrival window), plus initial CFS quota burst headroom (`200 ms` per `100 ms`). Kernel `cpu.stat usage_usec` is the authoritative Linux CPU metric because Go's internal `/cpu/classes/total:cpu-seconds` counter also includes idle P / GC scavenger time.
5. **Interpreting `T_revoke p95` for `B1_per10s` in `E4a_azure`:**
   Because `B1_per10s` records `0` blocks (`2,401` leaked requests, `100%` leakage) during the 8 s window, its raw CSV `revoke_rt_p95_ms` (~0.489 ms) measures leaked `200 OK` HTTP round-trips rather than actual revocation and is reported as `N/A*` in the study.
