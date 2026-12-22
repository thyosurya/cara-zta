# Panduan Lengkap Testbed Multi-VM Cloud Azure (`CARA-ZTA`)

Dokumen ini menjelaskan arsitektur, spesifikasi teknis, jalur eksekusi otomatis (`run_azure.ps1`), serta prosedur **pembangunan dan eksekusi testbed secara manual langkah demi langkah** di Microsoft Azure untuk eksperimen **`E5_azure`** dan **`E4a_azure`** (`PREREGISTRATION_azure.md`).

Panduan ini disusun agar seluruh infrastruktur dapat dibangun ulang dari nol secara manual kapan saja, lalu dibongkar bersih tanpa menyisakan resource berbayar.

---

## 1. Arsitektur Topologi & Alasan Desain

Tujuan testbed Azure ini adalah mengisolasi pembangkit beban (`k6`) dan server *Policy Decision Point* (`cara-pdp`) pada **dua VM fisik terpisah** di dalam satu *Availability Zone* dan *Virtual Network* privat guna menghilangkan kontensi CPU fisik, bus memori, *socket accept backlog*, serta *virtual loopback* lokal.

```text
+-----------------------------------------------------------------------+
|  Azure Resource Group: rg-cara-zta-exp (Region: eastasia, Zone: 1)    |
|  VNet: vnet-cara-zta (10.20.0.0/16) | Subnet: snet-exp (10.20.1.0/24) |
|  NSG : nsg-cara-zta (Inbound TCP 22 hanya dari <MY_PUBLIC_IP>/32)     |
|                                                                       |
|   +-------------------------------+    HTTP VNet (10.20.1.4:18300+)   |
|   | VM Klien: cara-k6-client      | =================================>+
|   | SKU : Standard_D4ds_v4        |                                   |
|   | vCPU: 4 (NUMA0 0-3), 15983 MB |    SSH ControlMaster (exp_key)    |
|   | IP  : 10.20.1.5               | --------------------------------->+
|   | App : k6 v2.0.0 (linux/amd64) |                                   |
|   +-------------------------------+                                   |
|                                     +-------------------------------+ |
|                                     | VM Server: cara-pdp-srv       | |
|                                     | SKU : Standard_D2s_v4         | |
|                                     | vCPU: 2 (NUMA0 0,1), 7932 MB  | |
|                                     | IP  : 10.20.1.4               | |
|                                     | Scope: systemd cgroup v2      | |
|                                     |  CPUQuota=200%, MemMax=512M   | |
|                                     |  MemorySwapMax=0, NOFILE=64k  | |
|                                     +-------------------------------+ |
+-----------------------------------------------------------------------+
```

### Pertimbangan Kuota & Pemilihan Region/SKU (`Azure for Students`)
1. Langganan `Azure for Students` membatasi kuota regional maksimal **6 vCPU per region** dan **4 vCPU per keluarga VM** (serta membatasi deployment ke sejumlah region; region `indonesiacentral` tercatat memiliki `0` SKU x64 seri D/E/F yang memenuhi kuota).
2. Kombinasi **`Standard_D2s_v4` (`2 vCPU`, keluarga `standardDSv4Family`)** dan **`Standard_D4ds_v4` (`4 vCPU`, keluarga `standardDDSv4Family`)** tepat memanfaatkan pagu `2 + 4 = 6 vCPU` di **`eastasia` Zone `1`** tanpa melampaui batas keluarga `4 vCPU`.
3. Klien berukuran `2x` vCPU server (`4 vCPU` vs `2 vCPU`) agar pembangkit beban `k6` hingga `2.048` VUs / `6.500 RPS` tidak mengalami saturasi sebelum PDP server.
4. Kedua VM mengaktifkan **`--accelerated-networking true`** (SR-IOV) dalam satu *Availability Zone* (`zone 1`). Uji ping 30-paket VNet mencatat `0%` packet loss dengan RTT `min/avg/max/mdev = 0,929 / 1,101 / 1,317 / 0,113 ms`.

---

## 2. Spesifikasi Teknis Lengkap Node & Lingkungan Uji

| Komponen | Server VM (`cara-pdp-srv`) | Klien VM (`cara-k6-client`) | Workstation Lokal (Kontrol) |
| :--- | :--- | :--- | :--- |
| **Platform / SKU** | Azure `Standard_D2s_v4` | Azure `Standard_D4ds_v4` | Host Windows (`go` cross-build + `az`) |
| **Region & Zone** | `eastasia`, Zone `1` | `eastasia`, Zone `1` | Lokal |
| **Prosesor & Arsitektur** | `Intel(R) Xeon(R) Platinum 8272CL CPU @ 2.60GHz` (`x86_64`) | `Intel(R) Xeon(R) Platinum 8272CL CPU @ 2.60GHz` (`x86_64`) | `i7-13700HX` (`amd64`) |
| **vCPU / Memori OS** | `2 vCPU` (NUMA node0: `0,1`), `7.932 MB` RAM | `4 vCPU` (NUMA node0: `0-3`), `15.983 MB` RAM | `16` cores / `24` logical, `15,7 GB` RAM |
| **Image & Kernel** | `Canonical:ubuntu-24_04-lts:server:latest`, Kernel `7.0.0-1020-azure` (`#21~24.04.2-Ubuntu SMP PREEMPT`) | `Canonical:ubuntu-24_04-lts:server:latest`, Kernel `7.0.0-1020-azure` (`#21~24.04.2-Ubuntu SMP PREEMPT`) | Windows 11 + Go `1.25.3` |
| **Disk OS** | `30 GB` `StandardSSD_LRS` | `30 GB` `StandardSSD_LRS` | Lokal SSD |
| **Jaringan Privat** | `10.20.1.4` (`snet-exp`, *Accelerated Networking*) | `10.20.1.5` (`snet-exp`, *Accelerated Networking*) | Akses SSH saja (`/32` IP peneliti) |
| **Isolasi / Runtime** | `sudo systemd-run`: `CPUQuota=200%`, `MemoryMax=512M`, `MemorySwapMax=0`, `LimitNOFILE=65536` | `k6 v2.0.0` (`linux/amd64`), `RLIMIT_NOFILE=65536`, `python3` (`azure_runner.py`) | `az` CLI, `ssh.exe`, `scp.exe` |

---

## 3. Prasyarat di Workstation Lokal

Pastikan prasyarat berikut tersedia sebelum memulai:
1. **Go toolchain (`go 1.25+`)** untuk *cross-compile* biner server Linux (`GOOS=linux GOARCH=amd64`) dan mengompilasi `cmd/sysanalyze`.
2. **Azure CLI (`az`)** yang sudah terautentikasi:
   ```powershell
   az login
   az account show --query "{name:name, id:id, state:state}" -o table
   ```
3. **Kunci SSH RSA/Ed25519** di `%USERPROFILE%\.ssh\id_rsa` dan `id_rsa.pub` (atau buat dengan `ssh-keygen -t rsa -b 4096`).
4. **Cek Kuota Region `eastasia`** (opsional tetapi sangat disarankan sebelum provisioning):
   ```powershell
   az vm list-usage --location eastasia --output table
   ```
   Pastikan `Total Regional vCPUs`, `Standard DSv4 Family vCPUs`, dan `Standard DDSv4 Family vCPUs` memiliki sisa kuota minimal `6`, `2`, dan `4`.

---

## 4. Jalur A: Eksekusi Otomatis (`run_azure.ps1`)

Cara tercepat untuk menjalankan seluruh siklus (`Provision -> Deploy -> Run -> Pull -> Cleanup`) secara deterministik ada di [`experiments/k6/run_azure.ps1`](k6/run_azure.ps1) dan [`experiments/k6/azure_runner.py`](k6/azure_runner.py).

Dari direktori `cara-zta/`:

```powershell
# Menjalankan penuh: buat VM -> deploy -> E5_azure + E4a_azure -> tarik CSV & analisis -> hapus RG otomatis
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action All
```

Mode granular per tahap (berguna bila ingin inspeksi antar-tahap atau melanjutkan `--resume`):

```powershell
# 1. Buat Resource Group, VNet, NSG, dan 2 VM (menyimpan IP/state di experiments/results/system_azure/azure_state.json)
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Provision

# 2. Cross-compile binary Linux & Windows, unggah binary/skrip, pasang k6 v2.0.0, dan siapkan kunci SSH intra-VNet
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Deploy

# 3. Jalankan suite (All | E5_azure | E4a_azure), mendukung -Resume bila SSH terputus
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Run -Suite All
# Contoh resume suite E5 saja:
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Run -Suite E5_azure -Resume

# 4. Tarik JSON/CSV hasil ke experiments/results/system_azure/ dan jalankan sysanalyze
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Pull

# 5. Hapus Resource Group rg-cara-zta-exp
powershell -ExecutionPolicy Bypass -File .\experiments\k6\run_azure.ps1 -Action Cleanup
```

> **Catatan keamanan repositori:** Berkas `experiments/results/system_azure/azure_state.json` berisi IP publik sementara hasil provisioning dan sudah dimasukkan ke `.gitignore` agar tidak ikut ter-commit.

---

## 5. Jalur B: Panduan Pembangunan & Eksekusi Manual Langkah demi Langkah

Jika suatu saat ingin membangun testbed **secara manual** lewat terminal/Azure CLI tanpa memakai `run_azure.ps1` (misalnya saat migrasi region, ganti SKU, atau audit komponen satu per satu), ikuti 9 langkah berikut.

### Langkah 1: Tentukan Parameter & Kunci Publik IP Peneliti

Di PowerShell (atau bash), siapkan variabel sesi:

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

### Langkah 2: Buat Resource Group, VNet, Subnet, dan NSG Ketat

Semua port ditutup dari internet kecuali **TCP 22 (SSH)** khusus dari IP publik Anda:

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

### Langkah 3: Provisioning VM Server & VM Klien

Pastikan kedua VM berada di `--zone 1` dan memakai `--accelerated-networking true`:

```powershell
$IMG = "Canonical:ubuntu-24_04-lts:server:latest"

# VM Server PDP (2 vCPU, ~8 GB RAM)
az vm create -g $RG -n "cara-pdp-srv" --location $LOC --zone $ZONE `
  --size $SRV_SKU --image $IMG --security-type Standard `
  --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
  --public-ip-sku Standard --accelerated-networking true `
  --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
  --admin-username $USER --ssh-key-values $SSH_PUB

# VM Klien Generator Beban (4 vCPU, ~16 GB RAM)
az vm create -g $RG -n "cara-k6-client" --location $LOC --zone $ZONE `
  --size $CLI_SKU --image $IMG --security-type Standard `
  --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
  --public-ip-sku Standard --accelerated-networking true `
  --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
  --admin-username $USER --ssh-key-values $SSH_PUB
```

Catat alamat IP publik & privat masing-masing VM:

```powershell
az vm list-ip-addresses -g $RG -o table
# Umumnya di subnet 10.20.1.0/24: cara-pdp-srv = 10.20.1.4, cara-k6-client = 10.20.1.5
```

Misalkan hasil IP adalah:
- `SRV_PUB` & `SRV_PRIV` (contoh: `10.20.1.4`)
- `CLI_PUB` & `CLI_PRIV` (contoh: `10.20.1.5`)

### Langkah 4: Kompilasi Silang Biner & Unggah Artefak

Dari direktori `cara-zta/`:

```powershell
New-Item -ItemType Directory -Force -Path ".\bin" | Out-Null

# Compile biner server Linux
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -o .\bin\authorization-server-linux ./cmd/authorization-server
Remove-Item Env:GOOS, Env:GOARCH

# Compile tool analisis lokal Windows
go build -o .\bin\sysanalyze.exe ./cmd/sysanalyze

# Upload biner ke VM Server
scp -i $SSH_KEY .\bin\authorization-server-linux "${USER}@${SRV_PUB}:~/cara-pdp"
ssh -i $SSH_KEY "${USER}@${SRV_PUB}" "chmod +x ~/cara-pdp"

# Upload skrip benchmark ke VM Klien
ssh -i $SSH_KEY "${USER}@${CLI_PUB}" "mkdir -p ~/azure_bench/out"
scp -i $SSH_KEY .\experiments\k6\azure_runner.py "${USER}@${CLI_PUB}:~/azure_bench/azure_runner.py"
scp -i $SSH_KEY .\experiments\k6\load_test.js "${USER}@${CLI_PUB}:~/azure_bench/load_test.js"
```

### Langkah 5: Konfigurasi Lingkungan VM Klien & Akses SSH Intra-VNet

Masuk ke VM klien (`ssh -i $SSH_KEY azureuser@<CLI_PUB>`), lalu jalankan:

```bash
# 1. Konversi CRLF (jika diupload dari Windows) ke LF UNIX
sed -i 's/\r$//' ~/azure_bench/azure_runner.py ~/azure_bench/load_test.js
chmod +x ~/azure_bench/azure_runner.py

# 2. Pasang Grafana k6 v2.0.0 (linux/amd64)
curl -fsSL https://github.com/grafana/k6/releases/download/v2.0.0/k6-v2.0.0-linux-amd64.tar.gz -o /tmp/k6.tgz
tar -xzf /tmp/k6.tgz -C /tmp
sudo mv /tmp/k6-v2.0.0-linux-amd64/k6 /usr/local/bin/k6
sudo chmod +x /usr/local/bin/k6
rm -rf /tmp/k6.tgz /tmp/k6-v2.0.0-linux-amd64
k6 version

# 3. Buat kunci SSH khusus komunikasi internal klien -> server (ed25519 tanpa passphrase)
ssh-keygen -t ed25519 -N "" -f ~/.ssh/exp_key
cat ~/.ssh/exp_key.pub
```

Salin output `cat ~/.ssh/exp_key.pub`, lalu masuk ke VM server (`ssh -i $SSH_KEY azureuser@<SRV_PUB>`) dan daftarkan kunci tersebut agar klien dapat mengendalikan unit `systemd-run` server melalui IP privat (`10.20.1.4`):

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys
echo "<PASTE_SSH_ED25519_PUBKEY>" >> ~/.ssh/authorized_keys
```

Uji koneksi intra-VNet dari **VM Klien** (`cara-k6-client`):

```bash
ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "lscpu | grep -E 'Model name|CPU\(s\)|NUMA|Architecture'; free -m"
ping -c 30 -i 0.05 10.20.1.4
```

### Langkah 6: Verifikasi Kuota Kernel Linux Cgroup v2 di VM Server

Pastikan VM server benar-benar menerapkan *cgroup v2 unified hierarchy* (`cpu.max`, `memory.max`, `memory.swap.max`) melalui `systemd-run`:

```bash
# Jalankan di cara-k6-client (lewat SSH) atau langsung di cara-pdp-srv:
sudo systemd-run --unit=cara-verify-cg --collect \
  -p CPUAccounting=yes -p MemoryAccounting=yes \
  -p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 \
  /bin/sh -c 'sleep 10' >/dev/null 2>&1

cg=$(systemctl show cara-verify-cg.service -p ControlGroup --value)
cat /sys/fs/cgroup${cg}/cpu.max         # Wajib: 200000 100000
cat /sys/fs/cgroup${cg}/memory.max      # Wajib: 536870912
cat /sys/fs/cgroup${cg}/memory.swap.max # Wajib: 0
sudo systemctl stop cara-verify-cg.service || true
```

### Langkah 7: Eksekusi Eksperimen

Anda dapat menjalankan penuh lewat `azure_runner.py` (Cara 7A, sesuai protokol preregistrasi `n = 10`) atau menguji satu run secara terisolasi manual (Cara 7B).

#### Cara 7A: Menjalankan Suite Lengkap via `azure_runner.py` di `cara-k6-client`

Jalankan di dalam `cara-k6-client` memakai `nohup` agar aman jika SSH laptop terputus:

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

# Pantau kemajuan eksekusi:
tail -f ~/azure_bench/run.log
```

- Gunakan `--suite E5_azure` (`100` runs: `1.000–6.500 RPS`, `G5` `250v/500c`, `3s` warm-up + `8s` ukur) atau `--suite E4a_azure` (`30` runs: `300 RPS`, `MODE=revoke`, `G4` `100v/250c`, `2s` warm-up + `8s` ukur).
- Tambahkan `--resume` bila eksekusi terhenti di tengah jalan agar pasangan `(stage, rep)` yang belum lengkap otomatis diulang dan pasangan selesai dilewati.

#### Cara 7B: Uji Manual Satu Kali (*Single Ad-Hoc Run*) Tanpa Runner Python

Jika ingin men-debug atau mengecek perilaku tunggal PDP vs `k6`:

1. **Di `cara-pdp-srv`**, jalankan PDP terisolasi di dalam `systemd-run`:
   ```bash
   sudo systemd-run --unit=cara-manual --collect \
     -p CPUAccounting=yes -p MemoryAccounting=yes \
     -p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 \
     /home/azureuser/cara-pdp -addr 0.0.0.0:18300 -engine P1_cara -fallback 0.5 -extra-vars 250 -extra-cons 500
   ```
   Ambil direktori cgroup-nya:
   ```bash
   CG=$(systemctl show cara-manual.service -p ControlGroup --value)
   ```
2. **Di `cara-k6-client`**, naikkan limit *file descriptor*, lakukan pemanasan (`3s`), catat kondisi awal, jalankan pengukuran (`8s`), lalu catat kondisi akhir:
   ```bash
   ulimit -n 65536

   # 1. Warm-up (3s)
   k6 run -e BASE_URL=http://10.20.1.4:18300 -e TARGET_RPS=6500 -e DURATION=3s \
     -e PRE_VUS=512 -e MAX_VUS=2048 -e EVENT_PROB=0.5 ~/azure_bench/load_test.js

   # 2. Catat baseline pre (/metrics di VM klien + cpu.stat di VM server via SSH)
   sleep 0.25
   curl -s http://10.20.1.4:18300/metrics > /tmp/pre_metrics.json
   ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "cat /sys/fs/cgroup${CG}/cpu.stat" > /tmp/pre_cpu.stat

   # 3. Pengukuran (8s)
   k6 run --summary-export /tmp/k6_out.json \
     --summary-trend-stats "avg,min,med,max,p(90),p(95),p(99)" \
     -e BASE_URL=http://10.20.1.4:18300 -e TARGET_RPS=6500 -e DURATION=8s \
     -e PRE_VUS=512 -e MAX_VUS=2048 -e EVENT_PROB=0.5 ~/azure_bench/load_test.js

   # 4. Catat post (/metrics + cpu.stat + memory.peak)
   curl -s http://10.20.1.4:18300/metrics > /tmp/post_metrics.json
   ssh -i ~/.ssh/exp_key azureuser@10.20.1.4 "cat /sys/fs/cgroup${CG}/cpu.stat && echo PEAK=\$(cat /sys/fs/cgroup${CG}/memory.peak)" > /tmp/post_cg.txt
   ```
   Untuk menguji mode revokasi `E4a` (`300 RPS`, `G4`), jalankan server dengan `-extra-vars 100 -extra-cons 250` dan ganti parameter `k6` ke:
   `-e MODE=revoke -e TARGET_RPS=300 -e PRE_VUS=64 -e MAX_VUS=256`.
3. **Di `cara-pdp-srv`**, hentikan unit agar bersih untuk run berikutnya:
   ```bash
   sudo systemctl stop cara-manual.service
   sudo systemctl reset-failed cara-manual.service || true
   ```

### Langkah 8: Unduh Hasil & Jalankan Analisis Statistik (`sysanalyze`)

Dari direktori `cara-zta/` di mesin lokal:

```powershell
$OUT = ".\experiments\results\system_azure"
New-Item -ItemType Directory -Force -Path $OUT | Out-Null

scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/environment_azure.json" "$OUT\environment_azure.json"
scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/e5_azure_stress_g5.csv" "$OUT\e5_azure_stress_g5.csv"
scp -i $SSH_KEY "${USER}@${CLI_PUB}:~/azure_bench/out/e4a_azure_revoke.csv" "$OUT\e4a_azure_revoke.csv"

# Analisis statistik berpasangan (Wilcoxon eksak, bootstrap 95% CI, Hedges' g_z)
.\bin\sysanalyze.exe -in "$OUT\e5_azure_stress_g5.csv" -out "$OUT\e5_azure_stats.md" -group "stage" `
  -title "E5_azure: Multi-VM Azure Cloud Cgroup v2 Stress Sweep (CPUQuota=200%, MemoryMax=512M, n=10)"

.\bin\sysanalyze.exe -in "$OUT\e4a_azure_revoke.csv" -out "$OUT\e4a_azure_stats.md" -group "stage" `
  -title "E4a_azure: Cross-VM Azure Privileged HTTP Revocation (G4, 300 RPS, n=10)"

.\bin\sysanalyze.exe -in "$OUT\e4a_azure_revoke.csv" -out "$OUT\e4a_azure_stats_vs_b1.md" -group "stage" `
  -base "B1_per10s" -comp "P1_cara" -title "E4a_azure: P1_cara vs B1_per10s Cross-VM Revocation (n=10)"

# (Opsional) Regenerasi seluruh 8 grafik publikasi termasuk figures/fig8_e5_azure.png
python .\experiments\scripts\generate_figures.py
```

### Langkah 9: Pembongkaran Wajib & Verifikasi Anti-Bocoran Biaya

Segera hapus *Resource Group* agar kredit Azure tidak terpakai saat VM idle:

```powershell
az group delete -n rg-cara-zta-exp --yes
```

**Checklist verifikasi wajib** hingga seluruh resource terkonfirmasi hilang:

```powershell
az group exists -n rg-cara-zta-exp     # Harus bernilai: false
az vm list -o table                    # Harus kosong
az disk list -o table                  # Pastikan tidak ada OS disk yatim (30 GB)
az network public-ip list -o table     # Pastikan tidak ada Public IP yatim
az group list -o table                 # Hanya boleh tersisa RG bawaan (mis. NetworkWatcherRG)
```

---

## 6. Pemecahan Masalah & Catatan Metodologi Pengukuran

1. **Error `QuotaExceeded` / SKU tidak tersedia di region Indonesia:**
   `Azure for Students` tidak membuka kuota x64 D/E/F di `indonesiacentral` serta membatasi `6 vCPU` per region / `4 vCPU` per famili. Selalu cek `az vm list-usage -l eastasia -o table` dan pastikan server (`Standard_D2s_v4`) serta klien (`Standard_D4ds_v4`) memakai dua famili berbeda sehingga masing-masing $\le 4\text{ vCPU}$ dan total $\le 6\text{ vCPU}$.
2. **Error Python / `k6` gagal membaca baris atau `\r` (`^M`):**
   Unggahan dari Windows melalui `scp` membawa *CRLF*. Jalankan `sed -i 's/\r$//'` di VM klien sebelum mengeksekusi `azure_runner.py` atau `load_test.js`.
3. **Kegagalan `socket: too many open files` di beban `5.000–6.500 RPS` (`2.048` VUs):**
   Pastikan `LimitNOFILE=65536` aktif di unit `systemd-run` VM server dan `RLIMIT_NOFILE=65536` (`ulimit -n 65536`) diterapkan di proses VM klien.
4. **Pembacaan `Cgroup CPU` sedikit di atas `16,0 s` (`16,138 s` pada `B3_full S5_6500`):**
   Hal ini normal. `azure_runner.py` membaca `cpu.stat usage_usec` dari *sebelum* `subprocess.run(k6)` hingga *setelah* `GET /metrics` dan panggilan SSH selesai (waktu dinding $\approx 8{,}2\text{--}8{,}5\text{ s}$ sedikit di atas durasi jendela `8,0 s` `k6`), ditambah kelonggaran *burst* awal periode CFS (`200 ms` per `100 ms`). Gunakan metrik kernel `cpu.stat usage_usec` sebagai pengukuran CPU Linux utama (karena pencacah internal `/cpu/classes/total:cpu-seconds` runtime Go turut menghitung waktu *idle P* / *scavenger*).
5. **Interpretasi `T_revoke p95` untuk `B1_per10s` pada `E4a_azure`:**
   Bila `B1_per10s` mencatat `0` blokir (`2.401` kebocoran / `100%`), angka `revoke_rt_p95_ms` mentah di CSV (`~0,489 ms`) semata-mata adalah waktu bolak-balik HTTP atas respons `200 OK` yang bocor sehingga wajib dilaporkan sebagai `N/A*` di manuskrip.
