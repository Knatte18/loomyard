# Token usage and time by role

Generated 2026-12-23 16:33 for model-bench-5-6, decision-rule-at-describe, session-prices-and-spans, board-skill-without-policy, tent-out-2-machine, tent-out-3-code-runs, tent-out-1-exits, tent-out-4-sessions, lym-long-lived-heap-cut, tent-out-5-rest, weaver-takes-added-cards, dobby-pass-wave-c21aa2-decisions, launcher-full-names, scribe-skill-switch, farm-window-says-nothing, session-windows-and-env, merge-in-landing-old-commit.
Machine sleep, read from the systemd journal, is left out of every time figure.
Not counted, no transcript reader: codex.

## Most expensive parts

| part | cost | share | per run |
|---|---|---|---|
| Darn writer | $103.86 | 42.8% | $6.11 |
| Code-Review reviewer | $49.75 | 20.5% | $2.93 |
| Code-Review fixer | $19.98 | 8.2% | $1.18 |
| Darn writer forks | $15.31 | 6.3% | $0.90 |
| Code-Review reviewer forks | $14.90 | 6.1% | $0.88 |
| Other conflict | $8.33 | 3.4% | $0.49 |
| Landing describe | $5.33 | 2.2% | $0.31 |
| Other describe-review | $5.22 | 2.1% | $0.31 |
| Code-Review fixer forks | $4.78 | 2.0% | $0.28 |
| Landing fixer | $4.52 | 1.9% | $0.27 |

## Cost per run

| run | recipe | Darn | Code-Review | Landing | Orch | Other | Total |
|---|---|---|---|---|---|---|---|
| model-bench-5-6 | darn | $6.59 | $0.00 | $0.00 | $0.00 | $0.44 | $7.03 |
| decision-rule-at-describe | darn | $2.65 | $3.28 | $0.69 | $0.00 | $0.26 | $6.88 |
| session-prices-and-spans | darn | $5.32 | $5.96 | $0.25 | $0.00 | $0.35 | $11.88 |
| board-skill-without-policy | darn | $2.20 | $4.03 | $0.40 | $0.00 | $0.66 | $7.29 |
| tent-out-2-machine | darn | $3.70 | $4.92 | $0.30 | $0.00 | $0.62 | $9.54 |
| tent-out-3-code-runs | darn | $9.74 | $7.45 | $0.41 | $0.00 | $1.43 | $19.04 |
| tent-out-1-exits | darn | $21.76 | $8.48 | $0.64 | $0.00 | $7.31 | $38.19 |
| tent-out-4-sessions | darn | $20.81 | $7.12 | $0.50 | $0.00 | $1.30 | $29.73 |
| lym-long-lived-heap-cut | darn | $5.16 | $6.97 | $0.29 | $0.00 | $1.22 | $13.65 |
| tent-out-5-rest | darn | $14.36 | $7.43 | $0.76 | $0.00 | $0.71 | $23.25 |
| weaver-takes-added-cards | darn | $2.04 | $4.38 | $0.25 | $0.00 | $0.17 | $6.84 |
| dobby-pass-wave-c21aa2-decisions | darn | $4.46 | $8.63 | $1.86 | $0.00 | $1.82 | $16.77 |
| launcher-full-names | darn | $2.10 | $3.20 | $0.16 | $0.00 | $0.41 | $5.87 |
| scribe-skill-switch | darn | $2.41 | $3.65 | $3.53 | $0.00 | $0.61 | $10.20 |
| farm-window-says-nothing | darn | $3.22 | $4.43 | $0.28 | $0.00 | $0.23 | $8.15 |
| session-windows-and-env | darn | $9.64 | $8.03 | $0.24 | $0.00 | $0.90 | $18.81 |
| merge-in-landing-old-commit | darn | $3.00 | $5.98 | $0.18 | $0.00 | $0.52 | $9.69 |
| average |  | $7.01 | $5.52 | $0.63 | $0.00 | $1.12 | $14.28 |

## Recipes

| recipe | runs | cost per run | span per run | landed runs | changed lines per run | cost per changed line |
|---|---|---|---|---|---|---|
| darn | 17 | $14.28 | 5h45m21s | 17 | 3275 | $0.004 |

A run's landed commit is the newest commit titled after the change description archived at its tag and committed within its span; its changed lines are the lines it added and deleted.

## All runs

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $119.17 | 49.1% | 3h50m31s | 3.9% | claude-opus-5-6: 490, claude-sonnet-5-6: 238, claude-opus-5-5: 144, claude-haiku-5-5: 2 |
| └ writer | $103.86 | 42.8% | 3h45m18s | 3.8% | claude-opus-5-6: 490, claude-opus-5-5: 144 |
| └ writer forks | $15.31 | 6.3% | 36m26s | 0.6% | claude-sonnet-5-6: 238, claude-haiku-5-5: 2 |
| **Code-Review** | $93.92 | 38.7% | 6h51m35s | 7.0% | claude-sonnet-5-6: 809, claude-opus-5-6: 393, claude-sonnet-5-5: 112, claude-opus-5-5: 70, <synthetic>: 5 |
| └ reviewer | $49.75 | 20.5% | 1h33m56s | 1.6% | claude-opus-5-6: 273, claude-opus-5-5: 59 |
| └ fixer | $19.98 | 8.2% | 5h1m43s | 5.1% | claude-sonnet-5-6: 465, claude-sonnet-5-5: 90, <synthetic>: 5 |
| └ reviewer forks | $14.90 | 6.1% | 16m8s | 0.3% | claude-opus-5-6: 120, claude-opus-5-5: 11 |
| └ fixer forks | $4.78 | 2.0% | 12m1s | 0.2% | claude-sonnet-5-6: 124, claude-sonnet-5-5: 11 |
| └ seed | $2.20 | 0.9% | 6m39s | 0.1% | claude-sonnet-5-6: 99, claude-sonnet-5-5: 6 |
| └ judge | $1.65 | 0.7% | 5m53s | 0.1% | claude-sonnet-5-6: 84, claude-sonnet-5-5: 5 |
| └ bouncer-verify | $0.67 | 0.3% | 2m23s | 0.0% | claude-sonnet-5-6: 37 |
| **Other** | $18.96 | 7.8% | 2h9m50s | 2.2% | claude-sonnet-5-6: 388, claude-opus-5-6: 103, claude-sonnet-5-5: 76, claude-opus-5-5: 11, <synthetic>: 1 |
| └ conflict | $8.33 | 3.4% | 25m18s | 0.4% | claude-opus-5-6: 87 |
| └ describe-review | $5.22 | 2.1% | 21m42s | 0.4% | claude-sonnet-5-6: 210 |
| └ gate-fixer | $4.08 | 1.7% | 1h20m25s | 1.4% | claude-sonnet-5-6: 178, claude-sonnet-5-5: 76, <synthetic>: 1 |
| └ arbiter | $1.34 | 0.6% | 2m25s | 0.0% | claude-opus-5-6: 16, claude-opus-5-5: 11 |
| **Landing** | $10.76 | 4.4% | 51m37s | 0.9% | claude-sonnet-5-6: 217, claude-opus-5-6: 84 |
| └ describe | $5.33 | 2.2% | 12m36s | 0.2% | claude-sonnet-5-6: 217 |
| └ fixer | $4.52 | 1.9% | 36m14s | 0.6% | claude-opus-5-6: 64 |
| └ fix-reviewer | $0.91 | 0.4% | 2m47s | 0.0% | claude-opus-5-6: 20 |
| **Orch**, $0.00 per run | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| └ unattributed | $0.00 | 0.0% |  |  |  |
| idle | | | 84h16m20s | 86.1% | |

Total cost $242.81; 9672 repeated transcript lines skipped.

Time is turn time: a session works from a user or assistant line until the line that ends its turn.
An interval into a line that starts a turn, or longer than the stall cap of 30m0s, is idle.
Idle is the time no session of the run is in a turn, which holds parent review, PR-Gate, gate-slot waits, a parked driver and Go-only work such as verify and push.
A segment's time is the union of its parts' working time, and time shares can sum past 100% where sessions overlap, a forks row overlapping its parent.
The union of working time plus idle is the span.
Every time figure leaves out machine sleep, 64h43m5s over these runs.

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 20 | 39h48m2s | 34h37m7s | 5h10m56s | 38.2% |
| Code-Burler-Fix | 18 | 51h54m59s | 46h52m15s | 5h2m44s | 37.2% |
| Code-Burler-Review | 18 | 1h36m32s | 2m36s | 1h33m56s | 11.5% |
| Finalize | 21 | 3h27m40s | 2h23m21s | 1h4m19s | 7.9% |
| Describe | 17 | 33m0s | 7m35s | 25m25s | 3.1% |
| Code-Bouncer | 38 | 21m48s | 4m29s | 17m19s | 2.1% |
| Drift-Await | 17 | 34s | 34s | 0s | 0.0% |
| Drift-Baseline | 17 | 42s | 42s | 0s | 0.0% |
| Drift-Expect | 17 | 32s | 32s | 0s | 0.0% |
| Drift-Recheck | 17 | 43s | 43s | 0s | 0.0% |
| Drift-Verify | 17 | 34s | 34s | 0s | 0.0% |
| PR-Review | 17 | 46s | 46s | 0s | 0.0% |
| Preflight | 17 | 4m18s | 4m18s | 0s | 0.0% |
| Record-Write | 17 | 49s | 49s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## Orchestrator

Orch sessions of the prime from 2026-12-20 10:09 to 2026-12-23 16:19, the span of the counted runs.

| part | sessions | messages | tokens | est. cost |
|---|---|---|---|---|
| session | 0 | 0 | 0.0M | $0.00 |
| forks | 0 | 0 | 0.0M | $0.00 |
| total | 0 | 0 | 0.0M | $0.00 |

| run | orch tokens | orch cost | run cost | orch share of run cost |
|---|---|---|---|---|
| model-bench-5-6 | 0.0M | $0.00 | $7.03 | 0.0% |
| decision-rule-at-describe | 0.0M | $0.00 | $6.88 | 0.0% |
| session-prices-and-spans | 0.0M | $0.00 | $11.88 | 0.0% |
| board-skill-without-policy | 0.0M | $0.00 | $7.29 | 0.0% |
| tent-out-2-machine | 0.0M | $0.00 | $9.54 | 0.0% |
| tent-out-3-code-runs | 0.0M | $0.00 | $19.04 | 0.0% |
| tent-out-1-exits | 0.0M | $0.00 | $38.19 | 0.0% |
| tent-out-4-sessions | 0.0M | $0.00 | $29.73 | 0.0% |
| lym-long-lived-heap-cut | 0.0M | $0.00 | $13.65 | 0.0% |
| tent-out-5-rest | 0.0M | $0.00 | $23.25 | 0.0% |
| weaver-takes-added-cards | 0.0M | $0.00 | $6.84 | 0.0% |
| dobby-pass-wave-c21aa2-decisions | 0.0M | $0.00 | $16.77 | 0.0% |
| launcher-full-names | 0.0M | $0.00 | $5.87 | 0.0% |
| scribe-skill-switch | 0.0M | $0.00 | $10.20 | 0.0% |
| farm-window-says-nothing | 0.0M | $0.00 | $8.15 | 0.0% |
| session-windows-and-env | 0.0M | $0.00 | $18.81 | 0.0% |
| merge-in-landing-old-commit | 0.0M | $0.00 | $9.69 | 0.0% |
| unattributed | 0.0M | $0.00 | | |

Attribution is an estimate: an orch sub-agent whose first prompt names exactly one counted run goes wholly to that run; every other orch message is split equally among the counted runs whose active window, first to last message, holds its timestamp, and one outside every window is unattributed.

## model-bench-5-6

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $6.59 | 93.7% | 30m39s | 57.9% | claude-opus-5-6: 47 |
| └ writer | $6.59 | 93.7% | 30m39s | 57.9% | claude-opus-5-6: 47 |
| **Other** | $0.44 | 6.3% | 12m8s | 22.9% | claude-sonnet-5-6: 40 |
| └ gate-fixer | $0.44 | 6.3% | 12m8s | 22.9% | claude-sonnet-5-6: 40 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 10m8s | 19.1% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 1 | 51m51s | 9m4s | 42m47s | 100.0% |
| Code-Bouncer | 1 | 3s | 3s | 0s | 0.0% |
| Describe | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Verify | 1 | 3s | 3s | 0s | 0.0% |
| Finalize | 1 | 25s | 25s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 16s | 16s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## decision-rule-at-describe

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $3.28 | 47.6% | 9m48s | 21.3% | claude-sonnet-5-6: 39, claude-opus-5-6: 20 |
| └ reviewer | $1.70 | 24.7% | 2m58s | 6.4% | claude-opus-5-6: 15 |
| └ fixer | $0.76 | 11.0% | 6m1s | 13.1% | claude-sonnet-5-6: 20 |
| └ reviewer forks | $0.40 | 5.9% | 32s | 1.1% | claude-opus-5-6: 5 |
| └ fixer forks | $0.18 | 2.7% | 29s | 1.0% | claude-sonnet-5-6: 6 |
| └ seed | $0.15 | 2.2% | 29s | 1.1% | claude-sonnet-5-6: 8 |
| └ judge | $0.08 | 1.2% | 19s | 0.7% | claude-sonnet-5-6: 5 |
| **Darn** | $2.65 | 38.5% | 2m44s | 5.9% | claude-opus-5-6: 18 |
| └ writer | $2.65 | 38.5% | 2m44s | 5.9% | claude-opus-5-6: 18 |
| **Landing** | $0.69 | 10.1% | 2m10s | 4.7% | claude-opus-5-6: 11, claude-sonnet-5-6: 10 |
| └ fixer | $0.54 | 7.9% | 1m42s | 3.7% | claude-opus-5-6: 11 |
| └ describe | $0.15 | 2.2% | 28s | 1.0% | claude-sonnet-5-6: 10 |
| **Other** | $0.26 | 3.8% | 2m11s | 4.7% | claude-sonnet-5-6: 18 |
| └ describe-review | $0.16 | 2.3% | 44s | 1.6% | claude-sonnet-5-6: 11 |
| └ gate-fixer | $0.11 | 1.6% | 1m26s | 3.1% | claude-sonnet-5-6: 7 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 29m28s | 63.9% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 6m48s | 47s | 6m1s | 36.2% |
| Darn-Write | 1 | 20m44s | 16m34s | 4m10s | 25.1% |
| Code-Burler-Review | 1 | 3m7s | 9s | 2m58s | 17.9% |
| Finalize | 1 | 12m43s | 11m1s | 1m42s | 10.2% |
| Describe | 1 | 1m7s | 10s | 57s | 5.7% |
| Code-Bouncer | 2 | 1m0s | 11s | 49s | 4.9% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Expect | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 16s | 16s | 0s | 0.0% |
| Record-Write | 1 | 4s | 4s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## session-prices-and-spans

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $5.96 | 50.2% | 25m7s | 46.5% | claude-sonnet-5-6: 65, claude-opus-5-6: 24 |
| └ reviewer | $2.44 | 20.5% | 4m25s | 8.2% | claude-opus-5-6: 15 |
| └ fixer | $1.73 | 14.6% | 19m29s | 36.1% | claude-sonnet-5-6: 35 |
| └ reviewer forks | $0.97 | 8.1% | 49s | 1.5% | claude-opus-5-6: 9 |
| └ fixer forks | $0.40 | 3.3% | 54s | 1.7% | claude-sonnet-5-6: 9 |
| └ bouncer-verify | $0.20 | 1.7% | 29s | 0.9% | claude-sonnet-5-6: 9 |
| └ seed | $0.13 | 1.1% | 24s | 0.8% | claude-sonnet-5-6: 7 |
| └ judge | $0.09 | 0.8% | 20s | 0.6% | claude-sonnet-5-6: 5 |
| **Darn** | $5.32 | 44.8% | 7m14s | 13.4% | claude-opus-5-6: 27, claude-haiku-5-5: 2 |
| └ writer | $5.32 | 44.8% | 7m14s | 13.4% | claude-opus-5-6: 27 |
| └ writer forks | $0.00 | 0.0% | 5s | 0.2% | claude-haiku-5-5: 2 |
| **Other** | $0.35 | 2.9% | 3m36s | 6.7% | claude-sonnet-5-6: 19 |
| └ describe-review | $0.24 | 2.0% | 1m3s | 1.9% | claude-sonnet-5-6: 11 |
| └ gate-fixer | $0.11 | 0.9% | 2m33s | 4.7% | claude-sonnet-5-6: 8 |
| **Landing** | $0.25 | 2.1% | 45s | 1.4% | claude-sonnet-5-6: 14 |
| └ describe | $0.25 | 2.1% | 45s | 1.4% | claude-sonnet-5-6: 14 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 17m49s | 33.0% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 20m21s | 52s | 19m29s | 53.8% |
| Darn-Write | 1 | 21m19s | 11m32s | 9m47s | 27.0% |
| Code-Burler-Review | 1 | 4m32s | 7s | 4m25s | 12.2% |
| Describe | 1 | 1m29s | 12s | 1m17s | 3.5% |
| Code-Bouncer | 2 | 1m31s | 18s | 1m13s | 3.4% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Expect | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 4m10s | 4m10s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 17s | 17s | 0s | 0.0% |
| Record-Write | 1 | 5s | 5s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## board-skill-without-policy

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $4.03 | 55.2% | 9m36s | 35.0% | claude-sonnet-5-6: 43, claude-opus-5-6: 21 |
| └ reviewer | $2.19 | 30.0% | 4m8s | 15.1% | claude-opus-5-6: 14 |
| └ reviewer forks | $0.69 | 9.5% | 1m0s | 3.7% | claude-opus-5-6: 7 |
| └ fixer | $0.67 | 9.2% | 4m42s | 17.2% | claude-sonnet-5-6: 22 |
| └ fixer forks | $0.25 | 3.4% | 42s | 2.5% | claude-sonnet-5-6: 9 |
| └ seed | $0.14 | 1.9% | 27s | 1.6% | claude-sonnet-5-6: 7 |
| └ judge | $0.09 | 1.2% | 19s | 1.2% | claude-sonnet-5-6: 5 |
| **Darn** | $2.20 | 30.2% | 4m21s | 15.9% | claude-opus-5-6: 14 |
| └ writer | $2.20 | 30.2% | 4m21s | 15.9% | claude-opus-5-6: 14 |
| **Other** | $0.66 | 9.0% | 4m47s | 17.5% | claude-sonnet-5-6: 30 |
| └ describe-review | $0.37 | 5.1% | 2m16s | 8.3% | claude-sonnet-5-6: 14 |
| └ gate-fixer | $0.28 | 3.9% | 2m31s | 9.2% | claude-sonnet-5-6: 16 |
| **Landing** | $0.40 | 5.5% | 1m17s | 4.7% | claude-sonnet-5-6: 16 |
| └ describe | $0.40 | 5.5% | 1m17s | 4.7% | claude-sonnet-5-6: 16 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 8m22s | 30.6% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 1 | 8m24s | 1m32s | 6m52s | 36.1% |
| Code-Burler-Fix | 1 | 5m27s | 45s | 4m42s | 24.7% |
| Code-Burler-Review | 1 | 4m13s | 5s | 4m8s | 21.7% |
| Describe | 1 | 2m48s | 15s | 2m33s | 13.4% |
| Code-Bouncer | 2 | 1m9s | 23s | 46s | 4.0% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 4m52s | 4m52s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 15s | 15s | 0s | 0.0% |
| Record-Write | 1 | 3s | 3s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## tent-out-2-machine

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $4.92 | 51.5% | 21m15s | 33.8% | claude-sonnet-5-6: 55, claude-opus-5-6: 24, <synthetic>: 1 |
| └ reviewer | $2.82 | 29.6% | 4m47s | 7.6% | claude-opus-5-6: 15 |
| └ reviewer forks | $0.88 | 9.2% | 40s | 1.0% | claude-opus-5-6: 9 |
| └ fixer | $0.65 | 6.8% | 15m9s | 24.1% | claude-sonnet-5-6: 33, <synthetic>: 1 |
| └ seed | $0.25 | 2.6% | 34s | 0.9% | claude-sonnet-5-6: 8 |
| └ fixer forks | $0.22 | 2.3% | 43s | 1.1% | claude-sonnet-5-6: 9 |
| └ judge | $0.09 | 1.0% | 20s | 0.5% | claude-sonnet-5-6: 5 |
| **Darn** | $3.70 | 38.8% | 7m32s | 12.0% | claude-opus-5-6: 20 |
| └ writer | $3.70 | 38.8% | 7m32s | 12.0% | claude-opus-5-6: 20 |
| **Other** | $0.62 | 6.5% | 8m19s | 13.2% | claude-sonnet-5-6: 33 |
| └ describe-review | $0.33 | 3.4% | 1m16s | 2.0% | claude-sonnet-5-6: 15 |
| └ gate-fixer | $0.29 | 3.1% | 7m3s | 11.2% | claude-sonnet-5-6: 18 |
| **Landing** | $0.30 | 3.2% | 42s | 1.1% | claude-sonnet-5-6: 12 |
| └ describe | $0.30 | 3.2% | 42s | 1.1% | claude-sonnet-5-6: 12 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 25m30s | 40.5% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 23m34s | 7m59s | 15m35s | 41.7% |
| Darn-Write | 1 | 25m29s | 10m54s | 14m35s | 39.0% |
| Code-Burler-Review | 1 | 5m2s | 15s | 4m47s | 12.8% |
| Describe | 1 | 1m42s | 9s | 1m33s | 4.1% |
| Code-Bouncer | 2 | 1m6s | 12s | 54s | 2.4% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Expect | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Recheck | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Verify | 1 | 3s | 3s | 0s | 0.0% |
| Finalize | 1 | 5m17s | 5m17s | 0s | 0.0% |
| PR-Review | 1 | 4s | 4s | 0s | 0.0% |
| Preflight | 1 | 22s | 22s | 0s | 0.0% |
| Record-Write | 1 | 3s | 3s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## tent-out-3-code-runs

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $9.74 | 51.2% | 16m41s | 23.8% | claude-opus-5-6: 28 |
| └ writer | $9.74 | 51.2% | 16m41s | 23.8% | claude-opus-5-6: 28 |
| **Code-Review** | $7.45 | 39.1% | 19m9s | 27.3% | claude-sonnet-5-6: 48, claude-opus-5-6: 33 |
| └ reviewer | $4.40 | 23.1% | 6m5s | 8.7% | claude-opus-5-6: 24 |
| └ fixer | $1.25 | 6.6% | 12m16s | 17.5% | claude-sonnet-5-6: 24 |
| └ reviewer forks | $1.15 | 6.1% | 1m40s | 2.4% | claude-opus-5-6: 9 |
| └ fixer forks | $0.41 | 2.2% | 41s | 1.0% | claude-sonnet-5-6: 11 |
| └ seed | $0.16 | 0.9% | 30s | 0.7% | claude-sonnet-5-6: 8 |
| └ judge | $0.07 | 0.4% | 19s | 0.4% | claude-sonnet-5-6: 5 |
| **Other** | $1.43 | 7.5% | 3m18s | 4.7% | claude-sonnet-5-6: 17, claude-opus-5-6: 13 |
| └ conflict | $0.81 | 4.3% | 1m49s | 2.6% | claude-opus-5-6: 13 |
| └ describe-review | $0.62 | 3.2% | 1m28s | 2.1% | claude-sonnet-5-6: 17 |
| **Landing** | $0.41 | 2.2% | 32s | 0.8% | claude-sonnet-5-6: 13 |
| └ describe | $0.41 | 2.2% | 32s | 0.8% | claude-sonnet-5-6: 13 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 30m52s | 44.0% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 1 | 21m0s | 4m19s | 16m41s | 42.4% |
| Code-Burler-Fix | 1 | 14m35s | 2m19s | 12m16s | 31.2% |
| Code-Burler-Review | 1 | 6m16s | 11s | 6m5s | 15.5% |
| Finalize | 3 | 24m51s | 23m2s | 1m49s | 4.6% |
| Describe | 1 | 1m50s | 11s | 1m39s | 4.2% |
| Code-Bouncer | 2 | 1m3s | 15s | 48s | 2.0% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Verify | 1 | 3s | 3s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 15s | 15s | 0s | 0.0% |
| Record-Write | 1 | 4s | 4s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## tent-out-1-exits

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $21.76 | 57.0% | 39m8s | 35.5% | claude-sonnet-5-6: 112, claude-opus-5-6: 89 |
| └ writer | $14.86 | 38.9% | 33m55s | 30.8% | claude-opus-5-6: 89 |
| └ writer forks | $6.90 | 18.1% | 9m6s | 8.3% | claude-sonnet-5-6: 112 |
| **Code-Review** | $8.48 | 22.2% | 15m6s | 13.7% | claude-sonnet-5-6: 55, claude-opus-5-6: 38 |
| └ reviewer | $5.42 | 14.2% | 8m19s | 7.6% | claude-opus-5-6: 25 |
| └ reviewer forks | $1.45 | 3.8% | 2m15s | 2.0% | claude-opus-5-6: 13 |
| └ fixer | $0.84 | 2.2% | 5m44s | 5.2% | claude-sonnet-5-6: 25 |
| └ fixer forks | $0.41 | 1.1% | 49s | 0.7% | claude-sonnet-5-6: 11 |
| └ seed | $0.18 | 0.5% | 30s | 0.5% | claude-sonnet-5-6: 8 |
| └ judge | $0.12 | 0.3% | 22s | 0.3% | claude-sonnet-5-6: 5 |
| └ bouncer-verify | $0.07 | 0.2% | 11s | 0.2% | claude-sonnet-5-6: 6 |
| **Other** | $7.31 | 19.1% | 27m6s | 24.6% | claude-opus-5-6: 46, claude-sonnet-5-6: 34 |
| └ conflict | $6.41 | 16.8% | 18m59s | 17.2% | claude-opus-5-6: 46 |
| └ describe-review | $0.49 | 1.3% | 2m11s | 2.0% | claude-sonnet-5-6: 13 |
| └ gate-fixer | $0.41 | 1.1% | 5m56s | 5.4% | claude-sonnet-5-6: 21 |
| **Landing** | $0.64 | 1.7% | 1m31s | 1.4% | claude-sonnet-5-6: 18 |
| └ describe | $0.64 | 1.7% | 1m31s | 1.4% | claude-sonnet-5-6: 18 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 28m17s | 25.7% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 2 | 1h2m47s | 17m43s | 45m4s | 55.1% |
| Finalize | 1 | 23m7s | 4m8s | 18m59s | 23.2% |
| Code-Burler-Review | 1 | 8m24s | 5s | 8m19s | 10.2% |
| Code-Burler-Fix | 1 | 11m6s | 5m22s | 5m44s | 7.0% |
| Describe | 1 | 2m51s | 11s | 2m40s | 3.3% |
| Code-Bouncer | 2 | 1m19s | 16s | 1m3s | 1.3% |
| Drift-Await | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Baseline | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Expect | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Recheck | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 15s | 15s | 0s | 0.0% |
| Record-Write | 1 | 3s | 3s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## tent-out-4-sessions

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $20.81 | 70.0% | 31m40s | 43.3% | claude-sonnet-5-6: 70, claude-opus-5-6: 69 |
| └ writer | $16.65 | 56.0% | 31m40s | 43.3% | claude-opus-5-6: 69 |
| └ writer forks | $4.16 | 14.0% | 14m41s | 20.1% | claude-sonnet-5-6: 70 |
| **Code-Review** | $7.12 | 23.9% | 13m23s | 18.3% | claude-sonnet-5-6: 47, claude-opus-5-6: 32 |
| └ reviewer | $4.73 | 15.9% | 7m34s | 10.3% | claude-opus-5-6: 23 |
| └ reviewer forks | $1.34 | 4.5% | 1m11s | 1.6% | claude-opus-5-6: 9 |
| └ fixer | $0.64 | 2.2% | 5m1s | 6.9% | claude-sonnet-5-6: 26 |
| └ fixer forks | $0.19 | 0.6% | 38s | 0.9% | claude-sonnet-5-6: 8 |
| └ seed | $0.13 | 0.4% | 27s | 0.6% | claude-sonnet-5-6: 8 |
| └ judge | $0.09 | 0.3% | 21s | 0.5% | claude-sonnet-5-6: 5 |
| **Other** | $1.30 | 4.4% | 6m32s | 8.9% | claude-sonnet-5-6: 34, claude-opus-5-6: 8 |
| └ arbiter | $0.51 | 1.7% | 52s | 1.2% | claude-opus-5-6: 8 |
| └ describe-review | $0.48 | 1.6% | 2m2s | 2.8% | claude-sonnet-5-6: 19 |
| └ gate-fixer | $0.31 | 1.0% | 3m39s | 5.0% | claude-sonnet-5-6: 15 |
| **Landing** | $0.50 | 1.7% | 57s | 1.3% | claude-sonnet-5-6: 16 |
| └ describe | $0.50 | 1.7% | 57s | 1.3% | claude-sonnet-5-6: 16 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 21m18s | 29.1% | |

Machine sleep left out of the span: 36m1s.

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 1 | 41m53s | 6m34s | 35m19s | 68.1% |
| Code-Burler-Review | 1 | 7m40s | 6s | 7m34s | 14.6% |
| Code-Burler-Fix | 1 | 10m8s | 5m7s | 5m1s | 9.7% |
| Describe | 1 | 2m28s | 9s | 2m19s | 4.5% |
| Code-Bouncer | 3 | 1m56s | 16s | 1m40s | 3.2% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 1s | 1s | 0s | 0.0% |
| Finalize | 1 | 8m37s | 8m37s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 16s | 16s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## lym-long-lived-heap-cut

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $6.97 | 51.1% | 25m38s | 1.2% | claude-sonnet-5-6: 76, claude-opus-5-6: 20 |
| └ fixer | $3.24 | 23.7% | 20m13s | 0.9% | claude-sonnet-5-6: 51 |
| └ reviewer | $2.24 | 16.4% | 4m18s | 0.2% | claude-opus-5-6: 13 |
| └ reviewer forks | $0.69 | 5.0% | 37s | 0.0% | claude-opus-5-6: 7 |
| └ fixer forks | $0.45 | 3.3% | 57s | 0.0% | claude-sonnet-5-6: 8 |
| └ bouncer-verify | $0.15 | 1.1% | 23s | 0.0% | claude-sonnet-5-6: 7 |
| └ judge | $0.11 | 0.8% | 20s | 0.0% | claude-sonnet-5-6: 5 |
| └ seed | $0.10 | 0.7% | 24s | 0.0% | claude-sonnet-5-6: 5 |
| **Darn** | $5.16 | 37.8% | 16m13s | 0.7% | claude-opus-5-5: 86 |
| └ writer | $5.16 | 37.8% | 16m13s | 0.7% | claude-opus-5-5: 86 |
| **Other** | $1.22 | 8.9% | 15m27s | 0.7% | claude-sonnet-5-5: 44, claude-sonnet-5-6: 18, claude-opus-5-6: 9, <synthetic>: 1 |
| └ gate-fixer | $0.75 | 5.5% | 13m5s | 0.6% | claude-sonnet-5-5: 44, claude-sonnet-5-6: 6, <synthetic>: 1 |
| └ describe-review | $0.24 | 1.8% | 1m29s | 0.1% | claude-sonnet-5-6: 12 |
| └ conflict | $0.23 | 1.7% | 53s | 0.0% | claude-opus-5-6: 9 |
| **Landing** | $0.29 | 2.1% | 1m0s | 0.0% | claude-sonnet-5-6: 12 |
| └ describe | $0.29 | 2.1% | 1m0s | 0.0% | claude-sonnet-5-6: 12 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 35h8m22s | 97.3% | |

Machine sleep left out of the span: 32h3m32s.

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 2 | 32h47m35s | 32h18m17s | 29m18s | 50.9% |
| Code-Burler-Fix | 1 | 2h58m1s | 2h37m48s | 20m13s | 35.1% |
| Code-Burler-Review | 1 | 4m24s | 6s | 4m18s | 7.5% |
| Describe | 1 | 6m47s | 4m59s | 1m48s | 3.1% |
| Code-Bouncer | 2 | 1m21s | 14s | 1m7s | 1.9% |
| Finalize | 1 | 7m24s | 6m31s | 53s | 1.5% |
| Drift-Await | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 1s | 1s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 14s | 14s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## tent-out-5-rest

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $14.36 | 61.8% | 19m1s | 33.9% | claude-sonnet-5-6: 56, claude-opus-5-6: 42 |
| └ writer | $10.12 | 43.5% | 19m1s | 33.9% | claude-opus-5-6: 42 |
| └ writer forks | $4.24 | 18.3% | 12m34s | 22.4% | claude-sonnet-5-6: 56 |
| **Code-Review** | $7.43 | 31.9% | 14m40s | 26.1% | claude-sonnet-5-6: 41, claude-opus-5-6: 30 |
| └ reviewer | $4.34 | 18.7% | 6m50s | 12.2% | claude-opus-5-6: 20 |
| └ reviewer forks | $1.61 | 6.9% | 56s | 1.7% | claude-opus-5-6: 10 |
| └ fixer | $1.01 | 4.3% | 7m10s | 12.8% | claude-sonnet-5-6: 25 |
| └ fixer forks | $0.25 | 1.1% | 35s | 1.0% | claude-sonnet-5-6: 6 |
| └ judge | $0.11 | 0.5% | 20s | 0.6% | claude-sonnet-5-6: 5 |
| └ seed | $0.10 | 0.4% | 20s | 0.6% | claude-sonnet-5-6: 5 |
| **Landing** | $0.76 | 3.3% | 1m16s | 2.3% | claude-sonnet-5-6: 20 |
| └ describe | $0.76 | 3.3% | 1m16s | 2.3% | claude-sonnet-5-6: 20 |
| **Other** | $0.71 | 3.0% | 2m4s | 3.7% | claude-sonnet-5-6: 15 |
| └ describe-review | $0.71 | 3.0% | 2m4s | 3.7% | claude-sonnet-5-6: 15 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 20m0s | 35.7% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Darn-Write | 1 | 25m2s | 6m1s | 19m1s | 52.7% |
| Code-Burler-Fix | 1 | 14m23s | 7m13s | 7m10s | 19.8% |
| Code-Burler-Review | 1 | 6m57s | 7s | 6m50s | 19.0% |
| Describe | 1 | 2m32s | 8s | 2m24s | 6.7% |
| Code-Bouncer | 2 | 52s | 12s | 40s | 1.8% |
| Drift-Await | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Recheck | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 5m44s | 5m44s | 0s | 0.0% |
| PR-Review | 1 | 5s | 5s | 0s | 0.0% |
| Preflight | 1 | 16s | 16s | 0s | 0.0% |
| Record-Write | 1 | 4s | 4s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## weaver-takes-added-cards

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $4.38 | 64.0% | 23m16s | 57.3% | claude-sonnet-5-6: 45, claude-opus-5-6: 21 |
| └ reviewer | $2.18 | 31.8% | 3m47s | 9.3% | claude-opus-5-6: 15 |
| └ fixer | $1.07 | 15.6% | 18m49s | 46.3% | claude-sonnet-5-6: 29 |
| └ reviewer forks | $0.71 | 10.4% | 47s | 1.9% | claude-opus-5-6: 6 |
| └ fixer forks | $0.25 | 3.6% | 37s | 1.5% | claude-sonnet-5-6: 6 |
| └ seed | $0.09 | 1.3% | 22s | 0.9% | claude-sonnet-5-6: 5 |
| └ judge | $0.08 | 1.2% | 19s | 0.8% | claude-sonnet-5-6: 5 |
| **Darn** | $2.04 | 29.8% | 3m35s | 8.8% | claude-opus-5-6: 14 |
| └ writer | $2.04 | 29.8% | 3m35s | 8.8% | claude-opus-5-6: 14 |
| **Landing** | $0.25 | 3.7% | 45s | 1.9% | claude-sonnet-5-6: 15 |
| └ describe | $0.25 | 3.7% | 45s | 1.9% | claude-sonnet-5-6: 15 |
| **Other** | $0.17 | 2.5% | 1m8s | 2.8% | claude-sonnet-5-6: 10 |
| └ describe-review | $0.17 | 2.5% | 1m8s | 2.8% | claude-sonnet-5-6: 10 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 12m27s | 30.6% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 22m20s | 3m31s | 18m49s | 66.8% |
| Code-Burler-Review | 1 | 3m56s | 9s | 3m47s | 13.4% |
| Darn-Write | 1 | 5m46s | 2m11s | 3m35s | 12.7% |
| Describe | 1 | 1m29s | 10s | 1m19s | 4.7% |
| Code-Bouncer | 2 | 52s | 12s | 40s | 2.4% |
| Drift-Await | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 5s | 5s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 5m42s | 5m42s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 14s | 14s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## dobby-pass-wave-c21aa2-decisions

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $8.63 | 51.5% | 1h4m3s | 2.3% | claude-sonnet-5-5: 112, claude-opus-5-5: 70, claude-sonnet-5-6: 12 |
| └ reviewer | $4.06 | 24.2% | 10m32s | 0.4% | claude-opus-5-5: 59 |
| └ fixer | $2.87 | 17.1% | 51m25s | 1.9% | claude-sonnet-5-5: 90 |
| └ reviewer forks | $0.78 | 4.7% | 59s | 0.0% | claude-opus-5-5: 11 |
| └ fixer forks | $0.46 | 2.7% | 1m23s | 0.1% | claude-sonnet-5-5: 11 |
| └ judge | $0.20 | 1.2% | 42s | 0.0% | claude-sonnet-5-5: 5, claude-sonnet-5-6: 4 |
| └ bouncer-verify | $0.13 | 0.8% | 1m1s | 0.0% | claude-sonnet-5-6: 8 |
| └ seed | $0.13 | 0.8% | 22s | 0.0% | claude-sonnet-5-5: 6 |
| **Darn** | $4.46 | 26.6% | 11m53s | 0.4% | claude-opus-5-5: 58 |
| └ writer | $4.46 | 26.6% | 11m53s | 0.4% | claude-opus-5-5: 58 |
| **Landing** | $1.86 | 11.1% | 8m51s | 0.3% | claude-opus-5-6: 28, claude-sonnet-5-6: 16 |
| └ fixer | $1.11 | 6.6% | 7m8s | 0.3% | claude-opus-5-6: 18 |
| └ fix-reviewer | $0.46 | 2.8% | 52s | 0.0% | claude-opus-5-6: 10 |
| └ describe | $0.29 | 1.7% | 51s | 0.0% | claude-sonnet-5-6: 16 |
| **Other** | $1.82 | 10.9% | 16m22s | 0.6% | claude-sonnet-5-5: 32, claude-opus-5-5: 11, claude-sonnet-5-6: 11, claude-opus-5-6: 10 |
| └ gate-fixer | $0.64 | 3.8% | 11m41s | 0.4% | claude-sonnet-5-5: 32 |
| └ conflict | $0.52 | 3.1% | 2m38s | 0.1% | claude-opus-5-6: 10 |
| └ arbiter | $0.44 | 2.6% | 54s | 0.0% | claude-opus-5-5: 11 |
| └ describe-review | $0.22 | 1.3% | 1m9s | 0.0% | claude-sonnet-5-6: 11 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 43h49m7s | 96.3% | |

Machine sleep left out of the span: 32h3m32s.

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 2 | 44h1m27s | 43h10m2s | 51m25s | 51.2% |
| Darn-Write | 1 | 31m32s | 7m59s | 23m33s | 23.4% |
| Finalize | 3 | 40m15s | 29m37s | 10m38s | 10.6% |
| Code-Burler-Review | 2 | 10m52s | 20s | 10m32s | 10.5% |
| Code-Bouncer | 4 | 3m32s | 32s | 3m0s | 3.0% |
| Describe | 1 | 1m29s | 7s | 1m22s | 1.4% |
| Drift-Await | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Recheck | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 16s | 16s | 0s | 0.0% |
| Record-Write | 1 | 3s | 3s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## launcher-full-names

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $3.20 | 54.5% | 29m39s | 41.5% | claude-sonnet-5-6: 43, claude-opus-5-6: 19 |
| └ reviewer | $1.66 | 28.3% | 6m7s | 8.6% | claude-opus-5-6: 13 |
| └ fixer | $0.62 | 10.5% | 22m54s | 32.1% | claude-sonnet-5-6: 27 |
| └ reviewer forks | $0.55 | 9.4% | 42s | 1.0% | claude-opus-5-6: 6 |
| └ fixer forks | $0.16 | 2.7% | 33s | 0.8% | claude-sonnet-5-6: 5 |
| └ seed | $0.13 | 2.2% | 22s | 0.5% | claude-sonnet-5-6: 6 |
| └ judge | $0.08 | 1.4% | 16s | 0.4% | claude-sonnet-5-6: 5 |
| **Darn** | $2.10 | 35.8% | 4m52s | 6.8% | claude-opus-5-6: 14 |
| └ writer | $2.10 | 35.8% | 4m52s | 6.8% | claude-opus-5-6: 14 |
| **Other** | $0.41 | 7.0% | 8m53s | 12.4% | claude-sonnet-5-6: 26 |
| └ gate-fixer | $0.22 | 3.8% | 8m6s | 11.3% | claude-sonnet-5-6: 15 |
| └ describe-review | $0.19 | 3.2% | 48s | 1.1% | claude-sonnet-5-6: 11 |
| **Landing** | $0.16 | 2.7% | 24s | 0.6% | claude-sonnet-5-6: 8 |
| └ describe | $0.16 | 2.7% | 24s | 0.6% | claude-sonnet-5-6: 8 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 27m56s | 39.1% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 31m34s | 8m40s | 22m54s | 52.7% |
| Darn-Write | 1 | 27m12s | 14m15s | 12m57s | 29.8% |
| Code-Burler-Review | 1 | 6m12s | 5s | 6m7s | 14.1% |
| Describe | 1 | 1m2s | 10s | 52s | 2.0% |
| Code-Bouncer | 2 | 1m1s | 23s | 38s | 1.5% |
| Drift-Await | 1 | 4s | 4s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 3m50s | 3m50s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 17s | 17s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## scribe-skill-switch

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $3.65 | 35.8% | 9m3s | 12.5% | claude-sonnet-5-6: 38, claude-opus-5-6: 24, <synthetic>: 3 |
| └ reviewer | $1.98 | 19.5% | 3m42s | 5.1% | claude-opus-5-6: 16 |
| └ reviewer forks | $0.82 | 8.0% | 54s | 1.3% | claude-opus-5-6: 8 |
| └ fixer | $0.47 | 4.6% | 4m29s | 6.2% | claude-sonnet-5-6: 19, <synthetic>: 3 |
| └ fixer forks | $0.19 | 1.9% | 34s | 0.8% | claude-sonnet-5-6: 8 |
| └ seed | $0.11 | 1.0% | 18s | 0.4% | claude-sonnet-5-6: 6 |
| └ judge | $0.09 | 0.8% | 18s | 0.4% | claude-sonnet-5-6: 5 |
| **Landing** | $3.53 | 34.6% | 29m56s | 41.2% | claude-opus-5-6: 45, claude-sonnet-5-6: 13 |
| └ fixer | $2.86 | 28.1% | 27m24s | 37.7% | claude-opus-5-6: 35 |
| └ fix-reviewer | $0.45 | 4.4% | 1m55s | 2.6% | claude-opus-5-6: 10 |
| └ describe | $0.22 | 2.2% | 37s | 0.8% | claude-sonnet-5-6: 13 |
| **Darn** | $2.41 | 23.6% | 4m41s | 6.5% | claude-opus-5-6: 19 |
| └ writer | $2.41 | 23.6% | 4m41s | 6.5% | claude-opus-5-6: 19 |
| **Other** | $0.61 | 5.9% | 2m1s | 2.8% | claude-sonnet-5-6: 14, claude-opus-5-6: 9 |
| └ conflict | $0.35 | 3.4% | 58s | 1.3% | claude-opus-5-6: 9 |
| └ describe-review | $0.26 | 2.5% | 1m3s | 1.4% | claude-sonnet-5-6: 14 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 27m22s | 37.7% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Finalize | 1 | 44m55s | 14m38s | 30m17s | 66.9% |
| Code-Burler-Fix | 1 | 14m26s | 9m41s | 4m45s | 10.5% |
| Darn-Write | 1 | 6m33s | 1m52s | 4m41s | 10.4% |
| Code-Burler-Review | 1 | 4m8s | 26s | 3m42s | 8.2% |
| Describe | 1 | 1m25s | 10s | 1m15s | 2.8% |
| Code-Bouncer | 2 | 49s | 13s | 36s | 1.3% |
| Drift-Await | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 10s | 10s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## farm-window-says-nothing

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $4.43 | 54.3% | 41m47s | 57.3% | claude-sonnet-5-6: 51, claude-opus-5-6: 22, <synthetic>: 1 |
| └ reviewer | $2.47 | 30.3% | 4m24s | 6.0% | claude-opus-5-6: 15 |
| └ reviewer forks | $0.85 | 10.5% | 1m9s | 1.6% | claude-opus-5-6: 7 |
| └ fixer | $0.65 | 8.0% | 36m18s | 49.8% | claude-sonnet-5-6: 32, <synthetic>: 1 |
| └ fixer forks | $0.20 | 2.4% | 36s | 0.8% | claude-sonnet-5-6: 8 |
| └ seed | $0.16 | 1.9% | 25s | 0.6% | claude-sonnet-5-6: 6 |
| └ judge | $0.10 | 1.2% | 22s | 0.5% | claude-sonnet-5-6: 5 |
| **Darn** | $3.22 | 39.5% | 8m1s | 11.0% | claude-opus-5-6: 18 |
| └ writer | $3.22 | 39.5% | 8m1s | 11.0% | claude-opus-5-6: 18 |
| **Landing** | $0.28 | 3.4% | 36s | 0.8% | claude-sonnet-5-6: 13 |
| └ describe | $0.28 | 3.4% | 36s | 0.8% | claude-sonnet-5-6: 13 |
| **Other** | $0.23 | 2.8% | 51s | 1.2% | claude-sonnet-5-6: 10 |
| └ describe-review | $0.23 | 2.8% | 51s | 1.2% | claude-sonnet-5-6: 10 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 22m5s | 30.3% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 43m26s | 6m49s | 36m37s | 72.0% |
| Darn-Write | 1 | 18m54s | 10m53s | 8m1s | 15.7% |
| Code-Burler-Review | 1 | 4m30s | 6s | 4m24s | 8.6% |
| Describe | 1 | 1m22s | 18s | 1m4s | 2.1% |
| Code-Bouncer | 2 | 58s | 11s | 47s | 1.5% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Expect | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Recheck | 1 | 5s | 5s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 3m16s | 3m16s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 13s | 13s | 0s | 0.0% |
| Record-Write | 1 | 4s | 4s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## session-windows-and-env

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Darn** | $9.64 | 51.2% | 17m52s | 20.0% | claude-opus-5-6: 52 |
| └ writer | $9.64 | 51.2% | 17m52s | 20.0% | claude-opus-5-6: 52 |
| **Code-Review** | $8.03 | 42.7% | 40m41s | 45.6% | claude-sonnet-5-6: 78, claude-opus-5-6: 39 |
| └ reviewer | $4.30 | 22.8% | 10m20s | 11.6% | claude-opus-5-6: 29 |
| └ fixer | $1.58 | 8.4% | 29m15s | 32.8% | claude-sonnet-5-6: 49 |
| └ reviewer forks | $1.44 | 7.7% | 1m25s | 1.6% | claude-opus-5-6: 10 |
| └ fixer forks | $0.38 | 2.0% | 1m0s | 1.1% | claude-sonnet-5-6: 12 |
| └ judge | $0.17 | 0.9% | 38s | 0.7% | claude-sonnet-5-6: 10 |
| └ seed | $0.16 | 0.8% | 28s | 0.5% | claude-sonnet-5-6: 7 |
| **Other** | $0.90 | 4.8% | 11m13s | 12.6% | claude-sonnet-5-6: 27, claude-opus-5-6: 8 |
| └ arbiter | $0.39 | 2.1% | 39s | 0.7% | claude-opus-5-6: 8 |
| └ describe-review | $0.29 | 1.6% | 1m7s | 1.3% | claude-sonnet-5-6: 13 |
| └ gate-fixer | $0.22 | 1.1% | 9m27s | 10.6% | claude-sonnet-5-6: 14 |
| **Landing** | $0.24 | 1.3% | 30s | 0.6% | claude-sonnet-5-6: 11 |
| └ describe | $0.24 | 1.3% | 30s | 0.6% | claude-sonnet-5-6: 11 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 19m22s | 21.7% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 2 | 30m7s | 52s | 29m15s | 41.8% |
| Darn-Write | 2 | 40m41s | 13m22s | 27m19s | 39.1% |
| Code-Burler-Review | 2 | 10m33s | 13s | 10m20s | 14.8% |
| Code-Bouncer | 4 | 2m8s | 23s | 1m45s | 2.5% |
| Describe | 1 | 1m23s | 8s | 1m15s | 1.8% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 3s | 3s | 0s | 0.0% |
| Drift-Expect | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 2s | 2s | 0s | 0.0% |
| Finalize | 1 | 3m57s | 3m57s | 0s | 0.0% |
| PR-Review | 1 | 2s | 2s | 0s | 0.0% |
| Preflight | 1 | 12s | 12s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## merge-in-landing-old-commit

| segment | cost | share | time | time share | models (messages) |
|---|---|---|---|---|---|
| **Code-Review** | $5.98 | 61.7% | 49m24s | 65.3% | claude-sonnet-5-6: 73, claude-opus-5-6: 26 |
| └ reviewer | $2.81 | 29.0% | 5m40s | 7.5% | claude-opus-5-6: 21 |
| └ fixer | $1.94 | 20.0% | 42m49s | 56.6% | claude-sonnet-5-6: 48 |
| └ reviewer forks | $0.55 | 5.7% | 32s | 0.7% | claude-opus-5-6: 5 |
| └ fixer forks | $0.38 | 3.9% | 50s | 1.1% | claude-sonnet-5-6: 8 |
| └ bouncer-verify | $0.12 | 1.3% | 18s | 0.4% | claude-sonnet-5-6: 7 |
| └ seed | $0.09 | 0.9% | 17s | 0.4% | claude-sonnet-5-6: 5 |
| └ judge | $0.08 | 0.9% | 20s | 0.4% | claude-sonnet-5-6: 5 |
| **Darn** | $3.00 | 31.0% | 4m25s | 5.8% | claude-opus-5-6: 19 |
| └ writer | $3.00 | 31.0% | 4m25s | 5.8% | claude-opus-5-6: 19 |
| **Other** | $0.52 | 5.4% | 3m54s | 5.2% | claude-sonnet-5-6: 32 |
| └ gate-fixer | $0.30 | 3.1% | 2m52s | 3.8% | claude-sonnet-5-6: 18 |
| └ describe-review | $0.23 | 2.3% | 1m3s | 1.4% | claude-sonnet-5-6: 14 |
| **Landing** | $0.18 | 1.9% | 25s | 0.6% | claude-sonnet-5-6: 10 |
| └ describe | $0.18 | 1.9% | 25s | 0.6% | claude-sonnet-5-6: 10 |
| **Orch** | $0.00 | 0.0% |  |  |  |
| └ forks | $0.00 | 0.0% |  |  |  |
| └ session | $0.00 | 0.0% |  |  |  |
| idle | | | 17m55s | 23.7% | |

### Producers

| producer | entries | elapsed | idle | active | share |
|---|---|---|---|---|---|
| Code-Burler-Fix | 1 | 47m16s | 4m27s | 42m49s | 74.1% |
| Darn-Write | 1 | 11m20s | 4m4s | 7m16s | 12.6% |
| Code-Burler-Review | 1 | 5m46s | 6s | 5m40s | 9.8% |
| Describe | 1 | 1m12s | 5s | 1m7s | 1.9% |
| Code-Bouncer | 2 | 1m8s | 13s | 55s | 1.6% |
| Drift-Await | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Baseline | 1 | 1s | 1s | 0s | 0.0% |
| Drift-Expect | 1 | 0s | 0s | 0s | 0.0% |
| Drift-Recheck | 1 | 2s | 2s | 0s | 0.0% |
| Drift-Verify | 1 | 1s | 1s | 0s | 0.0% |
| Finalize | 1 | 8m35s | 8m35s | 0s | 0.0% |
| PR-Review | 1 | 3s | 3s | 0s | 0.0% |
| Preflight | 1 | 14s | 14s | 0s | 0.0% |
| Record-Write | 1 | 2s | 2s | 0s | 0.0% |

A row's elapsed is the gap between finish times, so it includes any wait before the row started, and `Publish` and `Finalize` record no inner breakdown.
Elapsed and idle leave out machine sleep; active is elapsed minus idle, and the share is a row's active time over the table's summed active time.

## Webster forks

| run | cards | start context | messages | peak context | weight |
|---|---|---|---|---|---|

