# Weaver with the refitted `dag` weights on a second plan, with a review of the result

```yaml
date: 2026-11-30
commit: f9ec04981
by: weaver-bench-quality-review, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the review findings that the landed code shared were fixed
  (`9442fd9d5`, `manifest-parity-review-leftovers`);
  Weaver became the default implementer (`f93f5cfe8`, `weaver-default-implementer`);
  the `dag` weights that let batches peak over budget are still unchanged.
```

2026-11-30.
The figures record one run on one shared machine and are not claiming to stay true.
The run is one Weaver run of the landed plan `launch-manifest-parity` with shipped defaults, followed by one review.
The earlier tuned run is [weaver-tuning-bench](weaver-tuning-bench.md), on the plan `board-viewer-server`,
with the `dag` weights from before the [refit](weaver/dag-estimate-calibration-2026-11-30.md).

## Result

- The batcher made 6 batches for the 9 cards.
  With the weights from before the refit it makes 4 of the same plan.
- 3 of the 6 batches peaked over the 200k budget, at 308k, 446k and 367k.
  Each of the three was estimated between 181k and 209k.
- The run cost $13.71, of which about $0.35 is a cache rewrite caused by a hibernate.
- All nine cards were committed, each batch on the first rung, `sonnet[medium]`.
  The plan-level verify failed once, a fixer fixed it, and the rerun passed.
- The review found 15 findings, 4 of them blocking.
  The landed code has 7 of the 15, has 2 in part and does not have 6.

The refit did not keep batch peaks under the budget on this plan.

## The run

- The tree of `40c66912c` committed on top of `fa25d8ab7`, the archived plan and decision record of the landed run,
  the run moved straight to the implementer row, and a pause after that row.
- Shipped defaults: ladder `sonnet[medium]`, `opus[medium]`; `batch_profile` `dag`.
- The row started on a binary built from `fa25d8ab7`, which holds the refit, and that binary formed the batches.
  The main branch took further commits between the hibernate and the row's end,
  and whether the binary was rebuilt then is not recorded.
- Base `299da4d9b`, result head `a1b2af1fa` on branch `weaver-bench-quality-b1`: one commit per card and one verify fix.
- Landed commit: `3bbc92a0e`.
- Weaver asked one question, answered in 61 s.
  Card 7 would have linked tree-sitter into a test binary that PATTERN-test-speed keeps free of it.
  The answer was to move the driver prompt renderer out of `internal/loomcli`.
  The landed run added an allow-list entry instead.

## Batches: estimate against measured peak

"Start" is the context of the first call plus what skill loads and reads of the prompt, plan and run records added.
"Calls, estimated" is the estimate's four startup messages plus its messages per card.
"Growth per call" is the peak less the start, over the calls made; the estimator's figure for it is 6.9k.

| Batch | Cards | Estimate | Peak | Peak − estimate | Start | Calls, estimated → made | Growth per call | Output | Dollars |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 1 | 198k | 155k | −43k | 44k | 16 → 18 | 6.2k | 21k | $1.31 |
| 2 | 2 | 193k | 165k | −29k | 50k | 18 → 17 | 6.8k | 20k | $0.96 |
| 3 | 3, 4, 9 | 181k | 308k | +126k | 49k | 14 → 21 | 12.3k | 56k | $2.11 |
| 4 | 5 | 169k | 121k | −48k | 45k | 15 → 15 | 5.1k | 13k | $0.64 |
| 5 | 6 | 209k | 446k | +236k | 53k | 17 → 30 | 13.1k | 60k | $3.51 |
| 6 | 7, 8 | 191k | 367k | +177k | 52k | 14 → 37 | 8.5k | 74k | $3.41 |

- The start is close to the estimator's `orientation` of 51k.
- The three batches over budget made 1.5 to 2.7 times the estimated calls, and each added more per call than 6.9k.
  The other three were within two calls of the estimate and added 6.9k or less.
- Batch 5 is one card, so no weight can split it.
  It was the one batch estimated over budget, at 209k, and it peaked at 446k.
- Batch 6 holds the renderer move that the answer above asked for, which no card names.
  The run does not say how many of its calls the move cost.
- Batch 1's dollars hold the cache rewrite: 152k tokens written again on the first call after the hibernate.

### The partition without the refit

| Weights | Batches (cards, estimate) |
|---|---|
| Refitted, as run | 1 (198k), 2 (193k), 3+4+9 (181k), 5 (169k), 6 (209k), 7+8 (191k) |
| Before the refit | 1+2 (196k), 3+4+5+9 (173k), 6+7 (177k), 8 (110k) |

The second row was computed, not run; see [How the figures were measured](#how-the-figures-were-measured).
Its peaks are unknown.

## Cost

| Part | Dollars |
|---|---|
| Implementer sessions, 6 | $11.93 |
| Gate and verify fixer sessions, 9 | $1.78 |
| Row total | $13.71 |
| Review, not part of the row | $5.40 |
| The review round's fixer, not part of the row | $2.91 |

Implementer sessions wrote 1.65M tokens to the cache, read 26.7M from it and put out 245k.

### Against the earlier tuned run

| Figure | Earlier tuned run | This run |
|---|---|---|
| Plan | `board-viewer-server` | `launch-manifest-parity` |
| `dag` weights | before the refit | refitted |
| Batches for 9 cards | 4 | 6 |
| Batches that peaked over 200k | 3 | 3 |
| Highest peak | 295k | 446k |
| Implementer dollars | $7.89 | $11.93 |
| Dollars with fixers | $9.53 | $13.71 |
| Cache read, implementer sessions | 13.9M | 26.7M |
| Output tokens | 216k | 245k |

The two runs differ in the plan as well as in the weights,
so the differences do not show what the refit's smaller batches cost.
What the run shows is that the refit made two more batches of this plan, each starting at 44k to 53k.

### Against earlier runs of the same plan

| Run | Batches | Dollars | Row wall time | Review findings (blocking) |
|---|---|---|---|---|
| Recorded Webster, 2026-11-17 | 3 | $17.00 | 52m29s | 13 (2) |
| Weaver, [2026-11-27](weaver/bench-2026-11-27/report.md) | 3 | $12.73 | 57m56s | 16 (3) |
| This run | 6 | $13.71 | 42m59s | 15 (4) |

The runs were made on different binaries, under different load and reviewed by different prompts.
Weaver itself changed between 2026-11-27 and this run.

## Test time

Seconds of test runs, fixer sessions' runs included.

| Part of the row | Test runs | Tests discovered |
|---|---|---|
| Batch 1 | 50 | 12k |
| Batch 2 | 58 | 6k |
| Batch 3 | 9 | 2k |
| Batch 4 | 67 | 2k |
| Batch 5 | 55 | 10k |
| Batch 6 | 55 | 5k |
| Batches | 295 | 37k |
| Plan-level verify and its fix | 241 | 96k |
| Row | 536 | 133k |

No run waited for a test slot.
The earlier tuned run's row spent 831 s in test runs, on its own plan.

## Time

The machine hibernated from 13:58:47 to 16:25:59 CET, inside batch 1.
The row ran from 13:56 to 17:06 CET, 3h10m11s, and 42m59s without the hibernate.

| Part of the row, hibernate left out | Time |
|---|---|
| Implementer model calls | 25m01s |
| Test runs | 8m56s |
| Fixer sessions, outside tests | 3m39s |
| Gate commands, outside the above | 2m07s |
| Everything else | 3m16s |
| Row | 42m59s |

The 12-core machine had three test slots.
Its one-minute load, sampled every ten minutes after the hibernate, was between 3 and 20.

## Review

One round: a `sonnet[medium]` reviewer with the code lens fan over `299da4d9b..a1b2af1fa`,
with the archived decision record and plan as the answer key, under the code-review rubric.
Commit `81f3798b9` last held this study's review, under `docs/research/weaver-bench-quality-review/`.
The round's fixer then reported all 15 fixed, in 8 commits on top of the result head.
Those commits are in no other figure here and were not reviewed.

Each finding was then checked against the landed commit by reading its code.
The landed code holds the fixes of its own run's review.

| Finding | Severity | What it says | In the landed code |
|---|---|---|---|
| F1 | blocking | The manifest keys are declared once in each engine | yes |
| F2 | blocking | `CLAUDE.local.md` is spelled beside its new constant | no |
| F3 | blocking | The engine names are repeated in heddle's target table | no |
| F4 | blocking | The way forward for a missing item is spelled in the verb and in a test | yes |
| F5 | medium | The parity fixture exercises no `refuse_raw` row and no repository `CLAUDE.md` | in part: it has the `CLAUDE.md` |
| F6 | medium | The production passage reader is untested | no |
| F7 | medium | The verb's engine wiring is untested | yes |
| F8 | medium | Claude's instruction-source keys are tested only at the repository root | in part: it has the no-repository row |
| F9 | low | A failed read of the file entries drops the passages | yes |
| F10 | low | The PATTERN background omits the verb's bounds | no |
| F11 | low | A directory walk is copied into both engines | no: each walks in its own code, not a copy |
| F12 | low | A failed manifest write is untested | no |
| F13 | low | No test asserts that the reference manifests hold anything | yes |
| F14 | low | No test pins the assistant and fanned burler seats | yes |
| F15 | low | No test pins that a failed start keeps no manifest copy | yes |

- All four blocking findings are breaks of PATTERN-code-conventions' named-constant rule.
  The landed code has two of them.
- The 2026-11-27 review of this plan's Weaver result found, as blocking, that the seat catalog never builds
  the unassisted burler reviewer.
  This review did not report it.
  This result and the landed code both set an assistant on both burler table builds.

## The diff against the landed commit

"Go added" is production / test lines.

| Diff | Files | Lines added / removed | Go added | Files shared with landed |
|---|---|---|---|---|
| Landed (`3bbc92a0e`) | 63 | 4931 / 118 | 2118 / 2739 | — |
| Result (`a1b2af1fa`) | 69 | 4254 / 249 | 1919 / 2243 | 53 |

The batches changed 31 files outside their cards' targets, 17 of them in batch 6.
The run recorded one `Pattern-Departure` trailer.

## How the figures were measured

- Tokens, calls and dollars come from the session transcripts, one count per message, subagents included,
  at the prices in `claudeengine/pricing.go`.
- The cache rewrite is priced as its tokens at the write price less the read price.
- Test runs and slot waits come from the run records, split at the batch sessions' start times.
- The hibernate's bounds come from the system journal.
- The partition without the refit comes from `lym webster validate --batches` on the base tree,
  with `webster.batch_profile` set to `dag` and the old coefficients.
  That verb prices a batch from a Master's start context, 22.7k above Weaver's empty one,
  so `orientation` was lowered by that much.
  Under the refitted coefficients the same method gave the run's own partition,
  with each estimate within 0.4k of the recorded one.

## Limits

- One plan, one run, one review.
- The history of the run's branch holds the landed solution.
- The archived decision record is the landed run's final one.
- The repository's tree is the plan's base, while the binary and its prompts are current.
