param(
    [string]$K6Path = "C:\Program Files\k6\k6.exe",
    [int]$ExtraVars = 100,
    [int]$ExtraCons = 250,
    [double]$FallbackRatio = 0.5,
    [string]$WarmupDuration = "3s",
    [string]$MeasureDuration = "10s",
    [int]$BasePort = 18100,
    [switch]$SkipBuild
)

$ErrorActionPreference = "Stop"

$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..\..")
Set-Location $RepoRoot

if (-not (Test-Path $K6Path)) {
    throw "k6 executable not found at $K6Path"
}

$BinPath = Join-Path $RepoRoot "bin\authorization-server.exe"
if (-not $SkipBuild) {
    Write-Host "Building authorization-server..."
    New-Item -ItemType Directory -Force -Path (Join-Path $RepoRoot "bin") | Out-Null
    & go build -o $BinPath ./cmd/authorization-server
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
}
if (-not (Test-Path $BinPath)) {
    throw "Server binary missing at $BinPath"
}

$OutDir = Join-Path $RepoRoot "experiments\results\system"
$RawDir = Join-Path $OutDir "raw"
New-Item -ItemType Directory -Force -Path $RawDir | Out-Null

$Stages = @(
    @{ Name = "L1"; RPS = 100;  PreVUs = 32;  MaxVUs = 128 },
    @{ Name = "L2"; RPS = 250;  PreVUs = 64;  MaxVUs = 256 },
    @{ Name = "L3"; RPS = 500;  PreVUs = 128; MaxVUs = 512 },
    @{ Name = "L4"; RPS = 750;  PreVUs = 192; MaxVUs = 768 },
    @{ Name = "L5"; RPS = 1000; PreVUs = 256; MaxVUs = 1024 }
)

function Get-MetricStat($metricObj, [string]$propName) {
    if ($null -eq $metricObj) { return 0.0 }
    $p = $metricObj.PSObject.Properties[$propName]
    if ($null -eq $p -or $null -eq $p.Value) { return 0.0 }
    return [double]$p.Value
}

$Rows = New-Object System.Collections.Generic.List[object]
$LoadScript = Join-Path $RepoRoot "experiments\k6\load_test.js"
$TrendStats = "avg,min,med,max,p(90),p(95),p(99)"
$runIdx = 0

for ($sIdx = 0; $sIdx -lt $Stages.Count; $sIdx++) {
    $stage = $Stages[$sIdx]
    # Counterbalance engine execution order across stages.
    $engines = if (($sIdx % 2) -eq 0) { @("B3_full", "P1_cara") } else { @("P1_cara", "B3_full") }

    foreach ($eng in $engines) {
        $port = $BasePort + $runIdx
        $runIdx++
        $baseUrl = "http://127.0.0.1:$port"
        $tag = "$($stage.Name)_$eng"
        Write-Host ("=== Stage {0} ({1} RPS) | Engine {2} | {3} ===" -f $stage.Name, $stage.RPS, $eng, $baseUrl)

        $stdoutLog = Join-Path $RawDir "${tag}_server.out.log"
        $stderrLog = Join-Path $RawDir "${tag}_server.err.log"

        $serverArgs = @(
            "-addr", "127.0.0.1:$port",
            "-engine", $eng,
            "-fallback", "$FallbackRatio",
            "-extra-vars", "$ExtraVars",
            "-extra-cons", "$ExtraCons"
        )

        $proc = Start-Process -FilePath $BinPath -ArgumentList $serverArgs -PassThru -WindowStyle Hidden `
            -RedirectStandardOutput $stdoutLog -RedirectStandardError $stderrLog

        try {
            $ready = $false
            for ($i = 0; $i -lt 50; $i++) {
                if ($proc.HasExited) {
                    throw "Server $tag exited prematurely with code $($proc.ExitCode)"
                }
                try {
                    $h = Invoke-RestMethod -Uri "$baseUrl/healthz" -TimeoutSec 2
                    if ($h.status -eq "ok") { $ready = $true; break }
                } catch {
                    Start-Sleep -Milliseconds 100
                }
            }
            if (-not $ready) { throw "Server $tag failed healthz check" }

            # Warm-up run (results discarded, pre/post deltas isolate measurement phase).
            $warmupJson = Join-Path $RawDir "${tag}_warmup_k6.json"
            $warmupLog = Join-Path $RawDir "${tag}_warmup_k6.log"
            $prevEAP = $ErrorActionPreference
            $ErrorActionPreference = "Continue"
            & $K6Path run --quiet `
                --summary-export $warmupJson `
                --summary-trend-stats $TrendStats `
                -e "BASE_URL=$baseUrl" `
                -e "TARGET_RPS=$($stage.RPS)" `
                -e "DURATION=$WarmupDuration" `
                -e "PRE_VUS=$($stage.PreVUs)" `
                -e "MAX_VUS=$($stage.MaxVUs)" `
                $LoadScript > $warmupLog 2>&1
            $ErrorActionPreference = $prevEAP

            Start-Sleep -Milliseconds 300
            $pre = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
            $pre | ConvertTo-Json -Depth 6 | Set-Content -Path (Join-Path $RawDir "${tag}_metrics_pre.json") -Encoding UTF8

            # Measurement run.
            $k6JsonPath = Join-Path $RawDir "${tag}_k6.json"
            $k6LogPath = Join-Path $RawDir "${tag}_k6.log"
            $prevEAP = $ErrorActionPreference
            $ErrorActionPreference = "Continue"
            & $K6Path run --quiet `
                --summary-export $k6JsonPath `
                --summary-trend-stats $TrendStats `
                -e "BASE_URL=$baseUrl" `
                -e "TARGET_RPS=$($stage.RPS)" `
                -e "DURATION=$MeasureDuration" `
                -e "PRE_VUS=$($stage.PreVUs)" `
                -e "MAX_VUS=$($stage.MaxVUs)" `
                $LoadScript > $k6LogPath 2>&1
            $k6Exit = $LASTEXITCODE
            $ErrorActionPreference = $prevEAP

            if (-not (Test-Path $k6JsonPath)) {
                throw "k6 failed to produce $k6JsonPath (exit=$k6Exit); see $k6LogPath"
            }

            $post = Invoke-RestMethod -Uri "$baseUrl/metrics" -TimeoutSec 5
            $post | ConvertTo-Json -Depth 6 | Set-Content -Path (Join-Path $RawDir "${tag}_metrics_post.json") -Encoding UTF8

            $k6 = Get-Content -Path $k6JsonPath -Raw | ConvertFrom-Json
            $m = $k6.metrics

            $httpDur = $m.http_req_duration
            $evDur = $m.cara_event_http_ms
            $enfDur = $m.cara_enforce_http_ms
            $solvDur = $m.cara_solver_ms
            $storeDur = $m.cara_store_ms

            $dropped = 0
            if ($null -ne $m.PSObject.Properties["dropped_iterations"] -and $null -ne $m.dropped_iterations) {
                $dropped = [int]$m.dropped_iterations.count
            }

            $dReq = [int64]$post.requests_total - [int64]$pre.requests_total
            $dAuth = [int64]$post.authorizations_total - [int64]$pre.authorizations_total
            $dEv = [int64]$post.events_total - [int64]$pre.events_total
            $dEnf = [int64]$post.enforcements_total - [int64]$pre.enforcements_total
            $dEval = [int64]$post.evaluations_total - [int64]$pre.evaluations_total
            $dFb = [int64]$post.fallbacks_total - [int64]$pre.fallbacks_total
            $dCtxNs = [int64]$post.context_ns_sum - [int64]$pre.context_ns_sum
            $dSolvNs = [int64]$post.solver_ns_sum - [int64]$pre.solver_ns_sum
            $dStoreNs = [int64]$post.store_ns_sum - [int64]$pre.store_ns_sum
            $dCpuSec = [double]$post.cpu_seconds_total - [double]$pre.cpu_seconds_total

            $row = [PSCustomObject]@{
                stage                = $stage.Name
                target_rps           = $stage.RPS
                engine               = $eng
                run_order            = if ($engines[0] -eq $eng) { 1 } else { 2 }
                k6_exit              = $k6Exit
                achieved_iter_rps    = [math]::Round((Get-MetricStat $m.iterations "rate"), 2)
                iterations           = [int](Get-MetricStat $m.iterations "count")
                dropped_iterations   = $dropped
                http_reqs            = [int](Get-MetricStat $m.http_reqs "count")
                http_req_rps         = [math]::Round((Get-MetricStat $m.http_reqs "rate"), 2)
                http_err_rate        = [math]::Round((Get-MetricStat $m.http_req_failed "value"), 6)
                http_err_count       = [int](Get-MetricStat $m.http_req_failed "passes")
                http_p50_ms          = [math]::Round((Get-MetricStat $httpDur "med"), 3)
                http_p95_ms          = [math]::Round((Get-MetricStat $httpDur "p(95)"), 3)
                http_p99_ms          = [math]::Round((Get-MetricStat $httpDur "p(99)"), 3)
                http_max_ms          = [math]::Round((Get-MetricStat $httpDur "max"), 3)
                event_p50_ms         = [math]::Round((Get-MetricStat $evDur "med"), 3)
                event_p95_ms         = [math]::Round((Get-MetricStat $evDur "p(95)"), 3)
                event_p99_ms         = [math]::Round((Get-MetricStat $evDur "p(99)"), 3)
                enforce_p50_ms       = [math]::Round((Get-MetricStat $enfDur "med"), 3)
                enforce_p95_ms       = [math]::Round((Get-MetricStat $enfDur "p(95)"), 3)
                enforce_p99_ms       = [math]::Round((Get-MetricStat $enfDur "p(99)"), 3)
                k6_solver_avg_ms     = [math]::Round((Get-MetricStat $solvDur "avg"), 4)
                k6_solver_p95_ms     = [math]::Round((Get-MetricStat $solvDur "p(95)"), 4)
                k6_store_avg_ms      = [math]::Round((Get-MetricStat $storeDur "avg"), 4)
                srv_req_delta        = $dReq
                srv_auth_delta       = $dAuth
                srv_event_delta      = $dEv
                srv_enforce_delta    = $dEnf
                srv_evals_delta      = $dEval
                srv_fallbacks_delta  = $dFb
                srv_cpu_sec_delta    = [math]::Round($dCpuSec, 4)
                srv_ctx_ms_sum       = [math]::Round($dCtxNs / 1e6, 3)
                srv_solver_ms_sum    = [math]::Round($dSolvNs / 1e6, 3)
                srv_store_ms_sum     = [math]::Round($dStoreNs / 1e6, 3)
                heap_alloc_mb        = [math]::Round(([double]$post.heap_alloc_bytes) / 1MB, 2)
                sys_mb               = [math]::Round(([double]$post.sys_bytes) / 1MB, 2)
                active_sessions_post = [int]$post.active_sessions
            }
            $Rows.Add($row)
            Write-Host ("  -> achieved={0} it/s, dropped={1}, err={2:P2}, HTTP p50={3}ms p95={4}ms p99={5}ms, evals={6}, fallbacks={7}, CPU={8}s" -f `
                $row.achieved_iter_rps, $row.dropped_iterations, $row.http_err_rate, $row.http_p50_ms, $row.http_p95_ms, $row.http_p99_ms, $row.srv_evals_delta, $row.srv_fallbacks_delta, $row.srv_cpu_sec_delta)
        } finally {
            if ($proc -and -not $proc.HasExited) {
                Stop-Process -Id $proc.Id -Force
                $null = $proc.WaitForExit(3000)
            }
        }
    }
}

$CsvPath = Join-Path $OutDir "system_eval.csv"
$Rows | Export-Csv -Path $CsvPath -NoTypeInformation -Encoding UTF8

$MdLines = New-Object System.Collections.Generic.List[string]
$MdLines.Add("# CARA-ZTA System-Level Prototype Evaluation Summary (L1-L5)")
$MdLines.Add("")
$MdLines.Add("- Policy augmentation: ``extra-vars=$ExtraVars``, ``extra-cons=$ExtraCons`` (G4 scale, 257 total constraints)")
$MdLines.Add("- FallbackRatio (``P1_cara``): ``$FallbackRatio``")
$MdLines.Add("- Workload: ``k6 constant-arrival-rate``, ``EVENT_PROB=0.5``, warmup ``$WarmupDuration``, measurement ``$MeasureDuration``")
$MdLines.Add("- Single-machine validity boundary: ``k6.exe`` and ``authorization-server.exe`` ran on the same Windows host (``127.0.0.1``)")
$MdLines.Add("")
$MdLines.Add("## HTTP & Workload Summary")
$MdLines.Add("")
$MdLines.Add("| Stage | Target RPS | Engine | Order | Achieved it/s | Dropped | Err Rate | HTTP p50 (ms) | HTTP p95 (ms) | HTTP p99 (ms) | Event p95 (ms) | Enforce p95 (ms) |")
$MdLines.Add("| :--- | ---: | :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
foreach ($r in $Rows) {
    $errPct = "{0:P2}" -f $r.http_err_rate
    $MdLines.Add("| $($r.stage) | $($r.target_rps) | ``$($r.engine)`` | $($r.run_order) | $($r.achieved_iter_rps) | $($r.dropped_iterations) | $errPct | $($r.http_p50_ms) | $($r.http_p95_ms) | $($r.http_p99_ms) | $($r.event_p95_ms) | $($r.enforce_p95_ms) |")
}
$MdLines.Add("")
$MdLines.Add("## Server-Side Component Breakdown & Resource Usage (10s Measurement Window)")
$MdLines.Add("")
$MdLines.Add("| Stage | Engine | Auth | Events | Enforces | Evals | Fallbacks | Solver Sum (ms) | Context Sum (ms) | Store Sum (ms) | CPU Delta (s) | Heap (MB) | Sys (MB) |")
$MdLines.Add("| :--- | :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
foreach ($r in $Rows) {
    $MdLines.Add("| $($r.stage) | ``$($r.engine)`` | $($r.srv_auth_delta) | $($r.srv_event_delta) | $($r.srv_enforce_delta) | $($r.srv_evals_delta) | $($r.srv_fallbacks_delta) | $($r.srv_solver_ms_sum) | $($r.srv_ctx_ms_sum) | $($r.srv_store_ms_sum) | $($r.srv_cpu_sec_delta) | $($r.heap_alloc_mb) | $($r.sys_mb) |")
}

$MdPath = Join-Path $OutDir "system_eval_summary.md"
$MdLines | Set-Content -Path $MdPath -Encoding UTF8

Write-Host ""
Write-Host "Saved CSV: $CsvPath"
Write-Host "Saved Markdown: $MdPath"
