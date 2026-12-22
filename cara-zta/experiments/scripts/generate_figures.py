"""
Generate publication-grade 300 DPI figures for CARA-ZTA manuscript directly from
verified empirical CSV datasets (Checklist P1 #9).
"""

from pathlib import Path
import numpy as np
import pandas as pd
import matplotlib as mpl
import matplotlib.pyplot as plt
import matplotlib.patches as patches
from matplotlib.patches import FancyBboxPatch, FancyArrowPatch

ROOT = Path(__file__).resolve().parents[3]
RES_DIR = ROOT / "cara-zta" / "experiments" / "results"
EXT_DIR = RES_DIR / "system_extended"
AZ_DIR = RES_DIR / "system_azure"
OUT_DIR = ROOT / "figures"
OUT_DIR.mkdir(parents=True, exist_ok=True)

# Consistent academic publication styling aligned with pastel Scientific Color Palette
plt.rcParams.update({
    "font.family": "DejaVu Sans",
    "font.size": 9.5,
    "axes.titlesize": 10.5,
    "axes.titleweight": "bold",
    "axes.labelsize": 9.5,
    "axes.edgecolor": "#4A4A4A",
    "axes.linewidth": 0.9,
    "xtick.labelsize": 8.5,
    "ytick.labelsize": 8.5,
    "xtick.color": "#333333",
    "ytick.color": "#333333",
    "text.color": "#222222",
    "legend.fontsize": 8.2,
    "legend.edgecolor": "#D8DEE4",
    "legend.framealpha": 0.95,
    "axes.spines.top": False,
    "axes.spines.right": False,
    "axes.grid": True,
    "grid.color": "#D8DEE4",
    "grid.alpha": 0.55,
    "grid.linestyle": "--",
    "figure.facecolor": "white",
    "axes.facecolor": "white",
    "figure.dpi": 300,
    "savefig.dpi": 300,
    "savefig.bbox": "tight",
    "savefig.facecolor": "white",
})

# Scientific Color Palette (exact 5 pastel fills + hue-matched darker strokes & annotation text for print legibility)
PAL_YELLOW = "#F9EBA7"   # Group 1: RGB(249, 235, 167)
PAL_PEACH  = "#FBD6BE"   # Group 2: RGB(251, 214, 190)
PAL_ROSE   = "#F6C0CE"   # Group 3: RGB(246, 192, 206)
PAL_LAV    = "#CAC0E3"   # Group 4: RGB(202, 192, 227)
PAL_BLUE   = "#ABDAEC"   # Group 5: RGB(171, 218, 236)

# Harmonious darker line/border tones derived from the exact 5 palette hues
LINE_YELLOW = "#C4A53B"
LINE_PEACH  = "#D68858"
LINE_ROSE   = "#D46D8A"
LINE_LAV    = "#8877B8"
LINE_BLUE   = "#4E9EC2"

# High-contrast text/accent tones derived from the same 5 palette hues
TXT_YELLOW = "#7D6512"
TXT_PEACH  = "#9C552B"
TXT_ROSE   = "#9B3B58"
TXT_LAV    = "#59488A"
TXT_BLUE   = "#276A8A"

# Semantic role aliases across all figures
C_B3_FILL, C_B3, C_B3_TXT   = PAL_ROSE,  LINE_ROSE,  TXT_ROSE    # B3_full (Baseline)
C_P1_FILL, C_P1, C_P1_TXT   = PAL_BLUE,  LINE_BLUE,  TXT_BLUE    # P1_cara / P1_closure (Proposed)
C_BUD_FILL, C_BUD, C_BUD_TXT = PAL_LAV,  LINE_LAV,   TXT_LAV     # P1_budget / secondary series
C_ALT_FILL, C_ALT, C_ALT_TXT = PAL_PEACH, LINE_PEACH, TXT_PEACH  # Secondary / Enforce B3 / G5
C_YEL_FILL, C_YEL, C_YEL_TXT = PAL_YELLOW, LINE_YELLOW, TXT_YELLOW
C_GRAY = "#5A626A"
C_ERR  = "#444444"


def boot_median_ci(vals, seed=42, B=2000):
    arr = np.asarray(vals, dtype=float)
    med = np.median(arr)
    if len(arr) < 2:
        return med, med, med
    rng = np.random.default_rng(seed)
    idx = rng.integers(0, len(arr), size=(B, len(arr)))
    meds = np.median(arr[idx], axis=1)
    lo, hi = np.quantile(meds, [0.025, 0.975])
    return med, lo, hi


def fig1_architecture():
    fig, ax = plt.subplots(figsize=(12.6, 5.8))
    ax.set_xlim(0, 12.6)
    ax.set_ylim(0, 5.8)
    ax.axis("off")

    def box(x, y, w, h, title, sub="", fc="#F7F9FC", ec="#2B4C7E", lw=1.4, title_c="#112233"):
        p = FancyBboxPatch(
            (x, y), w, h,
            boxstyle="round,pad=0.07,rounding_size=0.14",
            facecolor=fc, edgecolor=ec, linewidth=lw, zorder=3
        )
        ax.add_patch(p)
        if sub:
            ax.text(x + w / 2, y + h * 0.66, title, ha="center", va="center",
                    fontsize=9.0, fontweight="bold", color=title_c, zorder=4)
            ax.text(x + w / 2, y + h * 0.30, sub, ha="center", va="center",
                    fontsize=7.3, color="#333333", zorder=4)
        else:
            ax.text(x + w / 2, y + h / 2, title, ha="center", va="center",
                    fontsize=9.0, fontweight="bold", color=title_c, zorder=4)

    def arrow(x1, y1, x2, y2, label="", lx=None, ly=None, col="#333333", rad=0.0):
        arr = FancyArrowPatch(
            (x1, y1), (x2, y2),
            connectionstyle=f"arc3,rad={rad}",
            arrowstyle="-|>,head_length=5.5,head_width=3.2",
            color=col, linewidth=1.35, zorder=2
        )
        ax.add_patch(arr)
        if label:
            tx = (x1 + x2) / 2 if lx is None else lx
            ty = (y1 + y2) / 2 if ly is None else ly
            ax.text(tx, ty, label, ha="center", va="center", fontsize=7.2,
                    color=col, fontweight="semibold",
                    bbox=dict(boxstyle="round,pad=0.14", fc="white", ec="none", alpha=0.92), zorder=5)

    # Outer grouping: CARA-ZTA PDP Engine Core
    core = FancyBboxPatch(
        (4.10, 1.42), 5.60, 3.82,
        boxstyle="round,pad=0.1,rounding_size=0.18",
        facecolor="#F2F9FC", edgecolor=LINE_BLUE, linewidth=1.6, linestyle="--", zorder=1
    )
    ax.add_patch(core)
    ax.text(6.90, 5.10, "CARA-ZTA Policy Decision Point (PDP)",
            ha="center", va="center", fontsize=9.8, fontweight="bold", color=TXT_BLUE, zorder=2)

    # Top-left: Telemetry / Trust Boundary
    box(0.25, 4.10, 2.60, 1.00, "Context Collectors",
        "IdP, EDR/MDM, Net, UEBA, Session", fc=PAL_YELLOW, ec=LINE_YELLOW, title_c="#3B2F06")
    box(0.25, 2.38, 2.60, 1.12, "secctx.Validator &\nConflictDetector",
        "Provenance, HMAC, Skew, Replay", fc=PAL_PEACH, ec=LINE_PEACH, title_c="#4D260F")

    # Reject bin
    box(0.25, 0.72, 2.60, 0.85, "Validator Reject / Ignore",
        "Snapshot V_c untouched (audit err)", fc=PAL_ROSE, ec=LINE_ROSE, lw=1.2, title_c="#5E1D31")

    # Inside PDP
    box(4.32, 3.80, 2.40, 0.98, "Context Snapshot (V_c)",
        "5 Statuses + TTL Expire", fc="#FFFFFF", ec=LINE_BLUE, title_c="#1A3B4C")
    box(7.15, 3.80, 2.35, 0.98, "dependency.Graph",
        "Direct(M) & Closure(M)", fc="#FFFFFF", ec=LINE_BLUE, title_c="#1A3B4C")
    box(4.32, 1.65, 2.40, 1.18, "csp.Model (DAG + Kleene)",
        "Topological Propagate\nor ClosureBound Fallback", fc=PAL_BLUE, ec=LINE_BLUE, title_c="#143647")
    box(7.15, 1.65, 2.35, 1.18, "authorization.Decide",
        "Hard C_H -> Soft Risk\n& Coverage", fc=PAL_LAV, ec=LINE_LAV, title_c="#2F234F")

    # Right side: Session, PEP, Microservices, Audit
    box(10.25, 3.55, 2.10, 1.18, "session.Controller",
        "Bound Decision (V_c, V_p)\n& Version Check", fc="#ECE8F7", ec=LINE_LAV, title_c="#2F234F")
    box(10.25, 1.65, 2.10, 1.18, "API Gateway & PEP",
        "POST /enforce (V_c, V_p)\n200 / 403 / 409 / 423", fc=PAL_YELLOW, ec=LINE_YELLOW, title_c="#3B2F06")
    box(10.25, 0.22, 2.10, 0.88, "Microservices / Audit",
        "Protected Backend + JSONL", fc="#F4F5F7", ec="#7A828A", title_c="#222222")
    box(5.00, 0.24, 3.50, 0.82, "Client / Workload Requests",
        "Carries (V_c, V_p) session decision token", fc="#FFFFFF", ec="#6B7280", title_c="#222222")

    # Arrows
    arrow(1.55, 4.10, 1.55, 3.50, "HMAC Signals", lx=2.22, ly=3.80, col="#4A4A4A")
    arrow(1.55, 2.38, 1.55, 1.57, "Fail Trust Check", col=TXT_ROSE, lx=2.28, ly=1.98)
    arrow(2.85, 3.05, 4.32, 4.25, "Validated o_i", lx=3.48, ly=3.88, col=TXT_BLUE)
    arrow(6.72, 4.29, 7.15, 4.29, "", col="#4A4A4A")
    arrow(8.25, 3.80, 5.95, 2.83, "<= FallbackRatio*|C|\n(Incremental)", lx=7.78, ly=3.34, col=TXT_BLUE)
    arrow(5.15, 3.80, 5.15, 2.83, "> FallbackRatio*|C|\n(Full Fallback)", lx=5.02, ly=3.34, col=TXT_PEACH)
    arrow(6.72, 2.24, 7.15, 2.24, "Tri[]", lx=6.935, ly=2.45, col="#4A4A4A")
    arrow(9.50, 2.40, 10.25, 4.05, "D(V_c, V_p)", lx=9.88, ly=3.55, col=TXT_LAV)
    arrow(11.30, 2.83, 11.30, 3.55, "Check V_c, V_p", lx=11.30, ly=3.19, col=TXT_LAV)
    arrow(11.30, 1.65, 11.30, 1.10, "200 OK / Log", lx=11.30, ly=1.37, col=TXT_BLUE)
    arrow(8.50, 0.66, 10.25, 2.10, "Request + (V_c, V_p)", lx=9.12, ly=1.08, col="#4A4A4A")

    ax.set_title("CARA-ZTA System Architecture, Trust Boundary, and Incremental Reevaluation Pipeline", pad=8)
    fig.savefig(OUT_DIR / "fig1_architecture.png")
    plt.close(fig)


def fig2_scaling_s11():
    df = pd.read_csv(RES_DIR / "pilot2_s11.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10.6, 4.2))

    # Panel A: Evaluations across Graph Scale G1-G5 at locality=0.05 (n=5)
    sub = df[df["locality"] == 0.05]
    graphs = ["G1", "G2", "G3", "G4", "G5"]
    labels = ["G1\n(10v/20c)", "G2\n(25v/50c)", "G3\n(50v/100c)", "G4\n(100v/250c)", "G5\n(250v/500c)"]
    x = np.arange(len(graphs))

    for eng, name, col, mfc, mk, ls in [
        ("B3_full", "B3_full (Full Reevaluation)", C_B3, C_B3_FILL, "s", "--"),
        ("P1_closure", "P1_closure (CARA-ZTA)", C_P1, C_P1_FILL, "o", "-"),
        ("P1_budget", "P1_budget (WorkBudget)", C_BUD, C_BUD_FILL, "^", ":"),
    ]:
        meds, los, his = [], [], []
        for g in graphs:
            vals = sub[(sub["graph"] == g) & (sub["engine"] == eng)]["evaluations"].values / 1000.0
            m, lo, hi = boot_median_ci(vals)
            meds.append(m)
            los.append(m - lo)
            his.append(hi - m)
        ax1.errorbar(x, meds, yerr=[los, his], label=name, color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linestyle=ls, linewidth=2.1, capsize=3.5, markersize=6.8)

    ax1.set_yscale("log")
    ax1.set_ylim(5.5, 1450)
    ax1.set_xticks(x)
    ax1.set_xticklabels(labels)
    ax1.set_ylabel("Total Constraint Evaluations (x1,000, log scale)")
    ax1.set_title("(a) Constraint Work vs Graph Scale (S11, locality=0.05, n=5)")
    ax1.legend(loc="upper left", frameon=True)
    ax1.annotate("-97.9% evals\n(G4: 0.021-0.025x)", xy=(3, 12.6), xytext=(1.55, 36.0),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=8, fontweight="bold", color=C_P1_TXT)

    # Panel B: Ratio Evals & Time at G4 and G5 across localities (P1_closure / B3_full)
    locs = sorted(df["locality"].unique())
    loc_x = np.arange(len(locs))
    for g, col, mfc, mk, label in [
        ("G4", C_P1, C_P1_FILL, "o", "G4 Evals Ratio (100v/250c)"),
        ("G5", C_ALT, C_ALT_FILL, "D", "G5 Evals Ratio (250v/500c, seed 42)"),
    ]:
        ratios_m, r_lo, r_hi = [], [], []
        for l in locs:
            b3 = df[(df["graph"] == g) & (df["locality"] == l) & (df["engine"] == "B3_full")].sort_values("rep")
            p1 = df[(df["graph"] == g) & (df["locality"] == l) & (df["engine"] == "P1_closure")].sort_values("rep")
            rat = p1["evaluations"].values / b3["evaluations"].values
            m, lo, hi = boot_median_ci(rat)
            ratios_m.append(m)
            r_lo.append(m - lo)
            r_hi.append(hi - m)
        ax2.errorbar(loc_x, ratios_m, yerr=[r_lo, r_hi], label=label, color=col,
                     marker=mk, markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linewidth=2.1, capsize=3.5, markersize=6.8)

    ax2.set_xticks(loc_x)
    ax2.set_xticklabels([str(l) for l in locs])
    ax2.set_xlabel("Update Locality Fraction")
    ax2.set_ylabel("Evaluation Ratio (P1_closure / B3_full)")
    ax2.set_ylim(0, 0.44)
    ax2.set_title("(b) Locality Effect & Hot-Hub Fallbacks (S11, n=5)")
    ax2.legend(loc="upper right", frameon=True)
    ax2.annotate("G5 loc=0.01 hot var\n(671.6/2000 fallbacks)", xy=(0, 0.336), xytext=(0.45, 0.305),
                 arrowprops=dict(arrowstyle="->", color=C_ALT_TXT), fontsize=8, color=C_ALT_TXT, fontweight="bold")

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig2_scaling_s11.png")
    plt.close(fig)


def fig3_crossover_s12():
    df = pd.read_csv(RES_DIR / "pilot2_s12.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10.5, 4.2))
    fracs_g4 = [0.01, 0.05, 0.10, 0.25, 0.50, 1.00]
    fracs_g5 = [0.01, 0.05, 0.10, 0.25, 0.50, 1.00]

    series = [
        ("G4h", "P1_closure", fracs_g4, C_P1, C_P1_FILL, "o", "-", "G4h P1_closure (100v/250c)"),
        ("G4h", "P1_budget", fracs_g4, C_BUD, C_BUD_FILL, "^", "--", "G4h P1_budget (WorkBudget)"),
        ("G5h", "P1_closure", fracs_g5, C_ALT, C_ALT_FILL, "s", "-.", "G5h P1_closure (250v/500c)"),
    ]

    for g, eng, fs, col, mfc, mk, ls, lbl in series:
        ev_m, ev_lo, ev_hi = [], [], []
        tm_m, tm_lo, tm_hi = [], [], []
        for f in fs:
            b3 = df[(df["graph"] == g) & (df["changed_fraction"] == f) & (df["engine"] == "B3_full")].sort_values("rep")
            p1 = df[(df["graph"] == g) & (df["changed_fraction"] == f) & (df["engine"] == eng)].sort_values("rep")
            er = p1["evaluations"].values / b3["evaluations"].values
            tr = p1["ns_per_update"].values / b3["ns_per_update"].values
            m, l, h = boot_median_ci(er)
            ev_m.append(m); ev_lo.append(m - l); ev_hi.append(h - m)
            mt, lt, ht = boot_median_ci(tr)
            tm_m.append(mt); tm_lo.append(mt - lt); tm_hi.append(ht - mt)
        ax1.errorbar(fs, ev_m, yerr=[ev_lo, ev_hi], label=lbl, color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linestyle=ls, linewidth=2.0, capsize=3, markersize=6.5)
        ax2.errorbar(fs, tm_m, yerr=[tm_lo, tm_hi], label=lbl, color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linestyle=ls, linewidth=2.0, capsize=3, markersize=6.5)

    ax1.axhline(1.0, color=C_B3, linestyle=":", linewidth=1.6, label="B3_full Baseline (1.0x)")
    ax1.axvline(0.25, color="#8A929A", linestyle="--", linewidth=1.1, alpha=0.75)
    ax1.set_xlabel("Simultaneous Changed Variable Fraction (changed_fraction)")
    ax1.set_ylabel("Evaluation Ratio vs B3_full (Median [95% CI])")
    ax1.set_title("(a) Constraint Evaluation Ratio (S12 Hub Graphs, n=5)")
    ax1.set_ylim(0, 1.68)
    ax1.annotate("WorkBudget penalty:\n1.500x evals", xy=(0.50, 1.50), xytext=(0.48, 1.18),
                 arrowprops=dict(arrowstyle="->", color=C_BUD_TXT), fontsize=8, color=C_BUD_TXT, fontweight="bold")
    ax1.legend(loc="lower right", frameon=True, fontsize=7.6)

    ax2.axhline(1.0, color=C_B3, linestyle=":", linewidth=1.6, label="B3_full Parity (1.0x)")
    ax2.axvline(0.25, color="#8A929A", linestyle="--", linewidth=1.1, alpha=0.75)
    ax2.set_xlabel("Simultaneous Changed Variable Fraction (changed_fraction)")
    ax2.set_ylabel("Wall-Clock Time Ratio vs B3_full (Median [95% CI])")
    ax2.set_title("(b) Runtime Crossover & WorkBudget Double-Work (n=5)")
    ax2.set_ylim(0, 2.65)
    ax2.annotate("Crossover >= 0.25\n(G4h P1_closure: 1.201x)", xy=(0.25, 1.201), xytext=(0.30, 0.55),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=8, color=C_P1_TXT, fontweight="bold")
    ax2.annotate("P1_budget: 2.330x time", xy=(1.0, 2.33), xytext=(0.54, 2.40),
                 arrowprops=dict(arrowstyle="->", color=C_BUD_TXT), fontsize=8, color=C_BUD_TXT, fontweight="bold")
    ax2.legend(loc="upper left", frameon=True, fontsize=7.6)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig3_crossover_s12.png")
    plt.close(fig)


def fig4_e2_stress():
    df = pd.read_csv(EXT_DIR / "e2_stress_g5.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10.8, 4.3))
    stages = ["S1_1000", "S2_2000", "S3_3500", "S4_5000", "S5_6500"]
    rps = [1000, 2000, 3500, 5000, 6500]

    # Panel A: Achieved Throughput (Median & 95% Boot CI)
    for eng, col, mfc, mk, lbl in [
        ("B3_full", C_B3, C_B3_FILL, "s", "B3_full Achieved (it/s)"),
        ("P1_cara", C_P1, C_P1_FILL, "o", "P1_cara Achieved (it/s)"),
    ]:
        meds, lo_e, hi_e = [], [], []
        for s in stages:
            vals = df[(df["stage"] == s) & (df["engine"] == eng)]["achieved_iter_rps"].values
            m, lo, hi = boot_median_ci(vals)
            meds.append(m); lo_e.append(m - lo); hi_e.append(hi - m)
        ax1.errorbar(rps, meds, yerr=[lo_e, hi_e], color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linewidth=2.1, capsize=4, markersize=6.8, label=lbl)

    ax1.plot(rps, rps, color=C_GRAY, linestyle=":", linewidth=1.3, label="Ideal Target RPS")
    ax1.set_xlabel("Target Arrival Rate (RPS)")
    ax1.set_ylabel("Achieved Throughput (iterations/s, Med & 95% CI)")
    ax1.set_ylim(700, 7000)
    ax1.set_title("(a) Bounded-CPU Throughput (G5, GOMAXPROCS=2, n=10)")
    ax1.annotate("5,000 RPS: P1=4,997 it/s\n(med 0 drop, p=0.0078)\nvs B3=4,687 it/s (1,401 drop)",
                 xy=(5000, 4997), xytext=(1250, 4350),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.4, color=C_P1_TXT, fontweight="bold")
    ax1.annotate("6,500 RPS (p=0.0020):\nP1 6,494 it/s (0.0 drop, 10/10)\nvs B3 6,119 it/s (1,825.5 drop)",
                 xy=(6500, 6119), xytext=(3750, 1250),
                 arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.4, color=C_B3_TXT, fontweight="bold")
    ax1.legend(loc="upper left", frameon=True, fontsize=7.8)

    # Panel B: HTTP p95 and Enforce p95 Latency (log scale, Median & 95% Boot CI)
    for eng, metric, col, mfc, mk, ls, lbl in [
        ("B3_full", "http_p95_ms", C_B3, C_B3_FILL, "s", "-", "B3_full HTTP p95 (ms)"),
        ("B3_full", "enforce_p95_ms", C_ALT, C_ALT_FILL, "D", "--", "B3_full Enforce p95 (ms)"),
        ("P1_cara", "http_p95_ms", C_P1, C_P1_FILL, "o", "-", "P1_cara HTTP p95 (ms)"),
        ("P1_cara", "enforce_p95_ms", C_BUD, C_BUD_FILL, "^", "--", "P1_cara Enforce p95 (ms)"),
    ]:
        meds, lo_err, hi_err = [], [], []
        for s in stages:
            vals = df[(df["stage"] == s) & (df["engine"] == eng)][metric].values
            m, lo, hi = boot_median_ci(vals)
            meds.append(m); lo_err.append(m - lo); hi_err.append(hi - m)
        ax2.errorbar(rps, meds, yerr=[lo_err, hi_err], color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linestyle=ls, linewidth=2.0, capsize=3.5, markersize=6.5, label=lbl)

    ax2.set_yscale("log")
    ax2.set_xlabel("Target Arrival Rate (RPS)")
    ax2.set_ylabel("p95 Latency (ms, log scale; Med & 95% CI)")
    ax2.set_title("(b) Tail-Latency Contagion on /enforce Read Path (n=10)")
    ax2.annotate("CPU Saturation Contagion (p=0.0039)\n5k Enforce p95: B3 128.82 vs P1 9.26 ms\n6.5k Enforce p95: B3 100.06 vs P1 17.60 ms",
                 xy=(5000, 128.82), xytext=(950, 46.0),
                 bbox=dict(boxstyle="round,pad=0.22", fc="white", ec="none", alpha=0.82),
                 arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.1, color=C_B3_TXT, fontweight="bold")
    ax2.legend(loc="lower right", frameon=True, fontsize=7.5)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig4_e2_stress.png")
    plt.close(fig)


def fig5_e3_fallback():
    df = pd.read_csv(EXT_DIR / "e3_broad_h5.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.6, 4.4))
    stages = [
        ("K000_net", "0\n(net)"),
        ("K001_attr", "1"),
        ("K002_attr", "2"),
        ("K005_attr", "5"),
        ("K008_attr", "8"),
        ("K010_attr", "10"),
        ("K040_attr", "40"),
        ("K065_attr", "65"),
        ("K066_attr", "66"),
        ("K120_attr", "120"),
        ("K200_attr", "200"),
        ("U002_unindexed", "U2*"),
    ]
    x = np.array([0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11.7])

    fb_p1, ev_m, ev_lo, ev_hi, sv_m, sv_lo, sv_hi = [], [], [], [], [], [], []
    for st, _ in stages:
        b3 = df[(df["stage"] == st) & (df["engine"] == "B3_full")].sort_values("rep")
        p1 = df[(df["stage"] == st) & (df["engine"] == "P1_cara")].sort_values("rep")
        fb_p1.append(p1["k6_fallback_rate"].mean())
        er = p1["evaluations" if "evaluations" in p1 else "srv_evals_delta"].values / b3["srv_evals_delta"].values
        sr = p1["srv_solver_ms_sum"].values / b3["srv_solver_ms_sum"].values
        m, lo, hi = boot_median_ci(er)
        ev_m.append(m); ev_lo.append(m - lo); ev_hi.append(hi - m)
        ms, ls_, hs = boot_median_ci(sr)
        sv_m.append(ms); sv_lo.append(ms - ls_); sv_hi.append(hs - ms)

    # Panel A: Fallback Rate & Threshold Isolation
    ax1.axvspan(0.6, 5.4, color=PAL_YELLOW, alpha=0.55, label="Fine sweep 1 <= K <= 10 (0 fallbacks)")
    ax1.axvline(7.5, color=C_ALT, linestyle="--", linewidth=1.5, label="ClosureBound cutoff (253 -> 256 > 253.5)")
    ax1.axvline(10.85, color=C_GRAY, linestyle=":", linewidth=1.1)
    ax1.plot(x[:11], fb_p1[:11], color=C_P1, marker="o", markerfacecolor=C_P1_FILL,
             markeredgecolor=C_P1, markeredgewidth=1.3, markersize=6.8, linewidth=2.2,
             label="P1_cara Fallback Rate (Indexed)")
    ax1.scatter([x[11]], [fb_p1[11]], facecolor=C_B3_FILL, edgecolor=C_B3_TXT, linewidth=1.5,
                marker="X", s=115, zorder=5, label="U002 (!Knows attr_1)")
    ax1.set_xticks(x)
    ax1.set_xticklabels([lbl for _, lbl in stages], fontsize=8.0)
    ax1.set_xlabel("Mutated Attribute Count (K; U2* = K=2 with unindexed attr_1)")
    ax1.set_ylabel("Fallback Rate to Full Solve (k6_fallback_rate)")
    ax1.set_ylim(-0.07, 1.32)
    ax1.set_title("(a) Fine Sweep & Two Fallback Triggers Isolated (E3, n=10)")
    ax1.annotate("K=0..65 (|Closure| <= 253):\n100% incremental (0.000 fallback)",
                 xy=(3.0, 0.0), xytext=(0.35, 0.22),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.4, color=C_P1_TXT, fontweight="bold")
    ax1.annotate("Exact K=65->66 step\n(|Closure|=256/507=0.505)",
                 xy=(8.0, 1.0), xytext=(8.2, 0.72),
                 arrowprops=dict(arrowstyle="->", color=C_ALT_TXT), fontsize=7.3, color=C_ALT_TXT, fontweight="bold")
    ax1.annotate("Alg. 2 L13:\nU2* falls back\n(!Knows attr_1)",
                 xy=(11.7, 1.0), xytext=(9.0, 0.30),
                 arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.2, color=C_B3_TXT, fontweight="bold")
    ax1.legend(loc="upper left", frameon=True, fontsize=6.9)

    # Panel B: Eval Ratio and Solver Sum Ratio (Median [95% CI])
    l1 = ax2.errorbar(x, ev_m, yerr=[ev_lo, ev_hi], color=C_P1, marker="o",
                      markerfacecolor=C_P1_FILL, markeredgecolor=C_P1, markeredgewidth=1.3, markersize=6.5,
                      linestyle="-", linewidth=2.1, capsize=3, label="Evals Ratio (P1 / B3, Med & 95% CI)")
    l2 = ax2.errorbar(x, sv_m, yerr=[sv_lo, sv_hi], color=C_BUD, marker="^",
                      markerfacecolor=C_BUD_FILL, markeredgecolor=C_BUD, markeredgewidth=1.3, markersize=6.8,
                      linestyle="--", linewidth=1.9, capsize=3, label="Solver Time Sum Ratio (P1 / B3)")
    ax2.axhline(1.0, color=C_B3, linestyle=":", linewidth=1.5, label="B3_full Parity (1.0x)")
    ax2.axvline(7.5, color=C_ALT, linestyle="--", linewidth=1.2, alpha=0.8)
    ax2.axvline(10.85, color=C_GRAY, linestyle=":", linewidth=1.1)
    ax2.set_xticks(x)
    ax2.set_xticklabels([lbl for _, lbl in stages], fontsize=8.0)
    ax2.set_xlabel("Mutated Attribute Count (K; U2* = K=2 with unindexed attr_1)")
    ax2.set_ylabel("Ratio vs B3_full (Median & 95% Boot CI)")
    ax2.set_ylim(0, 1.98)
    ax2.set_title("(b) Incremental Savings & Cutoff Convergence (500 RPS, n=10)")
    ax2.annotate("K=65: 0.526x evals,\n1.187x solver sum\n(heap propagation cost)",
                 xy=(7.0, 1.187), xytext=(1.4, 1.32),
                 arrowprops=dict(arrowstyle="->", color=C_BUD_TXT), fontsize=7.4, color=C_BUD_TXT, fontweight="bold")
    ax2.legend(loc="lower right", frameon=True, fontsize=7.4)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig5_e3_fallback.png")
    plt.close(fig)


def fig6_cpu_memory_tradeoff():
    e1 = pd.read_csv(EXT_DIR / "e1_multirep.csv")
    e4c = pd.read_csv(EXT_DIR / "e4c_soak_series.csv")

    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10.8, 4.3))
    stages = ["L1_100", "L3_500", "L5_1000"]
    x = np.arange(len(stages))
    w = 0.34

    # Panel A: E1 CPU Delta & Sys Memory trade-off (Medians & 95% Boot CI)
    cpu_b3, cpu_b3_lo, cpu_b3_hi = [], [], []
    cpu_p1, cpu_p1_lo, cpu_p1_hi = [], [], []
    sys_b3, sys_p1 = [], []
    for s in stages:
        mb, lb, hb = boot_median_ci(e1[(e1["stage"] == s) & (e1["engine"] == "B3_full")]["srv_cpu_sec_delta"].values)
        mp, lp, hp = boot_median_ci(e1[(e1["stage"] == s) & (e1["engine"] == "P1_cara")]["srv_cpu_sec_delta"].values)
        cpu_b3.append(mb); cpu_b3_lo.append(mb - lb); cpu_b3_hi.append(hb - mb)
        cpu_p1.append(mp); cpu_p1_lo.append(mp - lp); cpu_p1_hi.append(hp - mp)
        sys_b3.append(e1[(e1["stage"] == s) & (e1["engine"] == "B3_full")]["sys_mb"].median())
        sys_p1.append(e1[(e1["stage"] == s) & (e1["engine"] == "P1_cara")]["sys_mb"].median())

    b1 = ax1.bar(x - w/2, cpu_b3, width=w, yerr=[cpu_b3_lo, cpu_b3_hi], capsize=3,
                 color=C_B3_FILL, edgecolor=C_B3, linewidth=1.1, ecolor=C_ERR,
                 error_kw=dict(elinewidth=1.0), label="B3_full CPU (s)")
    b2 = ax1.bar(x + w/2, cpu_p1, width=w, yerr=[cpu_p1_lo, cpu_p1_hi], capsize=3,
                 color=C_P1_FILL, edgecolor=C_P1, linewidth=1.1, ecolor=C_ERR,
                 error_kw=dict(elinewidth=1.0), label="P1_cara CPU (s)")
    ax1_r = ax1.twinx()
    ax1_r.spines["top"].set_visible(False)
    l1 = ax1_r.plot(x, sys_b3, color=C_B3_TXT, marker="s", markerfacecolor=C_B3_FILL,
                    markeredgecolor=C_B3_TXT, markeredgewidth=1.3, markersize=6.2,
                    linestyle="--", linewidth=1.9, label="B3_full Sys Mem (MB)")
    l2 = ax1_r.plot(x, sys_p1, color=C_P1_TXT, marker="o", markerfacecolor=C_P1_FILL,
                    markeredgecolor=C_P1_TXT, markeredgewidth=1.3, markersize=6.2,
                    linestyle="-", linewidth=1.9, label="P1_cara Sys Mem (MB)")

    ax1.set_xticks(x)
    ax1.set_xticklabels(["L1 (100 RPS)", "L3 (500 RPS)", "L5 (1,000 RPS)"])
    ax1.set_ylabel("Server CPU Delta (s, Med & 95% CI)")
    ax1_r.set_ylabel("Go Runtime Sys Memory (MB, Med)")
    ax1.set_ylim(0, 9.8)
    ax1_r.set_ylim(0, 72)
    ax1.set_title("(a) CPU Savings vs Sys Memory Cost (E1, G4, n=6)")
    ax1.annotate("-28.8% CPU (paired med)\n(4.78 vs 6.73 s, p=0.0312)", xy=(2 + w/2, cpu_p1[2]), xytext=(1.38, 8.15),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.4, color=C_P1_TXT, fontweight="bold")
    ax1_r.annotate("+22.9% Sys Mem (paired med)\n(47.64 vs 38.89 MB)", xy=(2, sys_p1[2]), xytext=(0.45, 50.5),
                   arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.4, color=C_P1_TXT, fontweight="bold")

    h_bar, l_bar = ax1.get_legend_handles_labels()
    h_lin, l_lin = ax1_r.get_legend_handles_labels()
    ax1.legend(h_bar + h_lin, l_bar + l_lin, loc="upper left", frameon=True, fontsize=7.2)

    # Panel B: E4c 60s Sustained Load Series (Cumulative Evals & Sys/Heap Memory)
    b3_s = e4c[e4c["engine"] == "B3_full"].sort_values("t_sec")
    p1_s = e4c[e4c["engine"] == "P1_cara"].sort_values("t_sec")

    t_vals = b3_s["t_sec"].values
    l_ev1 = ax2.plot(t_vals, b3_s["evals_total"].values / 1e6, color=C_B3, marker="s",
                     markerfacecolor=C_B3_FILL, markeredgecolor=C_B3, markeredgewidth=1.3, markersize=6.4,
                     linewidth=2.1, label="B3_full Cum. Evals (M)")
    l_ev2 = ax2.plot(t_vals, p1_s["evals_total"].values / 1e6, color=C_P1, marker="o",
                     markerfacecolor=C_P1_FILL, markeredgecolor=C_P1, markeredgewidth=1.3, markersize=6.4,
                     linewidth=2.1, label="P1_cara Cum. Evals (M)")
    ax2.set_xlabel("Elapsed Time in 60s Sustained-Load Run (s)")
    ax2.set_ylabel("Cumulative Constraint Evaluations (Millions)")
    ax2.set_ylim(-0.5, 18.5)

    ax2_r = ax2.twinx()
    ax2_r.spines["top"].set_visible(False)
    l_m1 = ax2_r.plot(t_vals, b3_s["sys_mb"].values, color=C_ALT, linestyle=":", marker="^",
                      markerfacecolor=C_ALT_FILL, markeredgecolor=C_ALT, markeredgewidth=1.2, markersize=6.2,
                      linewidth=1.8, label="B3_full Sys (MB)")
    l_m2 = ax2_r.plot(t_vals, p1_s["sys_mb"].values, color=C_BUD, linestyle="--", marker="D",
                      markerfacecolor=C_BUD_FILL, markeredgecolor=C_BUD, markeredgewidth=1.2, markersize=5.8,
                      linewidth=1.8, label="P1_cara Sys (MB)")
    ax2_r.set_ylabel("Runtime Sys Memory Plateau (MB)")
    ax2_r.set_ylim(30, 88)
    ax2.set_title("(b) 60s Sustained-Load Trajectory (E4c, G5, 1,000 RPS)")

    ax2.annotate("Steady-state t=10..60s:\nP1 = 502 eval/s vs B3 = 253,693 eval/s\n(-98.96% total delta evals)",
                 xy=(40, 0.28), xytext=(23, 3.0),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.5, color=C_P1_TXT, fontweight="bold")

    lines2 = l_ev1 + l_ev2 + l_m1 + l_m2
    ax2.legend(lines2, [l.get_label() for l in lines2], loc="upper left", frameon=True, fontsize=7.2)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig6_cpu_memory_tradeoff.png")
    plt.close(fig)


def fig7_topologies_s14():
    df = pd.read_csv(RES_DIR / "s14_topologies.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.0, 4.3))
    topos = [
        ("T1_uniform", "T1 Uniform", C_P1, C_P1_FILL, "o", "-"),
        ("T2_zipf_hub", "T2 Zipf Hub (a=1.2)", C_B3, C_B3_FILL, "X", "--"),
        ("T3_multiparent_dag", "T3 Multi-Parent DAG", C_ALT, C_ALT_FILL, "s", "-."),
        ("T4_clustered", "T4 Clustered (10 mod)", C_BUD, C_BUD_FILL, "D", ":"),
    ]
    fracs = [0.01, 0.05, 0.25]
    x = np.arange(len(fracs))

    for topo, lbl, col, mfc, mk, ls in topos:
        ev_m, ev_lo, ev_hi = [], [], []
        tm_m, tm_lo, tm_hi = [], [], []
        for f in fracs:
            sub = df[(df["graph"] == topo) & (df["changed_fraction"] == f)]
            merged = pd.merge(
                sub[sub["engine"] == "B3_full"][["graph_seed", "rep", "evaluations", "ns_per_update"]],
                sub[sub["engine"] == "P1_closure"][["graph_seed", "rep", "evaluations", "ns_per_update"]],
                on=["graph_seed", "rep"], suffixes=("_b3", "_p1")
            )
            merged["er"] = merged["evaluations_p1"] / merged["evaluations_b3"]
            merged["tr"] = merged["ns_per_update_p1"] / merged["ns_per_update_b3"]
            by_seed = merged.groupby("graph_seed")[["er", "tr"]].median()
            er = by_seed["er"].values
            tr = by_seed["tr"].values
            me, le, he = boot_median_ci(er)
            mt, lt, ht = boot_median_ci(tr)
            ev_m.append(me); ev_lo.append(me - le); ev_hi.append(he - me)
            tm_m.append(mt); tm_lo.append(mt - lt); tm_hi.append(ht - mt)
        ax1.errorbar(x, ev_m, yerr=[ev_lo, ev_hi], label=lbl, color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3, markersize=6.8,
                     linestyle=ls, linewidth=2.1, capsize=3.5)
        ax2.errorbar(x, tm_m, yerr=[tm_lo, tm_hi], label=lbl, color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3, markersize=6.8,
                     linestyle=ls, linewidth=2.1, capsize=3.5)

    for ax in (ax1, ax2):
        ax.axhline(1.0, color=C_GRAY, linestyle=":", linewidth=1.3, label="B3_full Parity (1.0x)")
        ax.set_xticks(x)
        ax.set_xticklabels(["1% (0.01)", "5% (0.05)", "25% (0.25)"])
        ax.set_xlabel("Simultaneous Changed Variable Fraction")

    ax1.set_ylabel("Evaluation Ratio (P1_closure / B3_full, Med & 95% CI)")
    ax1.set_ylim(0, 1.15)
    ax1.set_title("(a) Constraint Work Across Policy Topologies (S14, n=10)")
    ax1.annotate("Zipf hub skew (0.778x @ 1%):\nsingle hub touches 257/500 cons",
                 xy=(0, 0.778), xytext=(0.25, 0.56),
                 arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.5, color=C_B3_TXT, fontweight="bold")
    ax1.legend(loc="lower right", frameon=True, fontsize=7.4)

    ax2.set_ylabel("Runtime Ratio (P1_closure / B3_full, Med & 95% CI)")
    ax2.set_ylim(0, 1.22)
    ax2.set_title("(b) Runtime Crossover & Graceful Zipf Parity (n=10)")
    ax2.annotate("T1/T3/T4 @ 1%:\n0.126x - 0.171x time",
                 xy=(0, 0.145), xytext=(0.12, 0.56),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.6, color=C_P1_TXT, fontweight="bold")
    ax2.legend(loc="lower right", frameon=True, fontsize=7.4)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig7_topologies_s14.png")
    plt.close(fig)


def fig8_e5_azure():
    df = pd.read_csv(AZ_DIR / "e5_azure_stress_g5.csv")
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.4, 4.4))
    stages = ["S1_1000", "S2_2000", "S3_3500", "S4_5000", "S5_6500"]
    rps = [1000, 2000, 3500, 5000, 6500]
    x = np.arange(len(stages))
    w = 0.34

    # Panel A: Azure Multi-VM Kernel Cgroup CPU & Peak Memory Reversal under Saturation (Medians & 95% Boot CI)
    cpu_b3, cpu_b3_lo, cpu_b3_hi = [], [], []
    cpu_p1, cpu_p1_lo, cpu_p1_hi = [], [], []
    mem_b3, mem_p1 = [], []
    for s in stages:
        mb, lb, hb = boot_median_ci(df[(df["stage"] == s) & (df["engine"] == "B3_full")]["cg_usage_sec"].values)
        mp, lp, hp = boot_median_ci(df[(df["stage"] == s) & (df["engine"] == "P1_cara")]["cg_usage_sec"].values)
        cpu_b3.append(mb); cpu_b3_lo.append(mb - lb); cpu_b3_hi.append(hb - mb)
        cpu_p1.append(mp); cpu_p1_lo.append(mp - lp); cpu_p1_hi.append(hp - mp)
        mem_b3.append(df[(df["stage"] == s) & (df["engine"] == "B3_full")]["cg_mem_peak_mb"].median())
        mem_p1.append(df[(df["stage"] == s) & (df["engine"] == "P1_cara")]["cg_mem_peak_mb"].median())

    # Paired median ratios at S1_1000 & S5_6500 directly from data (matches sysanalyze)
    s1_b3 = df[(df["stage"] == "S1_1000") & (df["engine"] == "B3_full")].set_index("rep")
    s1_p1 = df[(df["stage"] == "S1_1000") & (df["engine"] == "P1_cara")].set_index("rep")
    s5_b3 = df[(df["stage"] == "S5_6500") & (df["engine"] == "B3_full")].set_index("rep")
    s5_p1 = df[(df["stage"] == "S5_6500") & (df["engine"] == "P1_cara")].set_index("rep")
    cpu_red_pct = (1.0 - (s5_p1["cg_usage_sec"] / s5_b3["cg_usage_sec"]).median()) * 100.0
    s1_mem_pct = ((s1_p1["cg_mem_peak_mb"] / s1_b3["cg_mem_peak_mb"]).median() - 1.0) * 100.0
    s5_mem_ratio = (s5_p1["cg_mem_peak_mb"] / s5_b3["cg_mem_peak_mb"]).median()
    thr_gain_pct = ((s5_p1["achieved_iter_rps"] / s5_b3["achieved_iter_rps"]).median() - 1.0) * 100.0
    s5_b3_it = s5_b3["achieved_iter_rps"].median()
    s5_p1_it = s5_p1["achieved_iter_rps"].median()
    s5_b3_p95 = s5_b3["http_p95_ms"].median()
    s5_p1_p95 = s5_p1["http_p95_ms"].median()

    ax1.bar(x - w/2, cpu_b3, width=w, yerr=[cpu_b3_lo, cpu_b3_hi], capsize=3,
            color=C_B3_FILL, edgecolor=C_B3, linewidth=1.1, ecolor=C_ERR,
            error_kw=dict(elinewidth=1.0), label="B3_full Cgroup CPU (s)")
    ax1.bar(x + w/2, cpu_p1, width=w, yerr=[cpu_p1_lo, cpu_p1_hi], capsize=3,
            color=C_P1_FILL, edgecolor=C_P1, linewidth=1.1, ecolor=C_ERR,
            error_kw=dict(elinewidth=1.0), label="P1_cara Cgroup CPU (s)")
    ax1_r = ax1.twinx()
    ax1_r.spines["top"].set_visible(False)
    ax1_r.plot(x, mem_b3, color=C_B3_TXT, marker="s", markerfacecolor=C_B3_FILL,
               markeredgecolor=C_B3_TXT, markeredgewidth=1.3, markersize=6.2,
               linestyle="--", linewidth=1.9, label="B3 Peak Mem (MB)")
    ax1_r.plot(x, mem_p1, color=C_P1_TXT, marker="o", markerfacecolor=C_P1_FILL,
               markeredgecolor=C_P1_TXT, markeredgewidth=1.3, markersize=6.2,
               linestyle="-", linewidth=1.9, label="P1 Peak Mem (MB)")

    ax1.set_xticks(x)
    ax1.set_xticklabels(["1k", "2k", "3.5k", "5k", "6.5k"])
    ax1.set_xlabel("Target Arrival Rate (RPS, Azure D4ds_v4 -> D2s_v4)")
    ax1.set_ylabel("Linux Cgroup v2 CPU Usage (s, Med & 95% CI)")
    ax1_r.set_ylabel("Cgroup Peak Memory (MB, Med; Cap 512 MB)")
    ax1.set_ylim(0, 22.8)
    ax1_r.set_ylim(0, 340)
    ax1.set_title("(a) Cloud Kernel CPU & Peak Memory (E5_azure, n=10)")
    if s5_mem_ratio < 1.0:
        mem_txt = f"Saturation Mem Reversal:\nB3={mem_b3[4]:.1f} vs P1={mem_p1[4]:.1f} MB (-{(1.0 - s5_mem_ratio)*100:.1f}%)"
        mem_xy = (4, mem_b3[4])
    else:
        mem_txt = f"Mem Gap Shrinks @ 6.5k:\n+{s1_mem_pct:.1f}% (1k) -> +{(s5_mem_ratio - 1.0)*100:.1f}% (6.5k)"
        mem_xy = (4, mem_p1[4])
    ax1_r.annotate(mem_txt, xy=mem_xy, xytext=(1.30, 295),
                   arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.1, color=C_B3_TXT, fontweight="bold")
    ax1.annotate(f"-{cpu_red_pct:.1f}% Kernel CPU\n({cpu_p1[4]:.2f} vs {cpu_b3[4]:.2f} s, p=0.0020)",
                 xy=(4 + w/2, cpu_p1[4]), xytext=(1.45, 16.0),
                 arrowprops=dict(arrowstyle="->", color=C_P1_TXT), fontsize=7.2, color=C_P1_TXT, fontweight="bold")
    hb, lb = ax1.get_legend_handles_labels()
    hl, ll = ax1_r.get_legend_handles_labels()
    ax1.legend(hb + hl, lb + ll, loc="upper left", frameon=True, fontsize=6.7)

    # Panel B: Cross-VM Azure Latency Collapse Prevention & Throughput Gain
    for eng, metric, col, mfc, mk, ls, lbl in [
        ("B3_full", "http_p95_ms", C_B3, C_B3_FILL, "s", "-", "B3_full HTTP p95 (ms)"),
        ("B3_full", "enforce_p95_ms", C_ALT, C_ALT_FILL, "D", "--", "B3_full Enforce p95 (ms)"),
        ("P1_cara", "http_p95_ms", C_P1, C_P1_FILL, "o", "-", "P1_cara HTTP p95 (ms)"),
        ("P1_cara", "enforce_p95_ms", C_BUD, C_BUD_FILL, "^", "--", "P1_cara Enforce p95 (ms)"),
    ]:
        meds, lo_e, hi_e = [], [], []
        for s in stages:
            vals = df[(df["stage"] == s) & (df["engine"] == eng)][metric].values
            m, lo, hi = boot_median_ci(vals)
            meds.append(m); lo_e.append(m - lo); hi_e.append(hi - m)
        ax2.errorbar(rps, meds, yerr=[lo_e, hi_e], color=col, marker=mk,
                     markerfacecolor=mfc, markeredgecolor=col, markeredgewidth=1.3,
                     linestyle=ls, linewidth=2.0, capsize=3.5, markersize=6.5, label=lbl)

    ax2.set_yscale("log")
    ax2.set_ylim(0.4, 650.0)
    ax2.set_xlabel("Target Arrival Rate (RPS)")
    ax2.set_ylabel("p95 Latency (ms, log scale; Med & 95% CI)")
    ax2.set_title("(b) Cross-VM Azure Latency & Throughput Gain (n=10)")
    ax2.annotate(f"2-vCPU Cloud Saturation @ 6.5k:\nB3 p95={s5_b3_p95:.1f} ms, {s5_b3_it:,.0f} it/s\nP1 p95={s5_p1_p95:.1f} ms, {s5_p1_it:,.0f} it/s (+{thr_gain_pct:.1f}%)",
                 xy=(6500, s5_b3_p95), xytext=(1050, 120.0),
                 arrowprops=dict(arrowstyle="->", color=C_B3_TXT), fontsize=7.2, color=C_B3_TXT, fontweight="bold")
    ax2.legend(loc="lower right", frameon=True, fontsize=7.3)

    fig.tight_layout()
    fig.savefig(OUT_DIR / "fig8_e5_azure.png")
    plt.close(fig)


if __name__ == "__main__":
    fig1_architecture()
    fig2_scaling_s11()
    fig3_crossover_s12()
    fig4_e2_stress()
    fig5_e3_fallback()
    fig6_cpu_memory_tradeoff()
    fig7_topologies_s14()
    fig8_e5_azure()
    print("Generated 8 publication figures in", OUT_DIR)
