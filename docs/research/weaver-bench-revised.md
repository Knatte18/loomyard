# Weaver on one card per batch, led by Haiku, against Webster

```yaml
date: 2026-11-29
commit: 5297d4604
by: weaver-bench-revised, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  Webster stayed the default,
  and Weaver dropped the Haiku-led one-card setup for a Sonnet ladder
  with multi-card `dag` batches and narrower batch tests (`3630becca`, `weaver-tuning`).
```

2026-11-29.
The figures record one run of each configuration on one shared machine and are not claiming to stay true.
The earlier bench of the same plan is [bench-2026-11-28](weaver/bench-2026-11-28/report.md); "11-28" in the tables is that bench.

## Result

One plan, `board-viewer-server`, one run per configuration.
All four runs committed the nine cards, passed the plan-level verify on its first run and reached no stop.
Every batch of every Weaver run passed on its first rung.

| Run | Implementer | Wall time | of which waiting for a test slot | Dollars | Review findings (blocking) |
|---|---|---|---|---|---|
| 11-28 Webster | Webster, Sonnet | 97m20s | not comparable | $12.28 | 22 (2) |
| 11-28 Weaver | Weaver, three batches, `sonnet[medium]` | 114m29s | not comparable | $11.39 | 26 (2) |
| `b1` | Webster, template defaults | 68m18s | 25m20s | $10.72 | 17 (1) |
| `b2` | Weaver, `haiku[medium]` | 150m14s | 52m40s | $5.91 | 25 (3) |
| `b3` | Weaver, `haiku[high]` | 128m22s | 11m29s | $7.29 | 26 (3) |
| `b4` | Weaver, `sonnet[medium]` | 73m12s | 8m24s | $13.28 | 23 (1) |

**Does `haiku[medium]` deliver speed and price?** Price yes, speed no.

- It cost 45% less than Webster and 55% less than `sonnet[medium]` on the same one-card batches.
- It was the slowest run.
  With every slot wait taken out it still took 97m34s, against 64m48s for `sonnet[medium]` and 42m58s for Webster.
- Haiku writes tokens faster than Sonnet, but wrote 2.8 times as many, nearly all of them outside its visible text and edits.
  Its model time was 46m43s against 26m32s.
- None of its sessions stayed under 100k context, so the price advantage is far smaller than it could be.

**Recommendation:** keep Webster as the default implementer.
Weaver on `haiku[medium]` is the choice when dollars matter more than time and review findings.
Drop `haiku[high]`: it cost 23% more than `haiku[medium]`, spent more model time and drew as many findings.

## How the runs were made

Each run had its own worktree pair, `weaver-bench-revised-b1` to `-b4`:
the tree of `6d3a916f4` committed on top of `b4e6fbed0`, the archived plan and decision record of the landed run,
the run moved straight to the implementer row, and a pause after that row.
The three Weaver runs used the `identity` batch profile, one card per batch.

| Run | Ladder | Result head, before review fixes |
|---|---|---|
| `b1` | Webster's default models | `95a14be9e` |
| `b2` | `haiku[medium]`, `sonnet[medium]`, `opus[high]` | `9948bec58` |
| `b3` | `haiku[high]`, `sonnet[medium]`, `opus[high]` | `205061a7e` |
| `b4` | `sonnet[medium]`, `sonnet[medium]`, `opus[high]` | `a86785019` |

### Machine load and test slots

Wall times are load-dependent; attempts, tokens and context are the figures to compare.

The runs went two at a time on a 12-core machine that other work shared.
Test slots are shared by all that work: two until 11:20 CET, three after.
Load is the one-minute load average as `sar` sampled it every ten minutes inside each run's window.

| Run | Window, CET | Load, mean (range) | Test slots |
|---|---|---|---|
| `b1` | 07:24–08:33 | 22.8 (15–34) | 2 |
| `b2` | 07:24–09:55 | 23.2 (9–38) | 2 |
| `b3` | 09:56–12:04 | 24.4 (12–39) | 2, then 3 for its last 44 minutes |
| `b4` | 09:56–11:09 | 19.2 (12–26) | 2 |

`b4` ran under lighter load than the first pair.
`b3` did not: its first hour was lighter and its last hour heavier.
Reviews of earlier results ran beside `b3` and `b4` for part of their windows.

### Limits

- One plan, one run per configuration, one review per result.
- `b1` and `b2` started on a binary built from `b4e6fbed0`; `b3` and `b4` started on a later build,
  and the binary was rebuilt again while they ran.
- Each pair's history holds the landed solution.
- The archived decision record is the landed run's final one.
- `b4` asked its parent twice how to pass the test-only-code guard, and was answered within 11 s each time.

## Where the time went

Each second of a row is counted once, in the first of these that applies: test run, slot wait, fixer session,
implementer or master model call, anything else.
Test runs and slot waits come from the run records, model calls from the session transcripts.
A model call runs from the result it answers to its last output, so it includes the API's queueing.

| Part of the row | `b1` Webster | `b2` `haiku[medium]` | `b3` `haiku[high]` | `b4` `sonnet[medium]` |
|---|---|---|---|---|
| Model calls | 18m58s | 46m43s | 55m39s | 26m32s |
| Test runs | 15m51s | 36m35s | 45m14s | 25m19s |
| Waiting for a test slot | 25m20s | 52m40s | 11m29s | 8m24s |
| Fixer sessions, outside tests | 3m33s | 4m00s | 5m29s | 4m12s |
| Commit and check commands, outside the above | 2m58s | 4m24s | 4m27s | 3m28s |
| Session spawn and hand-over between sessions | 1m00s | 4m18s | 3m52s | 3m10s |
| Skill loading | in the master | 28s | 40s | 20s |
| Other tools and idle | 38s | 1m06s | 1m33s | 1m47s |
| Row | 68m18s | 150m14s | 128m22s | 73m12s |

`b2` took 77m02s longer than `b4`:

| Cause | Share of the difference |
|---|---|
| Slot waits | 44m16s |
| Model calls | 20m11s |
| Test runs | 11m16s |
| Everything else | 1m19s |

- **Slot waits** are the machine, not the model.
  `b2` ran its whole window with two slots under the first pair's load.
- **Model calls** are the model.
- **Test runs** differ mostly in volume.

| Run | Test calls by batch sessions | Failed | Test runs | Tests discovered | Seconds of run per 1000 tests |
|---|---|---|---|---|---|
| `b1` | 21 | 2 | 38 | 147k | 6.5 |
| `b2` | 54 | 9 | 117 | 430k | 5.1 |
| `b3` | 61 | 10 | 128 | 411k | 6.6 |
| `b4` | 56 | 6 | 117 | 271k | 5.6 |

The calls and failures are those inside the cards' windows.
Runs and tests also count the plan-level verify.
One card per batch gives each card its own batch-level tests: `b4` made 2.7 times Webster's calls.
The Haiku runs discovered about 1.5 times the tests of `b4` in a similar number of runs; the records do not say why.

### Model time

| | `b1` | `b2` | `b3` | `b4` |
|---|---|---|---|---|
| Implementer model calls | 77 | 209 | 206 | 190 |
| Output tokens | 180k | 694k | 829k | 247k |
| Output tokens per second, by session | 158–172 | 237–250 | 226–251 | 139–163 |
| Longest single call | 129 s | 275 s | 347 s | 143 s |
| Output not visible as text or tool input, estimated | — | about 86% | about 88% | about 67% |
| Failed tool calls | 11 | 29 | 25 | 10 |

The estimate takes four characters per token for the visible output.
The rest is taken to be reasoning.

### Per batch

Seconds, except turns and tokens.
A batch runs from its session's start to the next one's; the last row is the plan-level verify.
"Other" is the rest of the window.

`b2`, `haiku[medium]`:

| Batch | Turns | Output | Peak context | Window | Model | Test runs | Slot wait | Fixer | Other |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 31 | 119k | 341k | 1412 | 486 | 284 | 520 | 29 | 93 |
| 2 | 17 | 44k | 194k | 602 | 184 | 103 | 223 | 21 | 71 |
| 3 | 22 | 79k | 241k | 1218 | 322 | 286 | 506 | 28 | 76 |
| 4 | 29 | 124k | 267k | 1058 | 492 | 65 | 375 | 57 | 69 |
| 5 | 19 | 101k | 253k | 918 | 406 | 136 | 267 | 39 | 70 |
| 6 | 27 | 80k | 251k | 954 | 322 | 261 | 283 | 17 | 71 |
| 7 | 18 | 43k | 198k | 537 | 168 | 154 | 140 | 28 | 47 |
| 8 | 26 | 57k | 176k | 849 | 232 | 453 | 98 | 20 | 46 |
| 9 | 20 | 47k | 217k | 642 | 191 | 191 | 219 | 0 | 41 |
| verify | | | | 824 | 0 | 263 | 528 | 0 | 33 |

`b3`, `haiku[high]`:

| Batch | Turns | Output | Peak context | Window | Model | Test runs | Slot wait | Fixer | Other |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 23 | 132k | 350k | 1226 | 537 | 258 | 317 | 41 | 73 |
| 2 | 25 | 45k | 227k | 821 | 194 | 236 | 299 | 25 | 67 |
| 3 | 19 | 107k | 265k | 748 | 430 | 225 | 4 | 30 | 59 |
| 4 | 25 | 149k | 309k | 878 | 589 | 96 | 52 | 72 | 69 |
| 5 | 23 | 116k | 261k | 832 | 469 | 234 | 2 | 55 | 72 |
| 6 | 25 | 107k | 306k | 824 | 427 | 270 | 0 | 31 | 96 |
| 7 | 20 | 51k | 204k | 442 | 200 | 162 | 0 | 22 | 58 |
| 8 | 28 | 71k | 216k | 1286 | 288 | 880 | 12 | 31 | 75 |
| 9 | 18 | 51k | 191k | 452 | 206 | 185 | 2 | 21 | 38 |
| verify | | | | 192 | 0 | 168 | 0 | 0 | 24 |

`b4`, `sonnet[medium]`:

| Batch | Turns | Output | Peak context | Window | Model | Test runs | Slot wait | Fixer | Other |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 34 | 37k | 261k | 642 | 243 | 249 | 0 | 48 | 102 |
| 2 | 23 | 14k | 159k | 643 | 98 | 158 | 265 | 51 | 71 |
| 3 | 16 | 31k | 180k | 531 | 202 | 99 | 157 | 21 | 52 |
| 4 | 22 | 37k | 205k | 349 | 240 | 34 | 0 | 24 | 51 |
| 5 | 22 | 43k | 211k | 554 | 281 | 147 | 40 | 27 | 59 |
| 6 | 25 | 36k | 246k | 387 | 228 | 89 | 0 | 22 | 48 |
| 7 | 15 | 15k | 137k | 269 | 89 | 112 | 0 | 27 | 41 |
| 8 | 17 | 17k | 142k | 444 | 103 | 237 | 42 | 16 | 46 |
| 9 | 16 | 17k | 172k | 305 | 109 | 151 | 0 | 16 | 29 |
| verify | | | | 269 | 0 | 243 | 0 | 0 | 26 |

`b1`, Webster; "Model" includes the master:

| Fork | Turns | Output | Peak context | Window | Model | Test runs | Slot wait | Fixer | Other |
|---|---|---|---|---|---|---|---|---|---|
| cards 1–4 | 30 | 86k | 361k | 1491 | 552 | 198 | 542 | 90 | 109 |
| cards 5–6 | 29 | 59k | 310k | 1585 | 374 | 283 | 775 | 63 | 90 |
| cards 7–9 | 18 | 35k | 276k | 757 | 203 | 319 | 121 | 60 | 54 |
| verify | | | | 265 | 8 | 151 | 82 | 0 | 24 |

## Per card

Every card of every Weaver run took one attempt and no ladder climb.
Each cell is turns / test calls, with failed test calls in brackets.
A Weaver card's figures are its whole batch session's.
A Webster card's run from the previous card's commit to its own, so they leave out the fork's opening and closing turns.

| Card | `b1` | `b2` | `b3` | `b4` |
|---|---|---|---|---|
| 1 | 11 / 2 | 31 / 6 (2) | 23 / 7 (2) | 34 / 11 (4) |
| 2 | 3 / 2 | 17 / 6 | 25 / 7 (1) | 23 / 8 (2) |
| 3 | 4 / 2 | 22 / 7 (1) | 19 / 7 (1) | 16 / 5 |
| 4 | 4 / 2 | 29 / 7 (3) | 25 / 10 (3) | 22 / 6 |
| 5 | 16 / 3 (1) | 19 / 6 | 23 / 6 | 22 / 5 |
| 6 | 3 / 2 | 27 / 6 (2) | 25 / 6 (2) | 25 / 5 |
| 7 | 7 / 2 | 18 / 5 | 20 / 5 | 15 / 5 |
| 8 | 4 / 3 | 26 / 5 | 28 / 6 (1) | 17 / 5 |
| 9 | 3 / 3 (1) | 20 / 6 (1) | 18 / 7 | 16 / 6 |

## Context

"Skills" is the tokens a session's skill loads added.
"Code read" is the tokens added by code reads and searches.
"Read again" is the part of the file reads that hit a file an earlier batch had already read.

| Batch | `b2` start / skills | peak | code read / again | `b3` start / skills | peak | code read / again | `b4` start / skills | peak | code read / again |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 16k / 11k | 341k | 154k / 0 | 16k / 10k | 350k | 150k / 0 | 15k / 10k | 261k | 159k / 0 |
| 2 | 16k / 11k | 194k | 87k / 59k | 16k / 10k | 227k | 120k / 86k | 15k / 11k | 159k | 98k / 2k |
| 3 | 16k / 11k | 241k | 95k / 92k | 16k / 10k | 265k | 90k / 85k | 15k / 12k | 180k | 84k / 44k |
| 4 | 16k / 10k | 267k | 75k / 20k | 16k / 11k | 309k | 91k / 52k | 15k / 11k | 205k | 100k / 0 |
| 5 | 16k / 10k | 253k | 86k / 35k | 16k / 11k | 261k | 78k / 27k | 15k / 11k | 211k | 92k / 0 |
| 6 | 16k / 10k | 251k | 102k / 22k | 16k / 11k | 306k | 128k / 33k | 15k / 11k | 246k | 166k / 1k |
| 7 | 16k / 11k | 198k | 73k / 26k | 16k / 10k | 204k | 86k / 37k | 15k / 10k | 137k | 81k / 2k |
| 8 | 16k / 10k | 176k | 51k / 5k | 16k / 12k | 216k | 74k / 12k | 15k / 11k | 142k | 79k / 11k |
| 9 | 16k / 12k | 217k | 102k / 77k | 16k / 10k | 191k | 72k / 49k | 15k / 10k | 172k | 103k / 26k |
| Total | skills 95k | | 825k / 336k | skills 94k | | 890k / 381k | skills 96k | | 962k / 85k |

Webster's forks inherit the master's skills, which the master loaded once (12k).

| `b1` fork | Start | Peak | Code read / again |
|---|---|---|---|
| cards 1–4 | 103k | 361k | 138k / 0 |
| cards 5–6 | 105k | 310k | 115k / 27k |
| cards 7–9 | 107k | 276k | 111k / 2k |

- A cold Weaver session starts 87k to 92k below a Webster fork.
- 11-28's Weaver batches of three cards peaked up to 401k; one-card batches on Sonnet peaked up to 261k.
- The Haiku runs read already-read files again four times as much as `b4`.

### Haiku and the 100k line

All 18 Haiku batches passed 100k context, so there are no batches under it to compare against.
Haiku's price per token is five times higher on a call whose prompt exceeds 100k, so the comparison is by call:

| Run | Calls up to 100k | their cost | Calls over 100k | their cost | the same calls at the lower price |
|---|---|---|---|---|---|
| `b2` | 58 | $0.11 | 151 | $4.15 | $0.83 |
| `b3` | 55 | $0.11 | 151 | $4.90 | $0.98 |

A Haiku session's peak is the sum of what it starts with, loads, reads and writes.
Averaged over `b2`'s nine batches:

| Part | Tokens |
|---|---|
| Start | 16k |
| Skills | 11k |
| Plan, rules and run records | 37k |
| Code | 92k |
| Test output and edit results | 5k |
| Its own output, kept in context | 77k |

The first three alone are 64k.
Staying under 100k leaves 36k for code and output together, against 169k used.

## Cost

Counted from the session transcripts, subagents included, one count per message,
at the prices in `claudeengine/pricing.go`.

| Run | Implementer sessions | Cache write | Cache read | Output | Implementer dollars | Fixer dollars | Total |
|---|---|---|---|---|---|---|---|
| `b1` | master and three forks | 833k | 20.4M | 185k | $9.12 | $1.59 | $10.72 |
| `b2` | 9 | 2.07M | 33.0M | 694k | $4.25 | $1.66 | $5.91 |
| `b3` | 9 | 2.61M | 35.1M | 829k | $5.01 | $2.28 | $7.29 |
| `b4` | 9 | 1.63M | 23.8M | 247k | $11.29 | $1.99 | $13.28 |

- One card per batch did not make Sonnet cheaper:
  `b4` cost 24% more than `b1`, and 17% more than 11-28's three-batch Weaver run.
- The saving in `b2` and `b3` is Haiku's price.

## Quality

One review per result: a `sonnet[medium]` reviewer with the code lens fan over the commits above the base,
with the archived decision record and plan as the answer key, under the same rubric text.

| Run | Blocking | Medium | Low | Nit | Total | Commits | Departure trailers |
|---|---|---|---|---|---|---|---|
| `b1` | 1 | 8 | 8 | 0 | 17 | 12 | 0 |
| `b2` | 3 | 13 | 8 | 1 | 25 | 14 | 3 |
| `b3` | 3 | 11 | 11 | 1 | 26 | 13 | 0 |
| `b4` | 1 | 7 | 8 | 7 | 23 | 12 | 0 |

Commit `81f3798b9` last held this study's reviews, under `docs/research/weaver-bench-revised-reviews/`.

- Webster and both Haiku results wake the watch loop with no one-second floor, which is blocking in all three.
- All four lose a failed server start's error and leave a stale promote untested.
- The Haiku results alone share a busy loop in the page when the board file is absent.
- `b4`'s one blocking finding is repeated literals.

## What would make `haiku[medium]` fast

A fair rerun on an idle machine is **not needed for the verdict**.
It would remove the slot waits and shorten the test runs, but not the model calls,
and on model calls alone `haiku[medium]` was 20 minutes behind `sonnet[medium]` and 28 behind Webster.
With waits already taken out it was the slower by 33 and 55 minutes.
This rests on one run, and on the API's speed that morning.

What would change the result, in order of what the figures point at:

1. **Less output per card.**
   Most of Haiku's output is not code, and it costs both model time and context.
   `haiku[high]` writes more still, so a higher effort is the wrong direction.
2. **Smaller reads per batch.**
   Code and plan records are most of what a session loads.
   Narrower cards, or a card that names the spans it needs, would move calls under 100k.
3. **Fewer tests per batch.**
   Test runs are a quarter to a third of each Weaver row, whatever the model.
4. **An idle machine or more test slots**, which helps every implementer alike.

Rerun after a change of the first two kinds, `haiku[medium]` against `sonnet[medium]`, two runs at once.
