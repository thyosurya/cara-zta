# Preregistration — pilot 2 (S11 single-variable vs S12 multi-variable/hub)

Written BEFORE running `cmd/bench` with `-scenario s12`. Do not edit parameters after seeing results.

- Engines: `B3_full` (merged B2/B3), `P1_closure` (FallbackRule=ClosureBound), `P1_budget` (FallbackRule=WorkBudget).
- FallbackRatio = 0.5 for both P1 variants (unchanged from pilot 1; not tuned).
- Graphs: G1–G5 (S11, no hubs); G4h, G5h (S12; 3 hub variables, HubProb 0.15). Seed 42.
- S11: 2000 single-variable events per run, locality {1%,5%,25%,100%}.
- S12: 500 batches per run, fraction of variables changed per batch {1%,5%,10%,25%,50%,100%}.
- Repetitions: 5 per configuration, event seeds 1000+rep, engine order alternated.
- Primary outcomes: constraint evaluations, ns/event (or ns/batch), fallback count, decision mismatches vs B3 (must be 0).
- Hypothesis (H5): incremental advantage shrinks as the changed fraction grows; ClosureBound falls back more often than WorkBudget on hub graphs.
- Exclusions: none planned; all runs reported.
