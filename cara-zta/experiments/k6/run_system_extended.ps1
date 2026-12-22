param(
    [ValidateSet("All", "E1", "E2", "E3", "E4", "E4a", "E4b", "E4c")]
    [string]$Suite = "All",
    [string]$K6Path = "C:\Program Files\k6\k6.exe",
    [int]$BasePort = 18300,
    [int]$E2Reps = 10,
    [int]$E3Reps = 10,
    [int]$E4aReps = 10,
    [int]$E4bReps = 10,
    [switch]$Resume,
    [switch]$SkipBuild
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..\..")
Set-Location $RepoRoot

if (-not (Test-Path $K6Path)) {
    throw "k6 executable not found at $K6Path"
}

$BinDir = Join-Path $RepoRoot "bin"
$SrvBin = Join-Path $BinDir "authorization-server.exe"
$AnaBin = Join-Path $BinDir "sysanalyze.exe"
if (-not $SkipBuild) {
    Write-Host "Building authorization-server and sysanalyze..."
    New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
    & go build -o $SrvBin ./cmd/authorization-server
    if ($LASTEXITCODE -ne 0) { throw "go build authorization-server failed" }
    & go build -o $AnaBin ./cmd/sysanalyze
    if ($LASTEXITCODE -ne 0) { throw "go build sysanalyze failed" }
}

$OutDir = Join-Path $RepoRoot "experiments\results\system_extended"
$RawDir = Join-Path $OutDir "raw"
New-Item -ItemType Directory -Force -Path $RawDir | Out-Null

# Record hardware & runtime environment metadata once.
$cpu = Get-CimInstance Win32_Processor | Select-Object -First 1 Name, NumberOfCores, NumberOfLogicalProcessors
$ramGB = [math]::Round((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory / 1GB, 2)
$osCap = (Get-CimInstance Win32_OperatingSystem).Caption
$envMeta = [PSCustomObject]@{
    timestamp_utc = (Get-Date).ToUniversalTime().ToString("o")
    os            = $osCap
    cpu_name      = $cpu.Name
    cores         = $cpu.NumberOfCores
    logical_cpus  = $cpu.NumberOfLogicalProcessors
    ram_gb        = $ramGB
    go_version    = (& go version)
    k6_version    = (& $K6Path version)
}
$envMeta | ConvertTo-Json -Depth 3 | Set-Content -Path (Join-Path $OutDir "environment.json") -Encoding UTF8

$LoadScript = Join-Path $RepoRoot "experiments\k6\load_test.js"
$TrendStats = "avg,min,med,max,p(90),p(95),p(99)"
$script:PortSeq = $BasePort

function Next-Port {
    $p = $script:PortSeq
    $script:PortSeq++
    return $p
}

function Get-Stat($mObj, [string]$propName) {
    if ($null -eq $mObj) { return 0.0 }
    $p = $mObj.PSObject.Properties[$propName]
    if ($null -eq $p -or $null -eq $p.Value) { return 0.0 }
    return [double]$p.Value
}

function Get-Count($metricsObj, [string]$metricName) {
    $p = $metricsObj.PSObject.Properties[$metricName]
    if ($null -eq $p -or $null -eq $p.Value) { return 0 }
    return [int]$p.Value.count
}

function Format-ProcessArgString([string[]]$argArr) {
    $quoted = foreach ($a in $argArr) {
        if ($a -match '[\s"]') {
            '"' + ($a -replace '"', '\"') + '"'
        } else {
            $a
        }
    }
    return ($quoted -join ' ')
}

function Start-TestServer([int]$port, [string[]]$srvArgs, [string]$goMaxProcs, [string]$tag) {
    $stdoutLog = Join-Path $RawDir "${tag}_server.out.log"
    $stderrLog = Join-Path $RawDir "${tag}_server.err.log"
    $argStr = Format-ProcessArgString (@("-addr", "127.0.0.1:$port") + $srvArgs)
    $prevGMP = $env:GOMAXPROCS
    try {
        if ($goMaxProcs -ne "") { $env:GOMAXPROCS = $goMaxProcs }
        $proc = Start-Process -FilePath $SrvBin -ArgumentList $argStr `
            -PassThru -WindowStyle Hidden -RedirectStandardOutput $stdoutLog -RedirectStandardError $stderrLog
    } finally {
        if ($null -eq $prevGMP -or $prevGMP -eq "") {
            Remove-Item Env:GOMAXPROCS -ErrorAction SilentlyContinue
        } else {
            $env:GOMAXPROCS = $prevGMP
        }
    }

    $baseUrl = "http://127.0.0.1:$port"
    for ($i = 0; $i -lt 50; $i++) {
        if ($proc.HasExited) { throw "Server $tag exited prematurely ($($proc.ExitCode))" }
        try {
            $h = Invoke-RestMethod -Uri "$baseUrl/healthz" -TimeoutSec 2
            if ($h.status -eq "ok") { return $proc }
        } catch {
            Start-Sleep -Milliseconds 100
        }
    }
    Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    throw "Server $tag failed /healthz"
}

function Invoke-K6Run([string]$jsonOut, [string]$logOut, [hashtable]$k6Env) {
    $argsList = @("run", "--quiet", "--summary-export", $jsonOut, "--summary-trend-stats", $TrendStats)
    foreach ($kv in $k6Env.GetEnumerator()) {
        $argsList += "-e"
        $argsList += "$($kv.Key)=$($kv.Value)"
    }
    $argsList += $LoadScript

    $prevEAP = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    & $K6Path @argsList > $logOut 2>&1
    $exitCode = $LASTEXITCODE
    $ErrorActionPreference = $prevEAP
    if (-not (Test-Path $jsonOut)) {
        throw "k6 did not emit $jsonOut (exit=$exitCode); see $logOut"
    }
    return $exitCode
}

function Run-MeasuredPair(
    [string]$tag,
    [string[]]$srvArgs,
    [string]$goMaxProcs,
    [hashtable]$k6Env,
    [string]$warmupDur,
    [string]$measureDur
) {
    $port = Next-Port
    $baseUrl = "http://127.0.0.1:$port"
    $k6Env["BASE_URL"] = $baseUrl

    $proc = Start-TestServer $port $srvArgs $goMaxProcs $tag
    try {
        # Warm-up
        $warmEnv = @{}
        foreach ($kv in $k6Env.GetEnumerator()) { $warmEnv[$kv.Key] = $kv.Value }
        $warmEnv["DURATION"] = $warmupDur
        $null = Invoke-K6Run (Join-Path $RawDir "${tag}_warmup.json") (Join-Path $RawDir "${tag}_warmup.log") $warmEnv

        Start-Sleep -Milliseconds 250
        $pre = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
        $pre | ConvertTo-Json -Depth 6 | Set-Content -Path (Join-Path $RawDir "${tag}_metrics_pre.json") -Encoding UTF8

        # Measurement
        $measEnv = @{}
        foreach ($kv in $k6Env.GetEnumerator()) { $measEnv[$kv.Key] = $kv.Value }
        $measEnv["DURATION"] = $measureDur
        $k6JsonPath = Join-Path $RawDir "${tag}_k6.json"
        $k6Exit = Invoke-K6Run $k6JsonPath (Join-Path $RawDir "${tag}_k6.log") $measEnv

        $post = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
        $post | ConvertTo-Json -Depth 6 | Set-Content -Path (Join-Path $RawDir "${tag}_metrics_post.json") -Encoding UTF8
        $k6 = Get-Content -Path $k6JsonPath -Raw | ConvertFrom-Json

        return [PSCustomObject]@{
            k6Exit = $k6Exit
            k6     = $k6
            pre    = $pre
            post   = $post
        }
    } finally {
        if ($proc -and -not $proc.HasExited) {
            Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
            $null = $proc.WaitForExit(3000)
        }
    }
}

function Build-StandardRow($res, [hashtable]$meta) {
    $m = $res.k6.metrics
    $pre = $res.pre
    $post = $res.post
    $dropped = Get-Count $m "dropped_iterations"
    $fullEv = Get-Count $m "cara_event_mode_full"
    $incEv = Get-Count $m "cara_event_mode_inc"
    $totMode = $fullEv + $incEv
    $fbRate = if ($totMode -gt 0) { [math]::Round($fullEv / [double]$totMode, 4) } else { 0.0 }

    $row = [ordered]@{}
    foreach ($kv in $meta.GetEnumerator()) { $row[$kv.Key] = $kv.Value }
    $row["k6_exit"]              = $res.k6Exit
    $row["achieved_iter_rps"]    = [math]::Round((Get-Stat $m.iterations "rate"), 2)
    $row["iterations"]           = [int](Get-Stat $m.iterations "count")
    $row["dropped_iterations"]   = $dropped
    $row["http_err_rate"]        = [math]::Round((Get-Stat $m.http_req_failed "value"), 6)
    $row["http_p50_ms"]          = [math]::Round((Get-Stat $m.http_req_duration "med"), 3)
    $row["http_p95_ms"]          = [math]::Round((Get-Stat $m.http_req_duration "p(95)"), 3)
    $row["http_p99_ms"]          = [math]::Round((Get-Stat $m.http_req_duration "p(99)"), 3)
    $row["http_max_ms"]          = [math]::Round((Get-Stat $m.http_req_duration "max"), 3)
    $row["event_p50_ms"]         = [math]::Round((Get-Stat $m.cara_event_http_ms "med"), 3)
    $row["event_p95_ms"]         = [math]::Round((Get-Stat $m.cara_event_http_ms "p(95)"), 3)
    $row["event_p99_ms"]         = [math]::Round((Get-Stat $m.cara_event_http_ms "p(99)"), 3)
    $row["enforce_p95_ms"]       = [math]::Round((Get-Stat $m.cara_enforce_http_ms "p(95)"), 3)
    $row["enforce_p99_ms"]       = [math]::Round((Get-Stat $m.cara_enforce_http_ms "p(99)"), 3)
    $row["k6_full_events"]       = $fullEv
    $row["k6_inc_events"]        = $incEv
    $row["k6_fallback_rate"]     = $fbRate
    $row["srv_auth_delta"]       = [int64]$post.authorizations_total - [int64]$pre.authorizations_total
    $row["srv_event_delta"]      = [int64]$post.events_total - [int64]$pre.events_total
    $row["srv_enforce_delta"]    = [int64]$post.enforcements_total - [int64]$pre.enforcements_total
    $row["srv_evals_delta"]      = [int64]$post.evaluations_total - [int64]$pre.evaluations_total
    $row["srv_fallbacks_delta"]  = [int64]$post.fallbacks_total - [int64]$pre.fallbacks_total
    $row["srv_invalid_delta"]    = [int64]$post.invalid_events_total - [int64]$pre.invalid_events_total
    $row["srv_revokes_delta"]    = [int64]$post.revocations_total - [int64]$pre.revocations_total
    $row["srv_solver_ms_sum"]    = [math]::Round(([int64]$post.solver_ns_sum - [int64]$pre.solver_ns_sum) / 1e6, 3)
    $row["srv_store_ms_sum"]     = [math]::Round(([int64]$post.store_ns_sum - [int64]$pre.store_ns_sum) / 1e6, 3)
    $row["srv_cpu_sec_delta"]    = [math]::Round([double]$post.cpu_seconds_total - [double]$pre.cpu_seconds_total, 4)
    $row["heap_alloc_mb"]        = [math]::Round(([double]$post.heap_alloc_bytes) / 1MB, 2)
    $row["sys_mb"]               = [math]::Round(([double]$post.sys_bytes) / 1MB, 2)
    return [PSCustomObject]$row
}

    # ==============================================================================
    # E1: Multi-repetition G4 (L1, L3, L5; n=6 balanced pairs; unconstrained host)
    # ==============================================================================
    if ($Suite -eq "All" -or $Suite -eq "E1") {
        Write-Host ">>> Running E1: Multi-rep G4 (L1/L3/L5 x n=6 balanced) <<<"
        $e1Rows = New-Object System.Collections.Generic.List[object]
        $stages = @(
            @{ Name = "L1_100";  RPS = 100;  PreVUs = 32;  MaxVUs = 128 },
            @{ Name = "L3_500";  RPS = 500;  PreVUs = 128; MaxVUs = 512 },
            @{ Name = "L5_1000"; RPS = 1000; PreVUs = 256; MaxVUs = 1024 }
        )
        foreach ($st in $stages) {
            for ($rep = 0; $rep -lt 6; $rep++) {
                $order = if (($rep % 2) -eq 0) { @("B3_full", "P1_cara") } else { @("P1_cara", "B3_full") }
                for ($oi = 0; $oi -lt $order.Count; $oi++) {
                    $eng = $order[$oi]
                    $tag = "e1_$($st.Name)_r${rep}_$eng"
                    $srvArgs = @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "100", "-extra-cons", "250")
                    $k6Env = @{ TARGET_RPS = "$($st.RPS)"; PRE_VUS = "$($st.PreVUs)"; MAX_VUS = "$($st.MaxVUs)"; EVENT_PROB = "0.5" }
                    $res = Run-MeasuredPair $tag $srvArgs "" $k6Env "3s" "10s"
                    $row = Build-StandardRow $res @{ stage = $st.Name; target_rps = $st.RPS; engine = $eng; rep = $rep; run_order = ($oi + 1) }
                    $e1Rows.Add($row)
                    Write-Host ("  [E1] {0} r{1} {2}: it/s={3} p95={4}ms p99={5}ms evals={6} cpu={7}s" -f $st.Name, $rep, $eng, $row.achieved_iter_rps, $row.http_p95_ms, $row.http_p99_ms, $row.srv_evals_delta, $row.srv_cpu_sec_delta)
                }
            }
        }
        $e1Csv = Join-Path $OutDir "e1_multirep.csv"
        $e1Rows | Export-Csv -Path $e1Csv -NoTypeInformation -Encoding UTF8
        & $AnaBin -in $e1Csv -out (Join-Path $OutDir "e1_stats.md") -group "stage" -title "E1: Multi-Rep G4 Statistical Comparison (n=6)"
    }

    # ==============================================================================
    # E2: G5 Scale + Bounded-CPU (GOMAXPROCS=2) Stress Curve to Saturation
    # ==============================================================================
    if ($Suite -eq "All" -or $Suite -eq "E2") {
        Write-Host ">>> Running E2: G5 Scale + GOMAXPROCS=2 Stress Curve (1000..6500 RPS, n=$E2Reps) <<<"
        $e2Rows = New-Object System.Collections.Generic.List[object]
        $stressLevels = @(
            @{ Name = "S1_1000"; RPS = 1000 },
            @{ Name = "S2_2000"; RPS = 2000 },
            @{ Name = "S3_3500"; RPS = 3500 },
            @{ Name = "S4_5000"; RPS = 5000 },
            @{ Name = "S5_6500"; RPS = 6500 }
        )
        foreach ($st in $stressLevels) {
            for ($rep = 0; $rep -lt $E2Reps; $rep++) {
                $order = if ((($rep + $stressLevels.IndexOf($st)) % 2) -eq 0) { @("B3_full", "P1_cara") } else { @("P1_cara", "B3_full") }
                for ($oi = 0; $oi -lt $order.Count; $oi++) {
                    $eng = $order[$oi]
                    $tag = "e2_$($st.Name)_r${rep}_$eng"
                    $srvArgs = @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "250", "-extra-cons", "500")
                    $k6Env = @{ TARGET_RPS = "$($st.RPS)"; PRE_VUS = "512"; MAX_VUS = "2048"; EVENT_PROB = "0.5" }
                    $res = Run-MeasuredPair $tag $srvArgs "2" $k6Env "3s" "8s"
                    $row = Build-StandardRow $res @{ stage = $st.Name; target_rps = $st.RPS; engine = $eng; rep = $rep; run_order = ($oi + 1) }
                    $e2Rows.Add($row)
                    Write-Host ("  [E2] {0} r{1} {2}: it/s={3} drop={4} p95={5}ms p99={6}ms ev_p95={7}ms cpu={8}s" -f $st.Name, $rep, $eng, $row.achieved_iter_rps, $row.dropped_iterations, $row.http_p95_ms, $row.http_p99_ms, $row.event_p95_ms, $row.srv_cpu_sec_delta)
                }
            }
        }
        $e2Csv = Join-Path $OutDir "e2_stress_g5.csv"
        $e2Rows | Export-Csv -Path $e2Csv -NoTypeInformation -Encoding UTF8
        & $AnaBin -in $e2Csv -out (Join-Path $OutDir "e2_stats.md") -group "stage" -title "E2: G5 Bounded-CPU Stress Sweep (GOMAXPROCS=2, n=$E2Reps)"
    }

    # ==============================================================================
    # E3: Broad-Impact Context Shift Curve (H5 at HTTP Layer, G5, GOMAXPROCS=2, 500 RPS)
    # ==============================================================================
    if ($Suite -eq "All" -or $Suite -eq "E3") {
        # Unreferenced attribute indices for BuildExtendedCSP(..., 250, 500, seed=42): [1,35,202,234].
        # Track A skips them to isolate ClosureBound (|Closure| > 0.5*507 = 253.5 between K=65 and K=66)
        # and sweeps 1<=K<10; Track B (U002_unindexed) verifies §6.4 Condition 3 (incomplete metadata).
    $skipList = "1,35,202,234"
    $e3Csv = Join-Path $OutDir "e3_broad_h5.csv"
    $e3DonePairs = @{}
    if ($Resume -and (Test-Path $e3Csv)) {
        $existing = @(Import-Csv $e3Csv)
        $byPair = @{}
        foreach ($r in $existing) {
            $pk = "$($r.stage)|$($r.rep)"
            if (-not $byPair.ContainsKey($pk)) { $byPair[$pk] = @() }
            $byPair[$pk] += $r
        }
        $cleanRows = New-Object System.Collections.Generic.List[object]
        foreach ($r in $existing) {
            $pk = "$($r.stage)|$($r.rep)"
            $engs = @($byPair[$pk] | ForEach-Object { $_.engine } | Select-Object -Unique)
            if ($engs.Count -ge 2) {
                $cleanRows.Add($r)
                $e3DonePairs[$pk] = $true
            }
        }
        if ($cleanRows.Count -gt 0) {
            $cleanRows | Export-Csv -Path $e3Csv -NoTypeInformation -Encoding UTF8
            Write-Host ("  [E3 Resume] Loaded {0} complete pairs ({1} rows) from e3_broad_h5.csv" -f $e3DonePairs.Count, $cleanRows.Count)
        } else {
            Remove-Item $e3Csv -Force -ErrorAction SilentlyContinue
        }
    } elseif (Test-Path $e3Csv) {
        Remove-Item $e3Csv -Force -ErrorAction SilentlyContinue
    }

    Write-Host ">>> Running E3: Broad-Impact Context Shift H5 (1<=K<=200 indexed + U002 unindexed @ 500 RPS, G5, n=$E3Reps) <<<"
    $kLevels = @(
        @{ Name = "K000_net";       K = 0;   Skip = "" },
        @{ Name = "K001_attr";      K = 1;   Skip = $skipList },
        @{ Name = "K002_attr";      K = 2;   Skip = $skipList },
        @{ Name = "K005_attr";      K = 5;   Skip = $skipList },
        @{ Name = "K008_attr";      K = 8;   Skip = $skipList },
        @{ Name = "K010_attr";      K = 10;  Skip = $skipList },
        @{ Name = "K040_attr";      K = 40;  Skip = $skipList },
        @{ Name = "K065_attr";      K = 65;  Skip = $skipList },
        @{ Name = "K066_attr";      K = 66;  Skip = $skipList },
        @{ Name = "K120_attr";      K = 120; Skip = $skipList },
        @{ Name = "K200_attr";      K = 200; Skip = $skipList },
        @{ Name = "U002_unindexed"; K = 2;   Skip = "" }
    )
    foreach ($kl in $kLevels) {
        for ($rep = 0; $rep -lt $E3Reps; $rep++) {
            $pk = "$($kl.Name)|$rep"
            if ($e3DonePairs.ContainsKey($pk)) {
                $script:PortSeq += 2
                continue
            }
            $pairRows = New-Object System.Collections.Generic.List[object]
            $order = if ((($rep + $kLevels.IndexOf($kl)) % 2) -eq 0) { @("B3_full", "P1_cara") } else { @("P1_cara", "B3_full") }
            for ($oi = 0; $oi -lt $order.Count; $oi++) {
                $eng = $order[$oi]
                $tag = "e3_$($kl.Name)_r${rep}_$eng"
                $srvArgs = @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "250", "-extra-cons", "500")
                $k6Env = @{ TARGET_RPS = "500"; PRE_VUS = "128"; MAX_VUS = "512"; EVENT_PROB = "0.5"; BATCH_ATTRS = "$($kl.K)"; SKIP_ATTRS = "$($kl.Skip)" }
                $res = Run-MeasuredPair $tag $srvArgs "2" $k6Env "3s" "8s"
                $row = Build-StandardRow $res @{ stage = $kl.Name; batch_attrs = $kl.K; skip_attrs = $kl.Skip; engine = $eng; rep = $rep; run_order = ($oi + 1) }
                $pairRows.Add($row)
                Write-Host ("  [E3] {0} r{1} {2}: ev_p95={3}ms evals={4} fb_rate={5} cpu={6}s" -f $kl.Name, $rep, $eng, $row.event_p95_ms, $row.srv_evals_delta, $row.k6_fallback_rate, $row.srv_cpu_sec_delta)
            }
            if (Test-Path $e3Csv) {
                $pairRows | Export-Csv -Path $e3Csv -Append -NoTypeInformation -Encoding UTF8
            } else {
                $pairRows | Export-Csv -Path $e3Csv -NoTypeInformation -Encoding UTF8
            }
        }
    }
    & $AnaBin -in $e3Csv -out (Join-Path $OutDir "e3_stats.md") -group "stage" -title "E3: H5 Broad-Impact Context Shift & Threshold Isolation at HTTP Layer (G5, n=$E3Reps)"
}

# ==============================================================================
# E4: ZTA Revocation Latency (E4a), Security Hardening Overhead (E4b), Soak (E4c)
# ==============================================================================
if ($Suite -eq "All" -or $Suite -eq "E4" -or $Suite -eq "E4a") {
    # --- E4a ---
    Write-Host ">>> Running E4a: Privileged HTTP Revocation Latency & Consistency (B3_full vs P1_cara vs B1_per10s, n=$E4aReps) <<<"
    $e4aRows = New-Object System.Collections.Generic.List[object]
    $engList = @("B3_full", "P1_cara", "B1_per10s")
    for ($rep = 0; $rep -lt $E4aReps; $rep++) {
        $rot = $rep % $engList.Count
        $orderedEngs = for ($k = 0; $k -lt $engList.Count; $k++) { $engList[($k + $rot) % $engList.Count] }
        foreach ($eng in $orderedEngs) {
            $tag = "e4a_r${rep}_$eng"
            $srvArgs = @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "100", "-extra-cons", "250")
            $k6Env = @{ TARGET_RPS = "300"; PRE_VUS = "64"; MAX_VUS = "256"; MODE = "revoke" }
            $res = Run-MeasuredPair $tag $srvArgs "" $k6Env "2s" "8s"
            $m = $res.k6.metrics
            $blk = Get-Count $m "cara_revoke_blocked"
            $leak = Get-Count $m "cara_revoke_leaked"
            $stOk = Get-Count $m "cara_stale_conflict_ok"
            $stMiss = Get-Count $m "cara_stale_conflict_miss"
            $leakRate = if (($blk + $leak) -gt 0) { [math]::Round($leak / [double]($blk + $leak), 4) } else { 0.0 }
            $row = [PSCustomObject]@{
                stage               = "revoke_300rps"
                engine              = $eng
                rep                 = $rep
                k6_exit             = $res.k6Exit
                achieved_iter_rps   = [math]::Round((Get-Stat $m.iterations "rate"), 2)
                dropped_iterations  = (Get-Count $m "dropped_iterations")
                http_err_rate       = [math]::Round((Get-Stat $m.http_req_failed "value"), 6)
                revoke_blocked      = $blk
                revoke_leaked       = $leak
                leak_rate           = $leakRate
                stale_conflict_ok   = $stOk
                stale_conflict_miss = $stMiss
                revoke_rt_p50_ms    = [math]::Round((Get-Stat $m.cara_revoke_rt_ms "med"), 3)
                revoke_rt_p95_ms    = [math]::Round((Get-Stat $m.cara_revoke_rt_ms "p(95)"), 3)
                revoke_rt_p99_ms    = [math]::Round((Get-Stat $m.cara_revoke_rt_ms "p(99)"), 3)
                srv_revokes_delta   = ([int64]$res.post.revocations_total - [int64]$res.pre.revocations_total)
                srv_verconf_delta   = ([int64]$res.post.version_conflicts_total - [int64]$res.pre.version_conflicts_total)
                srv_evals_delta     = ([int64]$res.post.evaluations_total - [int64]$res.pre.evaluations_total)
                srv_cpu_sec_delta   = [math]::Round([double]$res.post.cpu_seconds_total - [double]$res.pre.cpu_seconds_total, 4)
            }
            $e4aRows.Add($row)
            Write-Host ("  [E4a] r{0} {1}: blocked={2} leaked={3} staleOk={4} T_rev_p95={5}ms evals={6}" -f $rep, $eng, $blk, $leak, $stOk, $row.revoke_rt_p95_ms, $row.srv_evals_delta)
        }
    }
    $e4aCsv = Join-Path $OutDir "e4a_revoke.csv"
    $e4aRows | Export-Csv -Path $e4aCsv -NoTypeInformation -Encoding UTF8
    & $AnaBin -in $e4aCsv -out (Join-Path $OutDir "e4a_stats.md") -group "stage" -title "E4a: Privileged HTTP Revocation Comparison (G4, 300 RPS, n=$E4aReps)"
}

if ($Suite -eq "All" -or $Suite -eq "E4" -or $Suite -eq "E4b") {
    # --- E4b ---
    Write-Host ">>> Running E4b: Security Hardening Overhead (Plain vs HMAC-SHA256+JSONL Audit @ 1000 RPS, G4, GOMAXPROCS=2, n=$E4bReps) <<<"
    $e4bRows = New-Object System.Collections.Generic.List[object]
    $secKey = "cara-zta-extended-hmac-key"
    $secProfiles = @("plain", "hmac_audit")
    for ($rep = 0; $rep -lt $E4bReps; $rep++) {
        foreach ($prof in $secProfiles) {
            $order = if (($rep % 2) -eq 0) { @("B3_full", "P1_cara") } else { @("P1_cara", "B3_full") }
            for ($oi = 0; $oi -lt $order.Count; $oi++) {
                $eng = $order[$oi]
                $tag = "e4b_${prof}_r${rep}_$eng"
                $srvArgs = @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "100", "-extra-cons", "250")
                $k6Env = @{ TARGET_RPS = "1000"; PRE_VUS = "256"; MAX_VUS = "1024"; EVENT_PROB = "0.5" }
                $auditFile = ""
                if ($prof -eq "hmac_audit") {
                    $auditFile = Join-Path $RawDir "${tag}_audit.jsonl"
                    $srvArgs += @("-hmac-secret", $secKey, "-audit-log", $auditFile)
                    $k6Env["HMAC_SECRET"] = $secKey
                }
                $res = Run-MeasuredPair $tag $srvArgs "2" $k6Env "3s" "8s"
                $auditMB = 0.0
                $auditLines = 0
                if ($auditFile -ne "" -and (Test-Path $auditFile)) {
                    $fi = Get-Item $auditFile
                    $auditMB = [math]::Round($fi.Length / 1MB, 2)
                    $auditLines = [System.Linq.Enumerable]::Count([System.IO.File]::ReadLines($auditFile))
                }
                $row = Build-StandardRow $res @{ stage = $prof; engine = $eng; rep = $rep; run_order = ($oi + 1); audit_mb = $auditMB; audit_lines = $auditLines }
                $e4bRows.Add($row)
                Write-Host ("  [E4b] {0} r{1} {2}: it/s={3} p95={4}ms cpu={5}s inv={6} auditMB={7} lines={8}" -f $prof, $rep, $eng, $row.achieved_iter_rps, $row.http_p95_ms, $row.srv_cpu_sec_delta, $row.srv_invalid_delta, $auditMB, $auditLines)
            }
        }
    }
    $e4bCsv = Join-Path $OutDir "e4b_security_overhead.csv"
    $e4bRows | Export-Csv -Path $e4bCsv -NoTypeInformation -Encoding UTF8
    & $AnaBin -in $e4bCsv -out (Join-Path $OutDir "e4b_stats_engines.md") -group "stage" -title "E4b: Engine Comparison Under Plain vs HMAC+JSONL (GOMAXPROCS=2, n=$E4bReps)"
    & $AnaBin -in $e4bCsv -out (Join-Path $OutDir "e4b_stats_tax.md") -group "engine" -eng-col "stage" -base "plain" -comp "hmac_audit" -title "E4b: Security Hardening Overhead Tax (hmac_audit / plain, n=$E4bReps)"
}

if ($Suite -eq "All" -or $Suite -eq "E4" -or $Suite -eq "E4c") {
    # --- E4c: 60s Soak ---
    Write-Host ">>> Running E4c: 60s Steady Soak (G5, GOMAXPROCS=2, 1000 RPS) <<<"
    $soakSeries = New-Object System.Collections.Generic.List[object]
    $soakSummary = New-Object System.Collections.Generic.List[object]
    foreach ($eng in @("B3_full", "P1_cara")) {
        $port = Next-Port
        $baseUrl = "http://127.0.0.1:$port"
        $tag = "e4c_soak_$eng"
        $proc = Start-TestServer $port @("-engine", $eng, "-fallback", "0.5", "-extra-vars", "250", "-extra-cons", "500") "2" $tag
        try {
            $warmEnv = @{ BASE_URL = $baseUrl; TARGET_RPS = "1000"; DURATION = "3s"; PRE_VUS = "256"; MAX_VUS = "1024"; EVENT_PROB = "0.5" }
            $null = Invoke-K6Run (Join-Path $RawDir "${tag}_warmup.json") (Join-Path $RawDir "${tag}_warmup.log") $warmEnv
            Start-Sleep -Milliseconds 300

            $k6Json = Join-Path $RawDir "${tag}_k6.json"
            $k6OutLog = Join-Path $RawDir "${tag}_k6.out.log"
            $k6ErrLog = Join-Path $RawDir "${tag}_k6.err.log"
            $k6ArgStr = Format-ProcessArgString @(
                "run", "--quiet", "--summary-export", $k6Json, "--summary-trend-stats", $TrendStats,
                "-e", "BASE_URL=$baseUrl", "-e", "TARGET_RPS=1000", "-e", "DURATION=60s",
                "-e", "PRE_VUS=256", "-e", "MAX_VUS=1024", "-e", "EVENT_PROB=0.5",
                $LoadScript
            )
            $t0 = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
            $soakSeries.Add([PSCustomObject]@{
                engine = $eng; t_sec = 0; reqs_total = $t0.requests_total; evals_total = $t0.evaluations_total;
                cpu_s = [math]::Round($t0.cpu_seconds_total, 4); heap_mb = [math]::Round($t0.heap_alloc_bytes / 1MB, 2);
                sys_mb = [math]::Round($t0.sys_bytes / 1MB, 2); goroutines = $t0.goroutines; active_sessions = $t0.active_sessions
            })

            $k6Proc = Start-Process -FilePath $K6Path -ArgumentList $k6ArgStr -PassThru -WindowStyle Hidden `
                -RedirectStandardOutput $k6OutLog -RedirectStandardError $k6ErrLog
            $null = $k6Proc.Handle
            for ($sec = 10; $sec -le 60; $sec += 10) {
                Start-Sleep -Seconds 10
                if (-not $proc.HasExited) {
                    $snap = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
                    $soakSeries.Add([PSCustomObject]@{
                        engine = $eng; t_sec = $sec; reqs_total = $snap.requests_total; evals_total = $snap.evaluations_total;
                        cpu_s = [math]::Round($snap.cpu_seconds_total, 4); heap_mb = [math]::Round($snap.heap_alloc_bytes / 1MB, 2);
                        sys_mb = [math]::Round($snap.sys_bytes / 1MB, 2); goroutines = $snap.goroutines; active_sessions = $snap.active_sessions
                    })
                    Write-Host ("  [E4c {0}] t={1}s heap={2}MB sys={3}MB goroutines={4} cpu={5}s" -f $eng, $sec, [math]::Round($snap.heap_alloc_bytes/1MB,2), [math]::Round($snap.sys_bytes/1MB,2), $snap.goroutines, [math]::Round($snap.cpu_seconds_total,2))
                }
            }
            $k6Proc.WaitForExit()
            $k6Final = Get-Content -Path $k6Json -Raw | ConvertFrom-Json
            $post = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
            $km = $k6Final.metrics
            $soakSummary.Add([PSCustomObject]@{
                engine             = $eng
                k6_exit            = $k6Proc.ExitCode
                achieved_iter_rps  = [math]::Round((Get-Stat $km.iterations "rate"), 2)
                iterations         = [int](Get-Stat $km.iterations "count")
                dropped_iterations = (Get-Count $km "dropped_iterations")
                http_err_rate      = [math]::Round((Get-Stat $km.http_req_failed "value"), 6)
                http_p50_ms        = [math]::Round((Get-Stat $km.http_req_duration "med"), 3)
                http_p95_ms        = [math]::Round((Get-Stat $km.http_req_duration "p(95)"), 3)
                http_p99_ms        = [math]::Round((Get-Stat $km.http_req_duration "p(99)"), 3)
                event_p95_ms       = [math]::Round((Get-Stat $km.cara_event_http_ms "p(95)"), 3)
                event_p99_ms       = [math]::Round((Get-Stat $km.cara_event_http_ms "p(99)"), 3)
                evals_delta        = ([int64]$post.evaluations_total - [int64]$t0.evaluations_total)
                cpu_delta_s        = [math]::Round(([double]$post.cpu_seconds_total - [double]$t0.cpu_seconds_total), 4)
                heap_start_mb      = [math]::Round($t0.heap_alloc_bytes / 1MB, 2)
                heap_end_mb        = [math]::Round($post.heap_alloc_bytes / 1MB, 2)
                sys_end_mb         = [math]::Round($post.sys_bytes / 1MB, 2)
                goroutines_end     = $post.goroutines
            })
        } finally {
            if ($proc -and -not $proc.HasExited) {
                Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
                $null = $proc.WaitForExit(3000)
            }
        }
    }
    $soakSeries | Export-Csv -Path (Join-Path $OutDir "e4c_soak_series.csv") -NoTypeInformation -Encoding UTF8
    $soakSummary | Export-Csv -Path (Join-Path $OutDir "e4c_soak_summary.csv") -NoTypeInformation -Encoding UTF8
}

Write-Host "Completed Suite=$Suite under $OutDir"

