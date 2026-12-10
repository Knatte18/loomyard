# Weaver after the tuning change: start context, re-read tokens and test time per batch

```yaml
date: 2026-11-30
commit: 60b6d2996
by: weaver-tuning-bench, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the tuned defaults stayed,
  and the batches that peaked over budget led to a refit of the `dag` weights
  (`05c5135c2`, `webster-batch-budget-gate-record`);
  Weaver became the default implementer (`f93f5cfe8`, `weaver-default-implementer`).
```

2026-11-30.
The figures record one run on one shared machine and are not claiming to stay true.
"Before" is the `sonnet[medium]` Weaver run `b4` of [weaver-bench-revised](weaver-bench-revised.md).
"After" is one run of the same plan, `board-viewer-server`, with the Weaver that commit `3630becca` tuned.

## Result

| Figure, whole implementer row | Before | After | Change |
|---|---|---|---|
| Batches (the same nine cards) | 9 | 4 | |
| Context at a session's first call, mean | 15.1k | 15.2k | none |
| Start, skills and plan records, per session | 64k | 51k | −20% |
| Start, skills and plan records, all sessions | 578k | 206k | −64% |
| Source text read again from an earlier batch, estimated tokens | 342k | 141k | −59% |
| Test run time inside the batches | 1276 s | 482 s | −62% |
| Tests discovered inside the batches | 258k | 20k | −92% |
| Test run time of the plan-level verify | 243 s | 349 s | +44% |
| Test run time of the row | 1519 s | 831 s | −45% |
| Dollars, implementer sessions | $11.29 | $7.89 | −30% |
| Dollars, fixer sessions | $1.99 | $1.64 | −18% |
| Dollars, total | $13.28 | $9.53 | −28% |

- All three figures fell in total.
- The context of a session's first call did not move: it is measured before the session reads its batch prompt.
  The saving is in what the session loads next.
- The re-read figure depends on how it is counted; see [Re-read tokens](#re-read-tokens).
- Part of the test work moved to the plan-level verify, which now discovers five times as many tests.
- One run per side cannot say how much of a difference each part of the change made,
  and fewer batches alone lower every total that is paid once per session.

All four batches passed on the first rung, `sonnet[medium]`, and the nine cards were committed in ten commits.
The plan-level verify failed once on one `internal/githubclient` test, which passed on the rerun.
The result was not reviewed, so the run says nothing about quality.

## The run

- The tree of `6d3a916f4` committed on top of `3f8289d59`, the archived plan and decision record of the landed run,
  the run moved straight to the implementer row, and a pause after that row.
- Shipped defaults: ladder `sonnet[medium]`, `opus[medium]`; `batch_profile` `dag`.
  `b4` used the `identity` profile and the ladder `sonnet[medium]`, `sonnet[medium]`, `opus[high]`.
- Result head `e86daae3b` on branch `weaver-bench-tuned`, base `f788df1b1`.

| After batch | Cards | Estimated context | Peak context | Calls | Output | Implementer dollars |
|---|---|---|---|---|---|---|
| 1 | 1–3 | 147k | 295k | 24 | 70k | $2.69 |
| 2 | 4–5 | 173k | 266k | 21 | 68k | $2.03 |
| 3 | 6–7 | 194k | 287k | 23 | 53k | $2.04 |
| 4 | 8–9 | 190k | 181k | 19 | 26k | $1.13 |

`b4`'s sessions peaked between 137k and 261k.
Three of the four batches passed the profile's 200k budget, though every estimate was under it.

## Per batch

Each after batch is set against the `b4` batches that built the same cards.

### Start-of-batch context

"First call" is the context of the session's first model call.
"Skills" and "records" are the tokens that skill loads, and reads of the prompt, plan and run records, added to the context.
Records read later in a session count too.

| Cards | First call | Skills | Records | Sum, after | `b4` sessions | Their sums | Their total |
|---|---|---|---|---|---|---|---|
| 1–3 | 15.2k | 10.0k | 28.3k | 53k | 3 | 76k, 64k, 62k | 202k |
| 4–5 | 15.1k | 10.6k | 27.2k | 53k | 2 | 63k, 73k | 136k |
| 6–7 | 15.2k | 10.6k | 27.2k | 53k | 2 | 68k, 62k | 130k |
| 8–9 | 15.2k | 10.0k | 21.5k | 47k | 2 | 62k, 48k | 111k |

An after session holds two or three cards and still starts lower than the mean one-card session of `b4`.
Records fell from 346k to 104k tokens over the row.

### Re-read tokens

A source line a session was given counts as read again when an earlier batch session had been given the same line,
whatever tool returned it.
The estimate is that share of characters times the tokens the session's code reads and searches added.

| Cards | Share read again, after | Estimate, after | `b4`, same cards |
|---|---|---|---|
| 1–3 | 0% (first batch) | 0 | 126k |
| 4–5 | 33% | 45k | 88k |
| 6–7 | 30% | 51k | 42k |
| 8–9 | 44% | 44k | 86k |
| Total | 23% | 141k | 342k (41%) |

`b4`'s figure for a group of cards includes re-reads between its own batches, which one after session does not repeat.

The earlier report counted only reads by the `Read` tool that hit a file an earlier batch had read.
By that count the figure rose from 85k to 146k (after batches: 0, 47k, 53k, 46k).
The two runs are not comparable by it:
`Read` returned 52% of `b4`'s source text, the rest coming through shell commands such as `cat`, against 85% after.

The run journal carried `reads` entries from batch to batch.
The figures do not show how much of the fall is theirs and how much comes from having four batches.

### Test time

Seconds of test runs and of waiting for a test slot, by batch window, fixer sessions' runs included.

| Cards | Calls, before → after | Test runs, before → after | Tests discovered, before → after | Slot wait, before → after |
|---|---|---|---|---|
| 1–3 | 24 → 8 | 506 → 38 | 113k → 6k | 422 → 327 |
| 4–5 | 11 → 8 | 181 → 49 | 33k → 2k | 40 → 0 |
| 6–7 | 10 → 8 | 201 → 50 | 55k → 4k | 0 → 765 |
| 8–9 | 10 → 7 | 388 → 345 | 58k → 8k | 42 → 283 |
| Batches | 55 → 31 | 1276 → 482 | 258k → 20k | 504 → 1376 |
| Plan-level verify | 1 → 2 | 243 → 349 | 13k → 65k | 0 → 201 |

- Per batch, the mean fell from 142 s over nine batches to 121 s over four, each after batch holding more cards.
- 257 s of the last batch's 345 s were one `tier1` run.
- The after verify's 349 s include the failed attempt and the rerun.

## Time and load

| | `b4` | After |
|---|---|---|
| Row wall time | 73m12s | 72m01s |
| of which waiting for a test slot | 8m24s | 26m17s |
| Wall time without slot waits | 64m48s | 45m44s |
| Model calls | 26m32s | 22m27s |
| Output tokens | 247k | 216k |
| Cache read | 23.8M | 13.9M |
| Cache write | 1.63M | 1.18M |
| Load, mean one-minute average (range) | 19.2 (12–26) | 35 (7–50) |
| Test slots | 2 | 3 |

Wall and test times depend on load, and the after run had the heavier load.
Dollars, tokens and tests discovered are the figures to compare.

## How the figures were measured

- Tokens, calls and dollars come from the session transcripts, one count per message, subagents included,
  at the prices in `claudeengine/pricing.go`.
  The tokens a tool result added are the growth of the next call's context beyond the call's own output.
- Test runs, slot waits and tests discovered come from the run records, split at the batch sessions' start times.
- The measuring method was first checked on `b4`'s records: it gave that report's row time, dollars,
  code-read and `Read`-only re-read totals and per-batch test times.
- The records figure here also counts an oversized command output, saved to a file and read back, as the kind of the
  command that produced it.
  The earlier report counted those as code reads, so its `b4` code total of 962k is 846k here.

## Limits

- One plan, one run per side, no review of the after result.
- The repository and the binary changed between the two runs in more than the Weaver.
  The binary was also rebuilt during the after run, 58 minutes into its 72,
  after the main branch gained a change that runs gate builds and test shells at a low CPU weight.
- The history of the after run's branch holds the landed solution, as `b4`'s did.
- The re-read estimate skips lines shorter than 30 characters and misses a line that changed between batches.
