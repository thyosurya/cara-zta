# Preregistration — pilot 4 (S13 with independent graph instances)

Written BEFORE running `cmd/bench -scenario s13 -graphseeds 20 -reps 2 -n 150`.

- Same graphs/DepProb/size grid, engines, FallbackRatio (0.5) and workload (5% of variables per batch) as pilot 3, except:
  - 20 independent graph instances per cell (graph seed 42..61);
  - 2 repetitions per instance (event seeds 1000, 1001); 150 batches per run.
- Unit of analysis: graph instance (median of its 2 reps of the paired ratio P1/B3). n = 20 per cell.
- Reported: median ratio, percentile-bootstrap 95% CI of the median (2000 resamples), min..max, dz of log-ratios, fallbacks/run, mismatches (must be 0).
- Hypothesis (H5/RQ5): ratio P1/B3 increases (advantage shrinks) with DepProb and with size. Pilot 3 showed no monotone trend with one graph instance per cell; this run tests whether that was instance noise.
- Decision rule fixed in advance: a trend is "supported" only if the medians increase monotonically over DepProb in at least 2 of 3 sizes AND adjacent-level CIs are non-overlapping for at least half of the adjacent pairs; otherwise reported as "not supported".
- Limitations: synthetic graphs only, one machine, only the 5% change fraction.
