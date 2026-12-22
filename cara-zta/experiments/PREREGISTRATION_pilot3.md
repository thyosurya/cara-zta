# Preregistration — pilot 3 (S13: dependency density, RQ5/H5)

Written BEFORE running `cmd/bench -scenario s13 -reps 10`.

- Engines: B3_full, P1_closure, P1_budget. FallbackRatio = 0.5 (unchanged).
- Graphs: sizes G3 (50v/100c), G4 (100v/250c), G5 (250v/500c) x DepProb {0, 0.05, 0.10, 0.20, 0.40}; no hubs; arity<=3; hard fraction 0.4; seed 42.
- Workload: 500 batches/run, 5% of variables changed per batch; event seeds 1000+rep; engine order rotated.
- Repetitions: 10 (paired by rep with B3).
- Outcomes: paired ratio P1/B3 for evaluations and ns/update; fallback count; decision mismatches (must be 0).
- Analysis (`cmd/analyze`): per-config median paired ratio, min/max, percentile-bootstrap 95% CI of the median (2000 resamples, fixed seed), Cohen's dz on log-ratios. With n=10 runs per config, only descriptive/effect-size claims; no p-value claims.
- Hypothesis: P1 advantage shrinks (ratio -> 1 or above) as DepProb and size grow.
- Limitations stated in advance: single graph seed per cell (graph-structure variance not captured), one machine.
