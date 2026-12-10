# The Discussion, Plan and Code-Review lens fans on Sonnet against Opus

```yaml
date: 2026-12-10
commit: 0db4cff39
by: sonnet-fan-bench, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Can the review fans of Discussion, Plan and Code-Review run on Sonnet instead of Opus and still find what Opus finds?
An earlier reading found a single Sonnet reviewer finds less than Opus;
this bench asks whether the fan, with its lenses, makes up for it.
Six first rounds were replayed on `claude-sonnet-5-5` at medium effort, each with its full lens fan,
and compared with the recorded `opus[medium]` round on the same input.

## Answer

- **Sonnet found about half of what Opus found, on every perch.**
  Of the valid high- or medium-impact defects the Opus rounds raised, the Sonnet rounds also raised
  2 of 4 on Code-Review, 12 of 23 on Discussion-Review and 7 of 13 on Plan-Review.
  Sonnet raised 4 such defects that Opus did not: none on Code-Review, 3 on Discussion-Review, 1 on Plan-Review.
- **Sonnet missed the most serious code defect on both Code-Review inputs.**
  On `spawn-fits-window` it named the endless wait for a session that never fits, then set the case aside as handled;
  on `sensitive-path-commit-guard` it missed that a secret added and deleted inside one batch passes the net diff.
  `arras-code-perch-yield` rates both of these high.
  It did find the other high-impact defect there, the recovery route that keeps the secret.
- **Sonnet found 5 of the 6 high-impact defects the judges counted.**
  It missed one on the `push-retry-not-halt` record: the driver cannot hold the run lock between steps.
- **No Sonnet finding was judged false.**
  The gap is in what Sonnet does not raise, not in noise.
- **Sonnet cost 37% to 53% of the Opus round where both are priced, and took 56% to 87% of the time.**
  One Sonnet Discussion round tripped the fork audit and failed its row after writing the review,
  which in a live run is a halt to settle.

## Recommendation

| Perch | Recommendation | Why |
| --- | --- | --- |
| Discussion-Review | Opus | Sonnet raised 12 of the 23 high- or medium-impact defects Opus raised; on `push-retry-not-halt` it raised 8 of 16 and missed a high-impact one. |
| Plan-Review | Opus | Sonnet matched Opus on `push-retry-not-halt`, 6 of 8 with both high-impact defects, but raised 1 of 5 on `raddle-recipe`. |
| Code-Review on darn | Opus | Sonnet missed the most serious defect on both inputs; the saving is about $2 a round. |

No further bench is proposed: Opus raised more high- or medium-impact defects on all six inputs,
and the gap is too wide for a larger sample to close.
`arras-code-perch-yield` found the arras and tapestry Code-Review reviewer already on Sonnet;
the two darn inputs here suggest that seat loses defects too, which this bench did not test on arras runs.

## Inputs

| Input | Perch | Run | Opus round | Sonnet round |
| --- | --- | --- | --- | --- |
| code-spawn-fits-window | Code-Review | darn, `solid`, landed 2026-12-05 | `opus[medium]`, 2026-12-05 | 2026-12-10 |
| code-sensitive-path-commit-guard | Code-Review | darn, `light`, landed 2026-11-17 | `opus[medium]`, 2026-11-17 | 2026-12-10 |
| discussion-push-retry-not-halt | Discussion-Review | tapestry, `solid` | `opus[medium]`, 2026-11-27 | 2026-12-10 |
| plan-push-retry-not-halt | Plan-Review | tapestry, `solid` | `opus[medium]`, 2026-11-27 | 2026-12-10 |
| discussion-raddle-recipe | Discussion-Review | tapestry | `opus[medium]`, 2026-11-05 | 2026-12-10 |
| plan-raddle-recipe | Plan-Review | tapestry | `opus[medium]`, 2026-11-05 | 2026-12-10 |

The Code-Review inputs are darn runs from `arras-code-perch-yield`'s sample:
no arras or tapestry run there had an Opus Code-Review round, since that seat runs on Sonnet.
Only `push-retry-not-halt` in that study's plan-reviewed sample had a Discussion-Review round,
so `raddle-recipe`, an older tapestry run with all three perches, is the second Discussion and Plan input.

## Results

Defects and their impact are the blind judges' calls, under `arras-code-perch-yield`'s classes.
"Caught" counts an Opus defect Sonnet also raised, in full or in part.

| Input | Findings, Opus / Sonnet | High or medium defects, Opus / Sonnet | Opus's caught by Sonnet | Sonnet's alone |
| --- | --- | --- | --- | --- |
| code-spawn-fits-window | 7 / 9 | 1 / 0 | 0 of 1 | 0 |
| code-sensitive-path-commit-guard | 10 / 9 | 3 / 2 | 2 of 3 | 0 |
| discussion-push-retry-not-halt | 27 / 14 | 16 / 9 | 8 of 16 | 2 |
| plan-push-retry-not-halt | 19 / 15 | 8 / 5 | 6 of 8 | 0 |
| discussion-raddle-recipe | 20 / 21 | 7 / 6 | 4 of 7 | 1 |
| plan-raddle-recipe | 20 / 14 | 5 / 2 | 1 of 5 | 1 |

| Perch | Opus high or medium | Caught by Sonnet | Sonnet alone | High-impact caught |
| --- | --- | --- | --- | --- |
| Code-Review | 4 | 2 | 0 | 1 of 1 |
| Discussion-Review | 23 | 12 | 3 | 2 of 3 |
| Plan-Review | 13 | 7 | 1 | 2 of 2 |

The judges rated `spawn-fits-window`'s endless wait and `sensitive-path-commit-guard`'s net-diff miss medium;
`arras-code-perch-yield` rated both high.

What each round raised alone, as the judges name it:

- **code-spawn-fits-window**: Opus alone found that a session over the bound never fits even an idle fresh window,
  so it waits forever.
  Sonnet considered the case and dismissed it, since the forecast shrinks as the reset nears;
  a fresh window's forecast does not.
- **code-sensitive-path-commit-guard**: Opus alone found that the net-tree diff
  lets a secret added then deleted in one batch pass.
- **discussion-push-retry-not-halt**: Opus alone found the run-lock wait the driver cannot hold (high),
  a crash gap that loses an owed tip, the records commit reaching origin before the parent,
  a summary that never covers a waiting run, a teardown rule contradicting another decision,
  retry loops that break the push interval, a halt note written too early and two pushers on one beam parent.
  Sonnet alone found the protected-branch, archive and adopter-first push cases left without an owner,
  and a decision that removes the ledger entry another one keeps its interval in.
- **plan-push-retry-not-halt**: Opus alone found a pull request opened on a head origin lacks,
  and a window in which a running pusher sends an unheld commit.
- **discussion-raddle-recipe**: Opus alone found a second price table that loses the one-hour cache-write rate,
  a done mark that hides later halts, and no check that the parts carry every PATTERN change.
  Sonnet alone found that the board's draft rule makes the single-write release impossible.
- **plan-raddle-recipe**: Opus alone found a promote refused with the wrong way forward,
  a filed project with no type label, no check for an unknown decision id before the splice,
  and promoted tasks left unwritable under the new label rule.
  Sonnet alone found that the hub runner of `webstercli` records no session usage.

## Cost and time

Dollars are the sessions' own usage records, forks included.
The `raddle-recipe` Opus sessions predate per-session pricing and their transcripts are gone,
so only their tokens are known.
Fresh tokens are input, cache write and output.

| Input | Opus $ | Sonnet $ | Opus s | Sonnet s | Opus fresh / cache read | Sonnet fresh / cache read |
| --- | --- | --- | --- | --- | --- | --- |
| code-spawn-fits-window | 3.56 | 1.30 | 313 | 209 | 339k / 3.44M | 204k / 2.24M |
| code-sensitive-path-commit-guard | 3.05 | 1.63 | 378 | 275 | 267k / 4.09M | 240k / 2.95M |
| discussion-push-retry-not-halt | 5.84 | 2.23 | 531 | 295 | 527k / 6.57M | 287k / 4.75M |
| plan-push-retry-not-halt | 7.08 | 3.22 | 836 | 535 | 581k / 10.36M | 384k / 7.91M |
| discussion-raddle-recipe | unknown | 2.40 | 415 | 323 | 269k / 5.25M | 308k / 5.01M |
| plan-raddle-recipe | unknown | 5.34 | 677 | 587 | 391k / 8.79M | 477k / 16.98M |

On the four priced inputs Sonnet saved $11.15 of $19.53, 57%.
Its `raddle-recipe` Plan round read nearly twice the cache Opus read, and cost $5.34.

## Method

- **Replay.** Each Sonnet round is the real review row, driven once with `lym loom step` in its own bench pair,
  `sonnet-fan-bench-b1` to `-b6`, made with `lym fabric add` and never landed.
  The pair's records are the run's records at the commit that started the recorded round 1,
  with the round's seed focus as recorded, and its run directory renamed for the pair.
  The reviewer model was set to `sonnet[medium]` in the pair's local config layer,
  and the fan was the perch's round-1 fan:
  `review-code`, `review-discussion` and `review-plan`, the same lenses the Opus rounds ran.
  The step ended at the fixer row, so no fixer ran.
  The stencil pins were dropped, so the rounds ran today's stencils and lenses.
- **Code.** The Discussion and Plan rounds read the code at the run's base:
  `3fbf277ca` for `push-retry-not-halt`, from the round's commit trailer,
  and `f2ae537d9`, the last `main` commit before `raddle-recipe` started.
  The Code-Review rounds' branches were squashed on landing and their commits are gone.
  Their round-1 code was rebuilt from the diff pieces the Opus reviewer read, saved in its session's tool output,
  applied to the recorded merge base; every post-image blob matched the diff's index lines.
  Those diffs are kept as `round-1.diff` in the data.
- **Baseline.** Each Opus round is the archived `round-1-review.md` of the same perch.
  `raddle-recipe`'s first Plan-Review generation was archived to `plan-20261105T113820Z` when the plan was reset,
  and is the round this replay matches.
- **Judging.** One fresh `claude-sonnet-5-5` subagent per input at medium effort judged both reviews blind, as A and B.
  It classed each finding as `arras-code-perch-yield` does, rated each defect's impact,
  checked each claimed defect against the artifact and code, and matched findings across the two reviews.
- **The halted round.** The Sonnet Discussion round on `push-retry-not-halt` wrote its review,
  then failed the fork audit:
  its `bound-breaker` fork had pushed between two scratch repositories it created,
  and the audit could not place the destination.
  The row archived the review as `round-1-review-20261210T150130Z.md`; that review is the one judged.
  Its time and dollars come from its session record.

## Limits

- One round per input and model; a single round of either model can land anywhere in its own spread.
- One Sonnet judge per input, blind to the model but not checked by a second judge.
  The judges spent under 90 seconds and 17 tool calls each, so their checks of each claim were shallow.
- The Opus rounds ran the stencils and lenses of their own day, 2026-11-05 to 2026-12-05;
  the Sonnet rounds ran those of 2026-12-10.
  The fans held the same lenses, but their texts may differ.
- Opus rounds are not run again, so the comparison holds each model's luck in one draw.

## Files

[sonnet-fan-bench/](sonnet-fan-bench/) holds one folder per input:
`opus-review.md` and `sonnet-review.md`, both rounds' `*-usage.yaml`, the Sonnet `sonnet-session.json`,
the judge's `verdict.md`, and for Code-Review the rebuilt `round-1.diff`.
[key.md](sonnet-fan-bench/key.md) maps each verdict's A and B to the model.
