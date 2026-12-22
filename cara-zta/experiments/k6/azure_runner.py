#!/usr/bin/env python3
"""
Intra-VNet benchmark runner executed on the Azure k6-client VM.
Starts/stops isolated systemd cgroup v2 PDP scopes on the Azure server VM via
persistent SSH ControlMaster, executes Grafana k6 against the private VNet IP,
records kernel cpu.stat + memory.peak + PDP /metrics deltas, and writes pair CSVs.
"""

import argparse
import csv
import json
import os
import re
import resource
import shlex
import subprocess
import sys
import time
import urllib.request
from pathlib import Path


SSH_OPTS = [
    "-o", "BatchMode=yes",
    "-o", "StrictHostKeyChecking=no",
    "-o", "UserKnownHostsFile=/dev/null",
    "-o", "LogLevel=ERROR",
]


def ssh_cmd(host: str, key_path: str, ctrl_path: str, cmd: str, timeout: int = 30) -> str:
    full = [
        "ssh",
        *SSH_OPTS,
        "-o", f"ControlPath={ctrl_path}",
        "-i", key_path,
        host,
        cmd,
    ]
    res = subprocess.run(full, capture_output=True, text=True, timeout=timeout)
    if res.returncode != 0:
        raise RuntimeError(f"ssh failed ({res.returncode}) [{cmd}]: {res.stderr.strip()}")
    return res.stdout


def start_control_master(host: str, key_path: str, ctrl_path: str):
    cmd = [
        "ssh",
        *SSH_OPTS,
        "-M", "-N", "-f",
        "-o", "ControlPersist=3600",
        "-o", f"ControlPath={ctrl_path}",
        "-i", key_path,
        host,
    ]
    res = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    if res.returncode != 0:
        raise RuntimeError(f"ControlMaster failed: {res.stderr.strip()}")


def stop_control_master(host: str, key_path: str, ctrl_path: str):
    subprocess.run(
        ["ssh", *SSH_OPTS, "-O", "exit", "-o", f"ControlPath={ctrl_path}", "-i", key_path, host],
        capture_output=True,
        text=True,
    )


def parse_cpu_stat(raw: str) -> dict:
    out = {"usage_usec": 0, "nr_throttled": 0, "throttled_usec": 0}
    for line in raw.splitlines():
        parts = line.strip().split()
        if len(parts) >= 2 and parts[0] in out:
            out[parts[0]] = int(parts[1])
    return out


def http_get_json(url: str, timeout: float = 5.0) -> dict:
    with urllib.request.urlopen(url, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def metric_stat(m_obj: dict, prop: str) -> float:
    if not m_obj:
        return 0.0
    if "values" in m_obj and isinstance(m_obj["values"], dict):
        v = m_obj["values"].get(prop)
        return float(v) if v is not None else 0.0
    v = m_obj.get(prop)
    return float(v) if v is not None else 0.0


def metric_count(metrics: dict, name: str) -> int:
    m = metrics.get(name)
    if not m:
        return 0
    if "values" in m and isinstance(m["values"], dict):
        return int(m["values"].get("count") or 0)
    return int(m.get("count") or 0)


def metric_rate(metrics: dict, name: str) -> float:
    m = metrics.get(name)
    if not m:
        return 0.0
    if "values" in m and isinstance(m["values"], dict):
        return float(m["values"].get("value") or m["values"].get("rate") or 0.0)
    return float(m.get("value") or m.get("rate") or 0.0)


def run_k6(k6_bin: str, script_path: str, json_out: Path, log_out: Path, env_map: dict) -> tuple[int, dict]:
    cmd = [
        k6_bin, "run", "--quiet",
        "--summary-export", str(json_out),
        "--summary-trend-stats", "avg,min,med,max,p(90),p(95),p(99)",
    ]
    for k, v in env_map.items():
        cmd.extend(["-e", f"{k}={v}"])
    cmd.append(script_path)

    def _raise_nofile():
        soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
        target = min(65536, hard) if hard != resource.RLIM_INFINITY else 65536
        if soft < target:
            resource.setrlimit(resource.RLIMIT_NOFILE, (target, hard))

    with open(log_out, "w", encoding="utf-8") as lf:
        proc = subprocess.run(cmd, stdout=lf, stderr=subprocess.STDOUT, text=True, preexec_fn=_raise_nofile)
    if not json_out.exists():
        raise RuntimeError(f"k6 did not produce {json_out} (exit={proc.returncode}); see {log_out}")
    with open(json_out, "r", encoding="utf-8") as jf:
        return proc.returncode, json.load(jf)


def verify_server_cgroup(srv_ssh: str, key_path: str, ctrl_path: str, bin_path: str) -> dict:
    unit = "cara-verify-cg"
    out = ssh_cmd(
        srv_ssh, key_path, ctrl_path,
        f"sudo systemd-run --unit={unit} --collect -p CPUAccounting=yes -p MemoryAccounting=yes "
        f"-p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 "
        f"/bin/sh -c 'sleep 10' >/dev/null 2>&1; "
        f"cg=$(systemctl show {unit}.service -p ControlGroup --value); "
        f"echo CG=$cg; "
        f"echo CPU_MAX=$(cat /sys/fs/cgroup${{cg}}/cpu.max 2>/dev/null); "
        f"echo MEM_MAX=$(cat /sys/fs/cgroup${{cg}}/memory.max 2>/dev/null); "
        f"echo SWAP_MAX=$(cat /sys/fs/cgroup${{cg}}/memory.swap.max 2>/dev/null); "
        f"sudo systemctl stop {unit}.service 2>/dev/null || true",
    )
    info = {}
    for line in out.splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            info[k.strip()] = v.strip()
    if info.get("CPU_MAX") != "200000 100000" or info.get("MEM_MAX") != "536870912":
        raise RuntimeError(f"Unexpected cgroup v2 verification result: {info}")
    return info


def run_measured_pair(
    tag: str,
    port: int,
    srv_priv_ip: str,
    srv_ssh: str,
    key_path: str,
    ctrl_path: str,
    srv_bin: str,
    srv_args: list[str],
    k6_bin: str,
    load_js: str,
    raw_dir: Path,
    k6_env: dict,
    warmup_dur: str,
    measure_dur: str,
) -> dict:
    base_url = f"http://{srv_priv_ip}:{port}"
    k6_env = dict(k6_env)
    k6_env["BASE_URL"] = base_url
    unit = f"cara-{tag}-{port}"
    srv_out = f"/tmp/{tag}.out.log"
    srv_err = f"/tmp/{tag}.err.log"
    quoted_args = " ".join(shlex.quote(a) for a in ([srv_bin, "-addr", f"0.0.0.0:{port}"] + srv_args))

    start_cmd = (
        f"sudo systemd-run --unit={shlex.quote(unit)} --collect "
        f"-p CPUAccounting=yes -p MemoryAccounting=yes "
        f"-p CPUQuota=200% -p MemoryMax=512M -p MemorySwapMax=0 -p LimitNOFILE=65536 "
        f"-p StandardOutput=file:{shlex.quote(srv_out)} -p StandardError=file:{shlex.quote(srv_err)} "
        f"{quoted_args} >/dev/null"
    )
    ssh_cmd(srv_ssh, key_path, ctrl_path, start_cmd)

    try:
        ready = False
        for _ in range(60):
            try:
                h = http_get_json(f"{base_url}/healthz", timeout=1.5)
                if h.get("status") == "ok":
                    ready = True
                    break
            except Exception:
                time.sleep(0.1)
        if not ready:
            err_tail = ssh_cmd(srv_ssh, key_path, ctrl_path, f"tail -n 30 {shlex.quote(srv_err)} 2>/dev/null || true")
            raise RuntimeError(f"Server {tag} failed /healthz on {base_url}: {err_tail}")

        cg_rel = ssh_cmd(srv_ssh, key_path, ctrl_path, f"systemctl show {shlex.quote(unit)}.service -p ControlGroup --value").strip()
        if not cg_rel:
            raise RuntimeError(f"Missing ControlGroup for {unit}.service")
        cg_dir = f"/sys/fs/cgroup{cg_rel}"

        # Warm-up
        warm_env = dict(k6_env)
        warm_env["DURATION"] = warmup_dur
        run_k6(k6_bin, load_js, raw_dir / f"{tag}_warmup.json", raw_dir / f"{tag}_warmup.log", warm_env)

        time.sleep(0.25)
        pre = http_get_json(f"{base_url}/metrics", timeout=5.0)
        cg_pre_raw = ssh_cmd(srv_ssh, key_path, ctrl_path, f"cat {shlex.quote(cg_dir)}/cpu.stat")
        cg_pre = parse_cpu_stat(cg_pre_raw)
        (raw_dir / f"{tag}_metrics_pre.json").write_text(json.dumps(pre, indent=2), encoding="utf-8")

        # Measurement
        meas_env = dict(k6_env)
        meas_env["DURATION"] = measure_dur
        k6_exit, k6_json = run_k6(k6_bin, load_js, raw_dir / f"{tag}_k6.json", raw_dir / f"{tag}_k6.log", meas_env)

        post = http_get_json(f"{base_url}/metrics", timeout=5.0)
        cg_post_raw = ssh_cmd(
            srv_ssh, key_path, ctrl_path,
            f"cat {shlex.quote(cg_dir)}/cpu.stat && echo PEAK=$(cat {shlex.quote(cg_dir)}/memory.peak)",
        )
        cg_post = parse_cpu_stat(cg_post_raw)
        peak_m = re.search(r"PEAK=(\d+)", cg_post_raw)
        peak_bytes = int(peak_m.group(1)) if peak_m else 0
        (raw_dir / f"{tag}_metrics_post.json").write_text(json.dumps(post, indent=2), encoding="utf-8")

        return {
            "k6_exit": k6_exit,
            "k6": k6_json,
            "pre": pre,
            "post": post,
            "cg_usage_sec": round((cg_post["usage_usec"] - cg_pre["usage_usec"]) / 1e6, 4),
            "cg_nr_throttled": cg_post["nr_throttled"] - cg_pre["nr_throttled"],
            "cg_throttled_sec": round((cg_post["throttled_usec"] - cg_pre["throttled_usec"]) / 1e6, 4),
            "cg_mem_peak_mb": round(peak_bytes / (1024 * 1024), 2),
        }
    finally:
        try:
            ssh_cmd(
                srv_ssh, key_path, ctrl_path,
                f"sudo systemctl stop {shlex.quote(unit)}.service 2>/dev/null || true; "
                f"sudo systemctl reset-failed {shlex.quote(unit)}.service 2>/dev/null || true; "
                f"rm -f {shlex.quote(srv_out)} {shlex.quote(srv_err)}",
            )
        except Exception:
            pass


def build_standard_row(res: dict, meta: dict) -> dict:
    m = res["k6"].get("metrics", {})
    pre = res["pre"]
    post = res["post"]
    full_ev = metric_count(m, "cara_event_mode_full")
    inc_ev = metric_count(m, "cara_event_mode_inc")
    tot_mode = full_ev + inc_ev
    fb_rate = round(full_ev / float(tot_mode), 4) if tot_mode > 0 else 0.0

    row = dict(meta)
    row.update({
        "k6_exit": res["k6_exit"],
        "achieved_iter_rps": round(metric_stat(m.get("iterations"), "rate"), 2),
        "iterations": int(metric_stat(m.get("iterations"), "count")),
        "dropped_iterations": metric_count(m, "dropped_iterations"),
        "http_err_rate": round(metric_rate(m, "http_req_failed"), 6),
        "http_p50_ms": round(metric_stat(m.get("http_req_duration"), "med"), 3),
        "http_p95_ms": round(metric_stat(m.get("http_req_duration"), "p(95)"), 3),
        "http_p99_ms": round(metric_stat(m.get("http_req_duration"), "p(99)"), 3),
        "http_max_ms": round(metric_stat(m.get("http_req_duration"), "max"), 3),
        "event_p50_ms": round(metric_stat(m.get("cara_event_http_ms"), "med"), 3),
        "event_p95_ms": round(metric_stat(m.get("cara_event_http_ms"), "p(95)"), 3),
        "event_p99_ms": round(metric_stat(m.get("cara_event_http_ms"), "p(99)"), 3),
        "enforce_p95_ms": round(metric_stat(m.get("cara_enforce_http_ms"), "p(95)"), 3),
        "enforce_p99_ms": round(metric_stat(m.get("cara_enforce_http_ms"), "p(99)"), 3),
        "k6_full_events": full_ev,
        "k6_inc_events": inc_ev,
        "k6_fallback_rate": fb_rate,
        "srv_auth_delta": int(post["authorizations_total"]) - int(pre["authorizations_total"]),
        "srv_event_delta": int(post["events_total"]) - int(pre["events_total"]),
        "srv_enforce_delta": int(post["enforcements_total"]) - int(pre["enforcements_total"]),
        "srv_evals_delta": int(post["evaluations_total"]) - int(pre["evaluations_total"]),
        "srv_fallbacks_delta": int(post["fallbacks_total"]) - int(pre["fallbacks_total"]),
        "srv_invalid_delta": int(post["invalid_events_total"]) - int(pre["invalid_events_total"]),
        "srv_revokes_delta": int(post["revocations_total"]) - int(pre["revocations_total"]),
        "srv_solver_ms_sum": round((int(post["solver_ns_sum"]) - int(pre["solver_ns_sum"])) / 1e6, 3),
        "srv_store_ms_sum": round((int(post["store_ns_sum"]) - int(pre["store_ns_sum"])) / 1e6, 3),
        "srv_cpu_sec_delta": round(float(post["cpu_seconds_total"]) - float(pre["cpu_seconds_total"]), 4),
        "cg_usage_sec": res["cg_usage_sec"],
        "cg_nr_throttled": res["cg_nr_throttled"],
        "cg_throttled_sec": res["cg_throttled_sec"],
        "cg_mem_peak_mb": res["cg_mem_peak_mb"],
        "heap_alloc_mb": round(float(post["heap_alloc_bytes"]) / (1024 * 1024), 2),
        "sys_mb": round(float(post["sys_bytes"]) / (1024 * 1024), 2),
    })
    return row


def load_done_pairs(csv_path: Path, expected_engines: int) -> tuple[list[dict], set[str]]:
    if not csv_path.exists():
        return [], set()
    with open(csv_path, "r", encoding="utf-8", newline="") as f:
        existing = list(csv.DictReader(f))
    by_pair = {}
    for r in existing:
        pk = f"{r['stage']}|{r['rep']}"
        by_pair.setdefault(pk, []).append(r)
    clean_rows = []
    done = set()
    for r in existing:
        pk = f"{r['stage']}|{r['rep']}"
        engs = {x["engine"] for x in by_pair[pk]}
        if len(engs) >= expected_engines:
            clean_rows.append(r)
            done.add(pk)
    if clean_rows:
        with open(csv_path, "w", encoding="utf-8", newline="") as f:
            w = csv.DictWriter(f, fieldnames=list(clean_rows[0].keys()))
            w.writeheader()
            w.writerows(clean_rows)
    else:
        csv_path.unlink(missing_ok=True)
    return clean_rows, done


def append_rows(csv_path: Path, rows: list[dict]):
    exists = csv_path.exists()
    with open(csv_path, "a", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=list(rows[0].keys()))
        if not exists:
            w.writeheader()
        w.writerows(rows)


def collect_environment(
    out_dir: Path,
    srv_priv_ip: str,
    srv_ssh: str,
    key_path: str,
    ctrl_path: str,
    k6_bin: str,
    cg_verify: dict,
    server_sku: str,
    client_sku: str,
    region: str,
):
    srv_uname = ssh_cmd(srv_ssh, key_path, ctrl_path, "uname -a").strip()
    srv_cpu = ssh_cmd(srv_ssh, key_path, ctrl_path, "lscpu | grep -E 'Model name|CPU\\(s\\):|Architecture'").strip()
    srv_mem = ssh_cmd(srv_ssh, key_path, ctrl_path, "free -m | awk '/Mem:/{print $2}'").strip()
    cli_uname = subprocess.check_output(["uname", "-a"], text=True).strip()
    cli_cpu = subprocess.check_output(["bash", "-lc", "lscpu | grep -E 'Model name|CPU\\(s\\):|Architecture'"], text=True).strip()
    cli_mem = subprocess.check_output(["bash", "-lc", "free -m | awk '/Mem:/{print $2}'"], text=True).strip()
    k6_ver = subprocess.check_output([k6_bin, "version"], text=True).strip()
    ping_out = subprocess.check_output(["ping", "-c", "30", "-i", "0.05", srv_priv_ip], text=True).strip()

    env = {
        "region": region,
        "server_sku": server_sku,
        "client_sku": client_sku,
        "server_priv_ip": srv_priv_ip,
        "server_uname": srv_uname,
        "server_lscpu": srv_cpu,
        "server_mem_mb": int(srv_mem) if srv_mem.isdigit() else srv_mem,
        "server_cgroup_verified": cg_verify,
        "client_uname": cli_uname,
        "client_lscpu": cli_cpu,
        "client_mem_mb": int(cli_mem) if cli_mem.isdigit() else cli_mem,
        "k6_version": k6_ver,
        "vnet_ping_30": ping_out,
    }
    (out_dir / "environment_azure.json").write_text(json.dumps(env, indent=2), encoding="utf-8")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--suite", default="All", choices=["All", "E5_azure", "E4a_azure"])
    ap.add_argument("--srv-priv-ip", required=True)
    ap.add_argument("--srv-user", default="azureuser")
    ap.add_argument("--key", required=True)
    ap.add_argument("--srv-bin", default="/home/azureuser/cara-pdp")
    ap.add_argument("--k6-bin", default="/usr/local/bin/k6")
    ap.add_argument("--load-js", required=True)
    ap.add_argument("--out-dir", required=True)
    ap.add_argument("--base-port", type=int, default=18300)
    ap.add_argument("--e5-reps", type=int, default=10)
    ap.add_argument("--e4a-reps", type=int, default=10)
    ap.add_argument("--region", default="eastasia")
    ap.add_argument("--server-sku", default="Standard_D2s_v4")
    ap.add_argument("--client-sku", default="Standard_D4ds_v4")
    ap.add_argument("--resume", action="store_true")
    args = ap.parse_args()

    out_dir = Path(args.out_dir)
    raw_dir = out_dir / "raw"
    out_dir.mkdir(parents=True, exist_ok=True)
    raw_dir.mkdir(parents=True, exist_ok=True)

    srv_ssh = f"{args.srv_user}@{args.srv_priv_ip}"
    ctrl_path = os.path.expanduser("~/.ssh/cm-%r@%h:%p")
    port = args.base_port

    start_control_master(srv_ssh, args.key, ctrl_path)
    try:
        cg_verify = verify_server_cgroup(srv_ssh, args.key, ctrl_path, args.srv_bin)
        print("Cgroup v2 verified on server VM:", cg_verify, flush=True)
        collect_environment(
            out_dir, args.srv_priv_ip, srv_ssh, args.key, ctrl_path,
            args.k6_bin, cg_verify, args.server_sku, args.client_sku, args.region,
        )

        if args.suite in ("All", "E5_azure"):
            e5_csv = out_dir / "e5_azure_stress_g5.csv"
            done_pairs = set()
            if args.resume:
                rows_loaded, done_pairs = load_done_pairs(e5_csv, 2)
                if done_pairs:
                    print(f"[E5_azure Resume] {len(done_pairs)} pairs ({len(rows_loaded)} rows) already complete", flush=True)
            else:
                e5_csv.unlink(missing_ok=True)

            stress_levels = [
                ("S1_1000", 1000),
                ("S2_2000", 2000),
                ("S3_3500", 3500),
                ("S4_5000", 5000),
                ("S5_6500", 6500),
            ]
            for s_idx, (st_name, rps) in enumerate(stress_levels):
                for rep in range(args.e5_reps):
                    pk = f"{st_name}|{rep}"
                    if pk in done_pairs:
                        port += 2
                        continue
                    order = ["B3_full", "P1_cara"] if ((rep + s_idx) % 2 == 0) else ["P1_cara", "B3_full"]
                    pair_rows = []
                    for oi, eng in enumerate(order):
                        tag = f"e5az_{st_name}_r{rep}_{eng}"
                        srv_args = ["-engine", eng, "-fallback", "0.5", "-extra-vars", "250", "-extra-cons", "500"]
                        k6_env = {"TARGET_RPS": str(rps), "PRE_VUS": "512", "MAX_VUS": "2048", "EVENT_PROB": "0.5"}
                        res = run_measured_pair(
                            tag, port, args.srv_priv_ip, srv_ssh, args.key, ctrl_path,
                            args.srv_bin, srv_args, args.k6_bin, args.load_js, raw_dir,
                            k6_env, "3s", "8s",
                        )
                        port += 1
                        row = build_standard_row(res, {
                            "stage": st_name,
                            "target_rps": rps,
                            "engine": eng,
                            "rep": rep,
                            "run_order": oi + 1,
                        })
                        pair_rows.append(row)
                        print(
                            f"  [E5_az] {st_name} r{rep} {eng}: it/s={row['achieved_iter_rps']} "
                            f"drop={row['dropped_iterations']} p95={row['http_p95_ms']}ms "
                            f"enf_p95={row['enforce_p95_ms']}ms cgCPU={row['cg_usage_sec']}s "
                            f"throt={row['cg_nr_throttled']} peakMem={row['cg_mem_peak_mb']}MB",
                            flush=True,
                        )
                    append_rows(e5_csv, pair_rows)

        if args.suite in ("All", "E4a_azure"):
            e4a_csv = out_dir / "e4a_azure_revoke.csv"
            done_pairs = set()
            if args.resume:
                rows_loaded, done_pairs = load_done_pairs(e4a_csv, 3)
                if done_pairs:
                    print(f"[E4a_azure Resume] {len(done_pairs)} triplets ({len(rows_loaded)} rows) already complete", flush=True)
            else:
                e4a_csv.unlink(missing_ok=True)

            eng_list = ["B3_full", "P1_cara", "B1_per10s"]
            for rep in range(args.e4a_reps):
                pk = f"revoke_300rps|{rep}"
                if pk in done_pairs:
                    port += 3
                    continue
                rot = rep % len(eng_list)
                ordered_engs = [eng_list[(k + rot) % len(eng_list)] for k in range(len(eng_list))]
                triplet_rows = []
                for oi, eng in enumerate(ordered_engs):
                    tag = f"e4aaz_r{rep}_{eng}"
                    srv_args = ["-engine", eng, "-fallback", "0.5", "-extra-vars", "100", "-extra-cons", "250"]
                    k6_env = {"TARGET_RPS": "300", "PRE_VUS": "64", "MAX_VUS": "256", "MODE": "revoke"}
                    res = run_measured_pair(
                        tag, port, args.srv_priv_ip, srv_ssh, args.key, ctrl_path,
                        args.srv_bin, srv_args, args.k6_bin, args.load_js, raw_dir,
                        k6_env, "2s", "8s",
                    )
                    port += 1
                    m = res["k6"].get("metrics", {})
                    pre = res["pre"]
                    post = res["post"]
                    blk = metric_count(m, "cara_revoke_blocked")
                    leak = metric_count(m, "cara_revoke_leaked")
                    st_ok = metric_count(m, "cara_stale_conflict_ok")
                    st_miss = metric_count(m, "cara_stale_conflict_miss")
                    leak_rate = round(leak / float(blk + leak), 4) if (blk + leak) > 0 else 0.0
                    row = {
                        "stage": "revoke_300rps",
                        "engine": eng,
                        "rep": rep,
                        "run_order": oi + 1,
                        "k6_exit": res["k6_exit"],
                        "achieved_iter_rps": round(metric_stat(m.get("iterations"), "rate"), 2),
                        "dropped_iterations": metric_count(m, "dropped_iterations"),
                        "http_err_rate": round(metric_rate(m, "http_req_failed"), 6),
                        "revoke_blocked": blk,
                        "revoke_leaked": leak,
                        "leak_rate": leak_rate,
                        "stale_conflict_ok": st_ok,
                        "stale_conflict_miss": st_miss,
                        "revoke_rt_p50_ms": round(metric_stat(m.get("cara_revoke_rt_ms"), "med"), 3),
                        "revoke_rt_p95_ms": round(metric_stat(m.get("cara_revoke_rt_ms"), "p(95)"), 3),
                        "revoke_rt_p99_ms": round(metric_stat(m.get("cara_revoke_rt_ms"), "p(99)"), 3),
                        "srv_revokes_delta": int(post["revocations_total"]) - int(pre["revocations_total"]),
                        "srv_verconf_delta": int(post["version_conflicts_total"]) - int(pre["version_conflicts_total"]),
                        "srv_evals_delta": int(post["evaluations_total"]) - int(pre["evaluations_total"]),
                        "srv_cpu_sec_delta": round(float(post["cpu_seconds_total"]) - float(pre["cpu_seconds_total"]), 4),
                        "cg_usage_sec": res["cg_usage_sec"],
                        "cg_nr_throttled": res["cg_nr_throttled"],
                        "cg_throttled_sec": res["cg_throttled_sec"],
                        "cg_mem_peak_mb": res["cg_mem_peak_mb"],
                    }
                    triplet_rows.append(row)
                    print(
                        f"  [E4a_az] r{rep} {eng}: blocked={blk} leaked={leak} staleOk={st_ok} "
                        f"T_rev_p95={row['revoke_rt_p95_ms']}ms evals={row['srv_evals_delta']} cgCPU={row['cg_usage_sec']}s",
                        flush=True,
                    )
                append_rows(e4a_csv, triplet_rows)
    finally:
        stop_control_master(srv_ssh, args.key, ctrl_path)


if __name__ == "__main__":
    main()
