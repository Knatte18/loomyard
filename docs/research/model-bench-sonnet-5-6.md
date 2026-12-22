# Sonnet 5.6 against Sonnet 5.5 on speed, quality and fan-out

```yaml
date: 2026-12-22
commit: 0312ee037
by: model-bench-sonnet-5-6, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Should lym's Sonnet roles take `claude-sonnet-5-6` or stay on `claude-sonnet-5-5`?
Both models wrote and reviewed one landed task, `spawn-fits-window`, from the same commit at `medium` effort.
Each figure below rests on **a single session per model and round**.

## Answer

- **Speed: 5.6 was faster in both rounds.**
  It wrote the change in 303 s against 366 s, and reviewed in 165 s against 213 s.
  It wrote 175 output tokens a second against 133 as writer, and 174 against 165 as reviewer.
  About 27 s of the 5.5 review was a `go build` and `go vet` that 5.6 did not run.
- **Quality: 5.6 was better in both rounds, by the blind judges.**
  The write judge would rather land the 5.6 change, at about 70 % confidence.
  The 5.5 change can hold a launch that never fits, and skips the first launch of a run.
  The review judge would rather hand on the 5.6 review, at about 80 %.
  It found two medium-impact problems, 5.5 found one of those two, and neither review held an outright false finding.
- **Fan-out: both used the fan correctly.**
  Each started all three lens forks in one message, ran them at the same time, waited for all three and used every one.
  Neither tripped the fork audit.
  The fork on 5.6 found the missing floor in the fit check; the same lens on 5.5 did not.
- **Cost: equal as writer, higher as reviewer.**
  At the cache prices the sessions used, writing cost $1.26 on 5.6 and $1.27 on 5.5.
  Reviewing cost $1.22 against $0.93, 32 % more, since 5.6 read more code before its fan.

Neither written change is ready to land, and neither has been tested.

## Recommendation

| Role | Recommendation | Basis |
| --- | --- | --- |
| Darn writer | Take 5.6 | Single sample: faster, same cost, better change. |
| Code-Review reviewer | Take 5.6 | Single sample: faster and found the problem 5.5 missed, for about $0.30 more a round. |
| Implementer | Take 5.6 | Not measured; inferred from the writer round, whose work is nearest. |
| Fixer | Take 5.6 | Not measured; inferred from both rounds, and the weakest of the four. |

The `sonnet` alias in the model registry names no version.
A role on that alias needs no change to follow the newest model.
A role that should stay on 5.5 must name `claude:claude-sonnet-5-5`.
Nothing here ranks Sonnet against Opus.

## Round 1: writing the change

Both sessions got the same prompt, [prompt.md](model-bench-sonnet-5-6/write/prompt.md), and started in the same second.
It is the darn writer's prompt with every test, gate and subagent step removed.

| Measure | Sonnet 5.5 | Sonnet 5.6 |
| --- | --- | --- |
| Prompt to finish | 366.2 s | 303.2 s |
| Time to first tool call | 1.4 s | 1.2 s |
| Model's own time | 281.1 s | 249.0 s |
| Output tokens a second, own time | 132.7 | 175.1 |
| Model calls / tool calls | 48 / 99 | 23 / 114 |
| Input tokens | 98 | 48 |
| Cache write tokens | 135,816 | 202,478 |
| Cache read tokens | 5,522,659 | 3,141,615 |
| Output tokens, thinking included | 37,289 | 43,595 |
| Largest context | 161,569 | 228,800 |
| Dollars, cache writes at the 1-hour price | 1.47 | 1.56 |
| Dollars, cache writes at the 5-minute price | 1.27 | 1.26 |
| Files changed, lines added | 19, 303 | 22, 405 |

5.6 sent more tool calls in each message, so it needed half the model calls and read less cache.

The judge's scores, out of 10:

| | Sonnet 5.5 | Sonnet 5.6 |
| --- | --- | --- |
| Correctness | 5 | 7 |
| Completeness | 6 | 7 |
| Economy | 7 | 6 |
| Tests | 6 | 6 |
| Work before landing | about half a day | one to two hours |

- **5.5, defects.**
  A session whose own rate passes the bound is refused even on an empty account, rated high.
  The estimate adds up every session of a row and charges the sum to each launch, rated medium.
  The first launch of a run started from a reservation is never judged, rated medium.
  The card fixer is not wired.
- **5.6, defects.**
  The expected time replaces the one-hour forecast instead of adding to it.
  A short session can so be admitted where the old rule refuses.
  A refused launch drops its run's reservation, which the judge suspects can let further runs onto the account.
  No test covers the new forecast arithmetic, which is the core of the change.
- **Both break the file-length check.**
  Each adds lines to `internal/shuttleengine/run.go` and `internal/loomcli/wiring.go`,
  which stood exactly at their listed limits, 1983 and 1706 lines.
  I confirmed the limits and lengths at the base commit; the check itself was not run.
- Both descriptions were accurate, by the judge.

**The diffs have not been tested.**
[sonnet-5-5.diff](model-bench-sonnet-5-6/write/sonnet-5-5.diff) and [sonnet-5-6.diff](model-bench-sonnet-5-6/write/sonnet-5-6.diff)
apply on `0312ee037`, so their tests can run later.

## Round 2: reviewing with a fan

Both pairs stood on the same code, the base with the earlier bench's `round-1.diff` applied, commit `c06e3ae0b`.
Each ran the Code-Review row once with the `review-code` fan and stopped before the fixer.

| Measure | Sonnet 5.5 | Sonnet 5.6 |
| --- | --- | --- |
| Prompt to finish | 212.9 s | 165.2 s |
| Time to first tool call | 1.3 s | 1.3 s |
| Reviewer's own time | 168.2 s | 160.6 s |
| Output tokens a second, reviewer | 164.7 | 173.5 |
| Output tokens a second, reviewer and forks | 154.7 | 161.1 |
| Model calls / tool calls, with forks | 19 / 45 | 21 / 50 |
| Input tokens, with forks | 46 | 50 |
| Cache write tokens, with forks | 146,106 | 200,324 |
| Cache read tokens, with forks | 1,934,877 | 2,748,017 |
| Output tokens, with forks | 36,746 | 44,836 |
| Largest context | 154,243 | 199,316 |
| Dollars, cache writes at the 1-hour price | 1.15 | 1.53 |
| Dollars, cache writes at the 5-minute price | 0.93 | 1.22 |

### The fan

| | Sonnet 5.5 | Sonnet 5.6 |
| --- | --- | --- |
| Lenses asked for | 3 | 3 |
| Forks started | 3, in one message | 3, in one message |
| Most at once | 3 | 3 |
| First fork starts after the prompt | 108 s | 36 s |
| Fork times, correctness / affected-set / scope | 28 / 30 / 11 s | 40 / 44 / 36 s |
| Waited for all forks | yes | yes |
| Forks the review never used | 0 | 0 |
| Fork audit failure | none | none |
| Forks' share of the cost, 5-minute price | $0.21 | $0.35 |

- Fork starts were spread over 13 to 14 s in both, since each fork begins as its call is written.
- The 5.5 review took four of its five findings from forks, and the 5.6 review six of its eight.
  The rest came from the reviewer itself.
- The 5.5 scope fork gave nothing the correctness fork had not also raised.
  The 5.6 scope fork alone found that one runner sets no estimate.

### What the reviews found

| | Sonnet 5.5 | Sonnet 5.6 |
| --- | --- | --- |
| Verdict | approved | blocking |
| Findings | 5 | 8 |
| Valid, medium impact | 1 | 2 |
| Valid, low impact | 3 | 6 |
| Holding only in part | 1 | 1 |
| False | 0 | 0 |
| Known problems raised, of 12 | 3 | 6 |

The one finding of 5.6 that holds only in part is one of its two of medium impact.

- **5.6 alone** found that the fit check refuses a session too large for an empty account.
  This is the defect the landed change went on to fix, and the one Sonnet 5.5 also missed in `sonnet-fan-bench`.
- **5.5 alone** found that a history file that does not decode is never repaired, a low-impact problem.
- **Both** found that the first launch of a run is not judged by its expected time.
- The judge held 5.6's blocking verdict to be the better call, though its lead finding overstates the case.
  5.6 called the wait endless.
  This judge found it ends once the account's measured rate lapses, an hour by default;
  the judge of `sonnet-fan-bench` accepted it as endless.
  I did not settle which is right.
- The known problems were matched after the judge had written its verdict, which its transcript confirms.
  Four of the twelve were raised by neither review, all of low impact.

## Method

- **Pairs.** One pair per model, made with `lym fabric add` and set to the base, with `docs/research` taken off the disk.
  The pairs' trees and records matched, but for their own names.
- **Start.** The sessions of a round started together, and at the same time as the two Opus sessions of a sibling bench.
  No session was queued, and none was run again.
- **Models.** Every transcript, forks included, shows only the model asked for, at `medium`.
- **Isolation.** I searched every tool call of both rounds, forks included.
  None read a later commit, another branch, `docs/research` or another pair, and none ran a test.
- **Judges.** One `claude-fable-5-2` session at `medium` per round read the two outputs as A and B in random order;
  [key.md](model-bench-sonnet-5-6/key.md) holds the mapping.
  Each took four to five minutes and read the code it cites.
- **Measures.** [measure.jq](model-bench-sonnet-5-6/measure.jq) reads the transcripts, with messages deduplicated by id.
  Times start at the task prompt, after the turn that only loads skills.
  A fork's transcript repeats its parent's message, which is counted once, in the parent.
- **Prices.** Both models cost 2 / 4 / 0.10 / 10 dollars per million tokens,
  for input / 1-hour cache write / cache read / output.
  Every session wrote the 5-minute cache instead, so the second figure prices those writes at 2.50.
- **Load.** The machine's one-minute load average was 2.4 when round 1 started and 6 to 11 as its sessions ended,
  and 1.7 at the start of round 2 and 4 to 6 at its end.

## Limits

- One session per model and round, on one task: a repeat could change the order, on quality most of all.
- The reviewers were told to run no test, and builds only on named packages.
  5.5 used that leave and 5.6 did not, so their times differ by more than the model.
- The judges ran nothing, so each defect in the written changes is read from the code.
- The writers ran without tests, gates or subagents, so a whole run with its fix rounds may order the models differently.
- The implementer and fixer roles were not run at all.

## Follow-ups

- Run the tests of both diffs, to confirm the file-length failure and find what the judge could not see.
- Add a `claude-sonnet-5-6` row to the price table in `internal/shuttleengine/claudeengine/pricing.go`.
  Its `claude-sonnet-5-5` row prices cache reads at 0.20, against the 0.10 used here.
- Repeat the review round on a second input before relying on the reviewer result, since one finding decides it.
- Run a fixer round on both models, the role this bench says least about.

## Files

[model-bench-sonnet-5-6/](model-bench-sonnet-5-6/) holds the data:

- `write/`: the prompt, both diffs and descriptions, the figures, and the judge's prompt and verdict.
- `review/`: both reviews with their lens reports and usage records, the figures, the judge's prompt and verdict,
  the known problems and their matching.
