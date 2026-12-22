#!/usr/bin/env python3
"""
Post-rerun validator & manuscript table formatter for fresh Azure results
(E5_azure + E4a_azure). Verifies completeness/zero-error invariants, updates
figures/fig8_e5_azure.png, and prints ready-to-sync Indonesian manuscript rows
for Table 13 (E5_azure) and Table 14 (E4a_azure).
"""

import csv
import json
import pathlib
import subprocess
import sys


REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
PROJ_ROOT = REPO_ROOT.parent
AZ_DIR = REPO_ROOT / "experiments" / "results" / "system_azure"


def fmt_id(val: float, decimals: int = 3) -> str:
    s = f"{val:,.{decimals}f}"
    return s.replace(",", "_").replace(".", ",").replace("_", ".")


def parse_stats_md(path: pathlib.Path) -> dict:
    out = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.startswith("|") or line.startswith("| Group ") or line.startswith("| :---"):
            continue
        p = [x.strip() for x in line.strip("|").split("|")]
        if len(p) < 10:
            continue
        out[(p[0], p[1])] = {
            "b_med": float(p[4].split()[0]),
            "b_iqr": p[4].split()[1].strip("[]") if len(p[4].split()) > 1 else "0",
            "p_med": float(p[6].split()[0]),
            "p_iqr": p[6].split()[1].strip("[]") if len(p[6].split()) > 1 else "0",
            "ratio": p[7].split()[0],
            "ci": p[7][p[7].find("["):] if "[" in p[7] else "",
            "wilcox_p": p[8].split()[0],
        }
    return out


def check_csv(path: pathlib.Path, expected_rows: int, is_revoke: bool = False) -> list[str]:
    errs = []
    if not path.exists():
        return [f"Missing {path}"]
    with path.open(encoding="utf-8-sig", newline="") as f:
        rows = list(csv.DictReader(f))
    if len(rows) != expected_rows:
        errs.append(f"{path.name}: expected {expected_rows} rows, got {len(rows)}")
    bad_exit = sum(1 for r in rows if str(r.get("k6_exit", "0")) not in ("0", ""))
    max_err = max((float(r.get("http_err_rate", 0) or 0) for r in rows), default=0.0)
    max_mem = max((float(r.get("cg_mem_peak_mb", 0) or 0) for r in rows), default=0.0)
    if bad_exit > 0:
        errs.append(f"{path.name}: {bad_exit} runs had non-zero k6_exit")
    if max_err > 0.0:
        errs.append(f"{path.name}: max http_err_rate={max_err:.6f} (>0)")
    if max_mem >= 512.0:
        errs.append(f"{path.name}: cg_mem_peak_mb reached {max_mem:.2f} MB (>=512 MB cap)")
    if is_revoke:
        for eng in ("B3_full", "P1_cara"):
            lk = sum(int(r["revoke_leaked"]) for r in rows if r["engine"] == eng)
            if lk != 0:
                errs.append(f"{path.name}: {eng} had {lk} leaked revocations (expected 0)")
        b1_blk = sum(int(r["revoke_blocked"]) for r in rows if r["engine"] == "B1_per10s")
        if b1_blk != 0:
            errs.append(f"{path.name}: B1_per10s unexpectedly blocked {b1_blk} requests")
    return errs


def main() -> int:
    errs = []
    errs.extend(check_csv(AZ_DIR / "e5_azure_stress_g5.csv", 100, is_revoke=False))
    errs.extend(check_csv(AZ_DIR / "e4a_azure_revoke.csv", 30, is_revoke=True))

    print("=== AZURE QUALITY GATE CHECK ===")
    if errs:
        for e in errs:
            print("  [FAIL]", e)
        return 1
    print("  [OK] E5_azure: 100 rows, 0 k6 errors, 0.00% HTTP errors, peakMem < 512 MB")
    print("  [OK] E4a_azure: 30 rows, 0 k6 errors, 0.00% HTTP errors, 0 leaks (B3/P1), 0 blocks (B1)")

    env_f = AZ_DIR / "environment_azure.json"
    if env_f.exists():
        env = json.loads(env_f.read_text(encoding="utf-8"))
        ping_txt = env.get("vnet_ping_30", "")
        rtt_line = next((ln.strip() for ln in ping_txt.splitlines() if ln.strip().startswith("rtt ")), "N/A")
        print(f"  [INFO] Region={env.get('region')}, Server={env.get('server_sku')}, Client={env.get('client_sku')}, {rtt_line}")

    # Regenerate all 8 publication figures (including dynamic fig8_e5_azure.png)
    gen_fig = REPO_ROOT / "experiments" / "scripts" / "generate_figures.py"
    res = subprocess.run([sys.executable, str(gen_fig)], cwd=str(PROJ_ROOT), capture_output=True, text=True)
    if res.returncode != 0:
        print("  [FAIL] generate_figures.py failed:", res.stderr)
        return 1
    print("  [OK]", res.stdout.strip())

    # Print formatted Indonesian rows for Manuscript Table 13 & Table 14
    e5 = parse_stats_md(AZ_DIR / "e5_azure_stats.md")
    print("\n=== TABEL 13 (E5_azure) READY-TO-SYNC ROWS ===")
    for st in ["S1_1000", "S2_2000", "S3_3500", "S4_5000", "S5_6500"]:
        it = e5[(st, "Achieved it/s")]
        dr = e5[(st, "Dropped iters")]
        p50 = e5[(st, "HTTP p50 (ms)")]
        p95 = e5[(st, "HTTP p95 (ms)")]
        enf = e5[(st, "Enforce p95 (ms)")]
        cpu = e5[(st, "Cgroup CPU (s)")]
        mem = e5[(st, "Cgroup Peak Mem (MB)")]
        it_col = f"{fmt_id(it['b_med'],2)} vs {fmt_id(it['p_med'],2)}"
        if st == "S5_6500":
            it_col = f"{fmt_id(it['b_med'],2)} vs **{fmt_id(it['p_med'],2)}** (`{it['ratio'].replace('.', ',')}`)"
        print(
            f"| `{st}` | {it_col} | {fmt_id(dr['b_med'],1)} vs {fmt_id(dr['p_med'],1)} | "
            f"{fmt_id(p50['b_med'],3)}/{fmt_id(p95['b_med'],3)} vs {fmt_id(p50['p_med'],3)}/{fmt_id(p95['p_med'],3)} | "
            f"{fmt_id(enf['b_med'],3)} vs {fmt_id(enf['p_med'],3)} (`{enf['ratio'].replace('.', ',')}`) | "
            f"{fmt_id(cpu['b_med'],3)} vs **{fmt_id(cpu['p_med'],3)}** (`{cpu['ratio'].replace('.', ',')}`) | "
            f"{fmt_id(mem['b_med'],2)} vs {fmt_id(mem['p_med'],2)} (`{mem['ratio'].replace('.', ',')}`) | "
            f"`{p95['wilcox_p'].replace('.', ',')} / {dr['wilcox_p'].replace('.', ',')} / {cpu['wilcox_p'].replace('.', ',')} / {mem['wilcox_p'].replace('.', ',')}` |"
        )

    e4 = parse_stats_md(AZ_DIR / "e4a_azure_stats.md")
    print("\n=== TABEL 14 (E4a_azure) KEY METRICS (B3 -> P1) ===")
    for met in ["Revoke Blocked", "Revoke Leaked", "Stale Conflict OK", "Revoke RT p95 (ms)", "Revoke RT p99 (ms)", "Evals", "Cgroup CPU (s)", "Cgroup Peak Mem (MB)"]:
        r = e4[("revoke_300rps", met)]
        print(f"  {met:22s}: B3={r['b_med']} [{r['b_iqr']}] | P1={r['p_med']} [{r['p_iqr']}] | ratio={r['ratio']} {r['ci']} | p={r['wilcox_p']}")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
