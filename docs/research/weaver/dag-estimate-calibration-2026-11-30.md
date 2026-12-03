# The dag profile's estimate against measured batch peaks

```yaml
date: 2026-11-30
commit: 7efadd1be
by: webster-batch-budget-gate-record, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the refitted `dag` weights shipped (`05c5135c2`, `webster-batch-budget-gate-record`);
  a later bench still had batches over budget (`710f6612d`, `weaver-bench-quality-review`),
  which is still open.
```

2026-11-30.
The figures record one run and are not claiming to stay true.
The run is the Weaver run of [weaver-tuning-bench](../weaver-tuning-bench.md), branch `weaver-bench-tuned`.
Its state records each batch's estimate and the components behind it;
the measured peaks, starts, calls and output are that report's.

## Result

| Batch | Cards | Measured peak | Estimate before | Error before | Estimate after | Error after |
|---|---|---|---|---|---|---|
| 1 | 1–3 | 295k | 147k | −148k | 247k | −48k |
| 2 | 4–5 | 266k | 173k | −93k | 284k | +18k |
| 3 | 6–7 | 287k | 194k | −93k | 299k | +12k |
| 4 | 8–9 | 181k | 190k | +9k | 221k | +40k |

"Before" is the estimate the run recorded.
"After" applies the refitted `dag` coefficients to the components the run recorded:
the read set, the card texts and the cards' target counts.
Every after estimate is over the profile's 200k budget, so the batcher would split each of these four batches.

## What the estimate left out

| Batch | Targets | Uses | Calls | Measured start | Read set | Card text | Output |
|---|---|---|---|---|---|---|---|
| 1 | 40 | 17 | 24 | 53k | 17.0k | 2.7k | 70k |
| 2 | 41 | 19 | 21 | 53k | 49.8k | 2.5k | 68k |
| 3 | 41 | 25 | 23 | 53k | 65.4k | 2.1k | 53k |
| 4 | 17 | 8 | 19 | 47k | 78.3k | 1.2k | 26k |

- **The start.**
  The estimate started a batch at 26.2k: 25k of orientation and four startup messages at 300.
  A session measured 47k to 53k once its skills (10k) and its prompt, plan and run records (21k to 28k) were in.
- **The calls.**
  The estimate counted 280 to 339 messages a batch, against 19 to 24 calls made.
  Most came from 0.5 messages per test file in a target directory:
  `internal/boardengine`'s 43 test files gave each of batch 1's cards 21.5 messages.
- **What a call adds.**
  The estimate priced a message at 300 tokens.
  A call added 6.9k on the mean: its tool output, and the session's own output, which stays in context.
- **The code read.**
  A member target names no file, so the read set held only the docs and `doc.go` files a card names.
  The code a session read arrives through its calls.

## The fit

- `batcher.profiles.dag.weights.orientation` is 51k, the report's mean of start, skills and plan records per session.
- `batcher.profiles.dag.weights.message_context` is 6.9k:
  each batch's measured peak less its measured start, read set and card text, summed over the batches (604k),
  over the calls summed (87).
- `batcher.profiles.dag.weights.fork_messages` stays 4.
- `batcher.profiles.dag.weights.target_messages` is 0.54:
  the same remainder less the four startup calls at 6.9k, fitted to the batches' target counts through zero,
  gives 3.69k per target, 0.54 calls.
- `batcher.profiles.dag.weights.test_file_messages` and `batcher.profiles.dag.weights.uses_messages` are 0.
  The calls did not follow the test files, and a fit over targets and Uses together gave Uses a negative coefficient.

## Limits

- Four batches of one plan from one run.
- Batch 1, three cards in one package, stays 48k under its peak.
- The `wide` and `cautious` profiles keep their coefficients:
  a Webster fork inherits its Master's context, and no Webster fork was measured here.
