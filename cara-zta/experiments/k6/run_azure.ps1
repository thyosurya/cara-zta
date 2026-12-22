param(
    [ValidateSet("All", "Provision", "Deploy", "Run", "Pull", "Cleanup")]
    [string]$Action = "All",
    [ValidateSet("All", "E5_azure", "E4a_azure")]
    [string]$Suite = "All",
    [string]$ResourceGroup = "rg-cara-zta-exp",
    [string]$Location = "eastasia",
    [string]$Zone = "1",
    [string]$ServerSku = "Standard_D2s_v4",
    [string]$ClientSku = "Standard_D4ds_v4",
    [string]$AdminUser = "azureuser",
    [string]$SshKeyPath = "$env:USERPROFILE\.ssh\id_rsa",
    [int]$E5Reps = 10,
    [int]$E4aReps = 10,
    [switch]$Resume
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..\..")
Set-Location $RepoRoot

$Az = "C:\Program Files\Microsoft SDKs\Azure\CLI2\wbin\az.cmd"
if (-not (Test-Path $Az)) { $Az = "az" }

$PubKeyPath = "${SshKeyPath}.pub"
if (-not (Test-Path $SshKeyPath) -or -not (Test-Path $PubKeyPath)) {
    throw "SSH keypair not found at $SshKeyPath / $PubKeyPath"
}

$OutDir = Join-Path $RepoRoot "experiments\results\system_azure"
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$StateFile = Join-Path $OutDir "azure_state.json"

$SshOpts = @(
    "-o", "BatchMode=yes",
    "-o", "StrictHostKeyChecking=no",
    "-o", "UserKnownHostsFile=/dev/null",
    "-o", "ConnectTimeout=15",
    "-o", "LogLevel=ERROR",
    "-i", $SshKeyPath
)

function Invoke-Ssh([string]$HostIp, [string]$RemoteCmd) {
    $lfCmd = ($RemoteCmd -replace "`r`n", "`n")
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($lfCmd))
    $args = $SshOpts + @("${AdminUser}@${HostIp}", "echo $b64 | base64 -d | bash -e")
    & ssh.exe @args
    if ($LASTEXITCODE -ne 0) {
        throw "SSH failed ($LASTEXITCODE) on ${HostIp}: $RemoteCmd"
    }
}

function Invoke-ScpTo([string]$LocalPath, [string]$HostIp, [string]$RemotePath) {
    $args = $SshOpts + @($LocalPath, "${AdminUser}@${HostIp}:${RemotePath}")
    & scp.exe @args
    if ($LASTEXITCODE -ne 0) {
        throw "SCP upload failed ($LASTEXITCODE) to ${HostIp}:${RemotePath}"
    }
}

function Invoke-ScpFrom([string]$HostIp, [string]$RemotePath, [string]$LocalPath) {
    $args = $SshOpts + @("${AdminUser}@${HostIp}:${RemotePath}", $LocalPath)
    & scp.exe @args
    if ($LASTEXITCODE -ne 0) {
        throw "SCP download failed ($LASTEXITCODE) from ${HostIp}:${RemotePath}"
    }
}

function Get-AzureEndpoints {
    if (-not (Test-Path $StateFile)) {
        throw "Missing $StateFile; run -Action Provision first."
    }
    return (Get-Content -Path $StateFile -Raw | ConvertFrom-Json)
}

function Step-Provision {
    Write-Host ">>> Checking Azure CLI authentication <<<"
    & $Az account show -o none
    if ($LASTEXITCODE -ne 0) {
        throw "Azure CLI not logged in. Run 'az login' first, then re-run run_azure.ps1."
    }
    Write-Host ">>> Provisioning Azure RG=$ResourceGroup Location=$Location Zone=$Zone ($ServerSku + $ClientSku) <<<"
    $myIp = (Invoke-RestMethod -Uri "https://api.ipify.org" -TimeoutSec 5).Trim()
    Write-Host "  Restricting SSH NSG to caller IP: $myIp/32"

    & $Az group create -n $ResourceGroup -l $Location -o none
    if ($LASTEXITCODE -ne 0) { throw "az group create failed" }

    & $Az network vnet create -g $ResourceGroup -n "vnet-cara-zta" --location $Location `
        --address-prefix "10.20.0.0/16" --subnet-name "snet-exp" --subnet-prefix "10.20.1.0/24" -o none
    if ($LASTEXITCODE -ne 0) { throw "az network vnet create failed" }

    & $Az network nsg create -g $ResourceGroup -n "nsg-cara-zta" --location $Location -o none
    if ($LASTEXITCODE -ne 0) { throw "az network nsg create failed" }

    & $Az network nsg rule create -g $ResourceGroup --nsg-name "nsg-cara-zta" -n "AllowSSHMyIP" `
        --priority 100 --direction Inbound --access Allow --protocol Tcp `
        --source-address-prefixes "${myIp}/32" --destination-port-ranges 22 -o none
    if ($LASTEXITCODE -ne 0) { throw "az network nsg rule create failed" }

    & $Az network vnet subnet update -g $ResourceGroup --vnet-name "vnet-cara-zta" -n "snet-exp" `
        --network-security-group "nsg-cara-zta" -o none
    if ($LASTEXITCODE -ne 0) { throw "subnet nsg update failed" }

    $img = "Canonical:ubuntu-24_04-lts:server:latest"
    $zoneArgs = @()
    if ($Zone -ne "") { $zoneArgs = @("--zone", $Zone) }

    Write-Host "  Creating cara-pdp-srv ($ServerSku) & cara-k6-client ($ClientSku)..."
    & $Az vm create -g $ResourceGroup -n "cara-pdp-srv" --location $Location @zoneArgs `
        --size $ServerSku --image $img --security-type Standard `
        --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
        --public-ip-sku Standard --accelerated-networking true `
        --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
        --admin-username $AdminUser --ssh-key-values $PubKeyPath --no-wait -o none
    if ($LASTEXITCODE -ne 0) { throw "az vm create cara-pdp-srv failed" }

    & $Az vm create -g $ResourceGroup -n "cara-k6-client" --location $Location @zoneArgs `
        --size $ClientSku --image $img --security-type Standard `
        --vnet-name "vnet-cara-zta" --subnet "snet-exp" --nsg "nsg-cara-zta" `
        --public-ip-sku Standard --accelerated-networking true `
        --os-disk-size-gb 30 --storage-sku StandardSSD_LRS `
        --admin-username $AdminUser --ssh-key-values $PubKeyPath --no-wait -o none
    if ($LASTEXITCODE -ne 0) { throw "az vm create cara-k6-client failed" }

    & $Az vm wait -g $ResourceGroup -n "cara-pdp-srv" --created
    if ($LASTEXITCODE -ne 0) { throw "vm wait cara-pdp-srv failed" }
    & $Az vm wait -g $ResourceGroup -n "cara-k6-client" --created
    if ($LASTEXITCODE -ne 0) { throw "vm wait cara-k6-client failed" }

    $srvIpJson = (& $Az vm list-ip-addresses -g $ResourceGroup -n "cara-pdp-srv" -o json | ConvertFrom-Json)[0].virtualMachine.network
    $cliIpJson = (& $Az vm list-ip-addresses -g $ResourceGroup -n "cara-k6-client" -o json | ConvertFrom-Json)[0].virtualMachine.network

    $state = [PSCustomObject]@{
        resource_group  = $ResourceGroup
        location        = $Location
        zone            = $Zone
        server_sku      = $ServerSku
        client_sku      = $ClientSku
        server_pub_ip   = $srvIpJson.publicIpAddresses[0].ipAddress
        server_priv_ip  = $srvIpJson.privateIpAddresses[0]
        client_pub_ip   = $cliIpJson.publicIpAddresses[0].ipAddress
        client_priv_ip  = $cliIpJson.privateIpAddresses[0]
    }
    $state | ConvertTo-Json -Depth 4 | Set-Content -Path $StateFile -Encoding UTF8
    Write-Host ("  Provisioned OK: server={0} (priv {1}), client={2} (priv {3})" -f $state.server_pub_ip, $state.server_priv_ip, $state.client_pub_ip, $state.client_priv_ip)
}

function Step-Deploy {
    $st = Get-AzureEndpoints
    Write-Host ">>> Building binaries and deploying to Azure VMs <<<"
    New-Item -ItemType Directory -Force -Path (Join-Path $RepoRoot "bin") | Out-Null

    $linuxBin = Join-Path $RepoRoot "bin\authorization-server-linux"
    $prevGOOS = $env:GOOS; $prevGOARCH = $env:GOARCH
    $env:GOOS = "linux"; $env:GOARCH = "amd64"
    & go build -o $linuxBin ./cmd/authorization-server
    if ($null -eq $prevGOOS) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $prevGOOS }
    if ($null -eq $prevGOARCH) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $prevGOARCH }
    if ($LASTEXITCODE -ne 0) { throw "go build linux failed" }

    $anaBin = Join-Path $RepoRoot "bin\sysanalyze.exe"
    & go build -o $anaBin ./cmd/sysanalyze
    if ($LASTEXITCODE -ne 0) { throw "go build sysanalyze failed" }

    # Wait briefly for SSH readiness on both VMs.
    foreach ($ip in @($st.server_pub_ip, $st.client_pub_ip)) {
        $ok = $false
        for ($i = 0; $i -lt 30; $i++) {
            try {
                Invoke-Ssh $ip "echo ready" | Out-Null
                $ok = $true
                break
            } catch {
                Start-Sleep -Seconds 3
            }
        }
        if (-not $ok) { throw "SSH not reachable on $ip" }
    }

    # Upload binary to server VM.
    Invoke-ScpTo $linuxBin $st.server_pub_ip "/home/${AdminUser}/cara-pdp.new"
    Invoke-Ssh $st.server_pub_ip "mv -f ~/cara-pdp.new ~/cara-pdp && chmod +x ~/cara-pdp"

    # Setup client VM: upload runner + load_test.js, install k6 v2.0.0, create ephemeral intra-VNet SSH key.
    Invoke-Ssh $st.client_pub_ip "mkdir -p ~/azure_bench/out"
    Invoke-ScpTo (Join-Path $RepoRoot "experiments\k6\azure_runner.py") $st.client_pub_ip "/home/${AdminUser}/azure_bench/azure_runner.py"
    Invoke-ScpTo (Join-Path $RepoRoot "experiments\k6\load_test.js") $st.client_pub_ip "/home/${AdminUser}/azure_bench/load_test.js"

    $clientInit = @'
set -euo pipefail
sed -i 's/\r$//' ~/azure_bench/azure_runner.py ~/azure_bench/load_test.js
chmod +x ~/azure_bench/azure_runner.py
if ! command -v k6 >/dev/null 2>&1; then
  curl -fsSL https://github.com/grafana/k6/releases/download/v2.0.0/k6-v2.0.0-linux-amd64.tar.gz -o /tmp/k6.tgz
  tar -xzf /tmp/k6.tgz -C /tmp
  sudo mv /tmp/k6-v2.0.0-linux-amd64/k6 /usr/local/bin/k6
  sudo chmod +x /usr/local/bin/k6
  rm -rf /tmp/k6.tgz /tmp/k6-v2.0.0-linux-amd64
fi
if [ ! -f ~/.ssh/exp_key ]; then
  ssh-keygen -t ed25519 -N "" -f ~/.ssh/exp_key >/dev/null
fi
k6 version
cat ~/.ssh/exp_key.pub
'@
    $initOut = Invoke-Ssh $st.client_pub_ip ($clientInit -replace "`r`n", "`n")
    $expPubKey = ($initOut | Select-Object -Last 1).Trim()
    if (-not $expPubKey.StartsWith("ssh-ed25519")) {
        throw "Unexpected ephemeral SSH pubkey: $expPubKey"
    }
    Invoke-Ssh $st.server_pub_ip "mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && (grep -qxF '$expPubKey' ~/.ssh/authorized_keys || echo '$expPubKey' >> ~/.ssh/authorized_keys)"
    Write-Host "  Deploy OK: k6 + binary + intra-VNet SSH configured."
}

function Step-Run {
    $st = Get-AzureEndpoints
    Write-Host ">>> Running Azure multi-VM suite ($Suite) via detached runner + watcher <<<"
    $resumeFlag = if ($Resume) { "--resume" } else { "" }
    $launchCmd = @"
mkdir -p ~/azure_bench/out
rm -f ~/azure_bench/runner.rc
nohup python3 -u ~/azure_bench/azure_runner.py --suite $Suite --srv-priv-ip $($st.server_priv_ip) --srv-user $AdminUser --key ~/.ssh/exp_key --load-js ~/azure_bench/load_test.js --out-dir ~/azure_bench/out --e5-reps $E5Reps --e4a-reps $E4aReps --region $($st.location) --server-sku $($st.server_sku) --client-sku $($st.client_sku) $resumeFlag > ~/azure_bench/run.log 2>&1 < /dev/null &
RPID=`$!
echo `$RPID > ~/azure_bench/runner.pid
wait `$RPID
RC=`$?
echo `$RC > ~/azure_bench/runner.rc
exit `$RC
"@
    $lfCmd = ($launchCmd -replace "`r`n", "`n")
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($lfCmd))
    $watchArgs = $SshOpts + @("-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=8", "${AdminUser}@$($st.client_pub_ip)", "echo $b64 | base64 -d | bash -e")
    & ssh.exe @watchArgs
    $sshCode = $LASTEXITCODE
    if ($sshCode -ne 0) {
        Write-Warning "Watcher SSH exited $sshCode; checking remote runner status..."
        for ($w = 0; $w -lt 120; $w++) {
            $rc = ""
            try {
                $rc = (Invoke-Ssh $st.client_pub_ip "if [ -f ~/azure_bench/runner.rc ]; then cat ~/azure_bench/runner.rc; elif [ -f ~/azure_bench/runner.pid ] && kill -0 `$(cat ~/azure_bench/runner.pid) 2>/dev/null; then echo RUNNING; else echo MISSING; fi").Trim()
            } catch {
                Write-Warning "Poll attempt failed: $_"
                Start-Sleep -Seconds 20
                continue
            }
            if ($rc -eq "0") { Write-Host "  Remote runner finished with rc=0."; return }
            if ($rc -ne "RUNNING") {
                try { Invoke-Ssh $st.client_pub_ip "tail -n 30 ~/azure_bench/run.log" } catch {}
                throw "Remote runner ended with status: $rc"
            }
            Start-Sleep -Seconds 20
        }
        throw "Timed out waiting for remote runner"
    }
    Invoke-Ssh $st.client_pub_ip "tail -n 15 ~/azure_bench/run.log"
}

function Step-Pull {
    $st = Get-AzureEndpoints
    $anaBin = Join-Path $RepoRoot "bin\sysanalyze.exe"
    Write-Host ">>> Pulling Azure results to $OutDir and analyzing <<<"
    foreach ($f in @("environment_azure.json", "e5_azure_stress_g5.csv", "e4a_azure_revoke.csv")) {
        try {
            Invoke-ScpFrom $st.client_pub_ip "/home/${AdminUser}/azure_bench/out/$f" (Join-Path $OutDir $f)
            Write-Host "  Downloaded $f"
        } catch {
            Write-Warning "Skipping $f (not found on remote): $_"
        }
    }
    $e5Csv = Join-Path $OutDir "e5_azure_stress_g5.csv"
    if (Test-Path $e5Csv) {
        & $anaBin -in $e5Csv -out (Join-Path $OutDir "e5_azure_stats.md") -group "stage" -title "E5_azure: Multi-VM Azure Cloud Cgroup v2 Stress Sweep (CPUQuota=200%, MemoryMax=512M, n=$E5Reps)"
    }
    $e4aCsv = Join-Path $OutDir "e4a_azure_revoke.csv"
    if (Test-Path $e4aCsv) {
        & $anaBin -in $e4aCsv -out (Join-Path $OutDir "e4a_azure_stats.md") -group "stage" -title "E4a_azure: Cross-VM Azure Privileged HTTP Revocation (G4, 300 RPS, n=$E4aReps)"
        & $anaBin -in $e4aCsv -out (Join-Path $OutDir "e4a_azure_stats_vs_b1.md") -group "stage" -base "B1_per10s" -comp "P1_cara" -title "E4a_azure: P1_cara vs B1_per10s Cross-VM Revocation (n=$E4aReps)"
    }
    $valPy = Join-Path $RepoRoot "experiments\scripts\validate_azure_rerun.py"
    if (Test-Path $valPy) {
        Write-Host ">>> Running post-rerun Azure validation & figure update <<<"
        & python $valPy
        if ($LASTEXITCODE -ne 0) { Write-Warning "validate_azure_rerun.py exited $LASTEXITCODE" }
    }
}

function Step-Cleanup {
    Write-Host ">>> Deleting Azure ResourceGroup=$ResourceGroup to preserve credit <<<"
    & $Az group delete -n $ResourceGroup --yes --no-wait -o none
    if ($LASTEXITCODE -ne 0) {
        Write-Warning "az group delete exited $LASTEXITCODE"
    } else {
        Write-Host "  Delete queued (--no-wait). Verify in portal or 'az group exists -n $ResourceGroup'."
        Start-Sleep -Seconds 2
        & $Az group list --query "[?name=='$ResourceGroup'].{name:name, state:properties.provisioningState}" -o table
    }
}

switch ($Action) {
    "Provision" { Step-Provision }
    "Deploy"    { Step-Deploy }
    "Run"       { Step-Run }
    "Pull"      { Step-Pull }
    "Cleanup"   { Step-Cleanup }
    "All" {
        try {
            Step-Provision
            Step-Deploy
            Step-Run
            Step-Pull
        } finally {
            Step-Cleanup
        }
    }
}
