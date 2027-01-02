# Sonnet 5.6 against Opus 5.6 as the Code-Review reviewer

```yaml
date: 2027-01-02
commit: 0018772e8
by: sonnet-5-6-review-bench, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the code reviewer of darn profile `light` is now Sonnet,
  and so is that of the darn profile `lean`, where the study advised Opus.
  Whether later bug fixes trace to such changes more often than before is not yet known.
```

Is `claude-sonnet-5-6` good enough as the Code-Review reviewer, and what does it save?
Twelve recorded first rounds on `opus[medium]` were each replayed once on `sonnet[medium]`, and both reviews were judged blind.
Twelve changes give a direction and no proof.

## Answer

- **Sonnet costs 48 % of Opus.** The twelve rounds cost $12.67 against $26.61.
- **Sonnet finds less.** Opus raised all 14 valid medium defects.
  Sonnet raised 7 of them in full and 2 in part, missed 5, and raised none that Opus lacked.
  Neither model raised a defect the judges rated high.
- **The misses are mild.** None of the five loses work or data, one would likely fail an existing test before landing,
  and the judges call four of them small to mend, or small to medium.
- **Noise is no problem.** Sonnet raised one false finding in 39, Opus none in 46.

## Recommendation

**Sonnet for `light` only.**

| Profile | Recommendation | Why |
| --- | --- | --- |
| `light` | Sonnet | It saves about $1.15 a run, 4.4 % of all spend. Six changes held two medium defects that Sonnet missed: one an existing test likely shows, one seldom met and small to mend. |
| `solid` | Opus | It would save 11.7 % of all spend, but Sonnet missed three medium defects whole and two in part on six changes. Mending those later costs more than the $7.73 saved on the six. |

The case for `light` is narrow.
Sonnet found neither of the two medium defects there, and six changes cannot tell how often a worse one comes.
The saving on the six was $6.21, and a mean `light` run costs $5.64,
so one later fix run for each six changes uses up most of it.
Sonnet pays because such a defect is often never met, or is stopped by a gate first.
The choice is one setting and is easily turned back.
If later bug fixes are traced to `light` changes more often than before, turn it back.

**The planned darn profile `lean`, a Sonnet writer and one plain review round: Opus.**
This bench did not measure it, so this is a judgment.
Every change here had an Opus writer, and every Sonnet review had three lens forks or more.
In `lean` the reviewer is the only Opus session that reads the code, and it reads it once with no forks.
The price of keeping it is small: profile `driver`, which also reviews with no lenses, pays $1.59 a run for its Opus reviewer.
At the ratio found here, Sonnet would save about $0.83 of that.

## Valid high and medium defects

No defect was rated high, so every count is of medium ones.

| Change | Profile | Band | Opus | Sonnet, full / part | Only Opus |
| --- | --- | --- | --- | --- | --- |
| `window-test-wait-delay-short` | light | small | 0 | 0 / 0 | 0 |
| `cleanup-lists-emptied-runs` | light | small | 0 | 0 / 0 | 0 |
| `verify-pass-over-edited-tree` | light | middle | 1 | 0 / 0 | 1 |
| `report-wake-mean-empty` | light | middle | 0 | 0 / 0 | 0 |
| `drift-await-stuck-half-write` | light | large | 1 | 0 / 0 | 1 |
| `architecture-glossary` | light | large | 0 | 0 / 0 | 0 |
| `run-dir-sweep-anywhere` | solid | small | 1 | 0 / 0 | 1 |
| `landing-old-faults` | solid | small | 0 | 0 / 0 | 0 |
| `autorun-misses-c-followup-5a0578` | solid | middle | 1 | 0 / 1 | 0 |
| `python-fixture-named-test` | solid | middle | 0 | 0 / 0 | 0 |
| `rename-type-and-its-member` | solid | large | 3 | 3 / 0 | 0 |
| `farm-nuget-stale-restore` | solid | large | 7 | 4 / 1 | 2 |
| **Light** | | | 2 | 0 / 0 | 2 |
| **Solid** | | | 12 | 7 / 2 | 3 |
| **All** | | | 14 | 7 / 2 | 5 |

Sonnet raised no such defect alone on any change.

## What Sonnet missed, and what it would have cost

Each row is the judge's assessment of the defect had it landed.

| Change | Defect | Cost if landed | Shown by | Mending later |
| --- | --- | --- | --- | --- |
| `verify-pass-over-edited-tree` | A batch gate that rewrites a tracked file records no pass, so an unchanged batch is gated twice. Sonnet considered the general case and dismissed it. | One more full gate on some rebuilt batches; no wrong code lands | An existing tier1 test in `internal/loomcli`, likely at the landing gate | Medium |
| `drift-await-stuck-half-write` | After a hand edit of the drift records the run ends as failed, where the `amend --restore` its message names is refused. | The run stands until someone restores two files with git; seldom | Nothing until a run meets it, then a failed run | Small |
| `run-dir-sweep-anywhere` | One kept folder without a `run.json` turns each lookup of a strand with no run record into an error. | Sending to, interrupting or resuming such a strand is refused; only where the run folder holds foreign or old folders | No gate; the first such call, with a message that names the wrong cause | Small |
| `farm-nuget-stale-restore` | A `;`, `&`, bar or `)` in a call's raw arguments hides the properties after it. | A package is not sent and the farm run is red | No existing test; a later farm run | Small to medium |
| `farm-nuget-stale-restore` | A lock file counts as whole after the project gains a target framework. | Its packages are not sent and the farm run is red; the old code did the same | The first farm run after the edit | Small |

The two it raised in part:

- `autorun-misses-c-followup-5a0578`: a harmless tool grant or permission mode halts a landing for the operator.
  Sonnet named the permission mode and dismissed the tool grant.
  It costs waiting time only, the first such landing shows it, and mending is small.
- `farm-nuget-stale-restore`: a package version raised in an outer shared file goes unseen when the inner file imports it in one unquoted form.
  Sonnet named the dropped import, but not this form.
  It costs red farm runs until someone restores by hand, no gate shows it, and mending is small.

A gate would likely have caught one of the seven.
The others show themselves as a failed or halted run once somebody meets them.

## All findings

| | Opus | Sonnet |
| --- | --- | --- |
| Findings | 46 | 39 |
| Valid, medium | 14 | 7 |
| Valid, low | 32 | 31 |
| False | 0 | 1 |

The counts are of findings as each review wrote them, rated one by one.
Sonnet's count of 7 includes one finding that the table of defects counts twice, in full for one defect and in part for another.
Its part of the `autorun-misses-c-followup-5a0578` defect was rated low by itself.

The false finding blamed `drift-await-stuck-half-write` for a failed test in a package the change does not touch.
Sonnet rated it BLOCKING, so a live run would have sent a fixer after it.

Sonnet's verdict was milder on two changes:
it approved `verify-pass-over-edited-tree` and `farm-nuget-stale-restore`, where Opus wrote BLOCKING.

## Cost, tokens and time

Dollars and tokens come from each session's usage record, forks included.
Fresh tokens are input, cache write and output.

| Change | Opus $ | Sonnet $ | Opus s | Sonnet s | Opus fresh / cache read | Sonnet fresh / cache read |
| --- | --- | --- | --- | --- | --- | --- |
| `window-test-wait-delay-short` | 1.12 | 0.62 | 286 | 143 | 123k / 1.20M | 130k / 1.09M |
| `cleanup-lists-emptied-runs` | 1.62 | 0.67 | 342 | 216 | 186k / 1.86M | 146k / 1.44M |
| `verify-pass-over-edited-tree` | 2.86 | 0.94 | 375 | 354 | 301k / 4.20M | 202k / 2.08M |
| `report-wake-mean-empty` | 1.52 | 0.77 | 798 | 259 | 168k / 2.09M | 157k / 1.97M |
| `drift-await-stuck-half-write` | 2.50 | 1.36 | 290 | 461 | 284k / 2.31M | 259k / 3.56M |
| `architecture-glossary` | 2.15 | 1.20 | 285 | 314 | 262k / 2.24M | 247k / 3.23M |
| `run-dir-sweep-anywhere` | 2.13 | 0.98 | 202 | 199 | 235k / 2.50M | 201k / 2.31M |
| `landing-old-faults` | 1.65 | 0.86 | 199 | 227 | 183k / 2.04M | 181k / 2.14M |
| `autorun-misses-c-followup-5a0578` | 2.27 | 1.21 | 535 | 390 | 539k / 1.61M | 469k / 2.45M |
| `python-fixture-named-test` | 1.93 | 1.16 | 311 | 256 | 222k / 1.51M | 229k / 2.45M |
| `rename-type-and-its-member` | 3.82 | 1.55 | 349 | 290 | 404k / 4.20M | 302k / 3.48M |
| `farm-nuget-stale-restore` | 3.04 | 1.36 | 363 | 298 | 319k / 2.36M | 259k / 2.52M |
| **Light** | 11.77 | 5.56 | 2376 | 1747 | | |
| **Solid** | 14.84 | 7.11 | 1959 | 1660 | | |
| **All** | 26.61 | 12.67 | 4335 | 3407 | 3.23M / 28.1M | 2.78M / 28.7M |

Sonnet reads and writes about as many tokens as Opus; what it saves is the price of a token.
It took 57 minutes against 72.
One Opus round of 798 seconds makes up much of that gap: without that change it is 52 minutes against 59.

### Share of the whole spend

The cost report for runs landed from 2026-12-27 to 2027-01-02 gives $4,838 in all.
The reviewer with its forks is $1,508 of it, 31 %.
The split by profile sums the reviewer's usage records of the same runs.

| Reviewer moved to Sonnet | Runs | Reviewer spend | Reviewer a run | Saved | Share of all spend |
| --- | --- | --- | --- | --- | --- |
| `light` | 186 | $407 | $2.19 | $215 | 4.4 % |
| `solid` | 259 | $1,086 | $4.19 | $566 | 11.7 % |
| Both | 445 | $1,493 | $3.35 | $781 | 16.1 % |

The saving applies the bench's ratio for each profile, 47 % and 48 % of the Opus cost, to every review round.
It leaves out what a changed review does to the rounds and fixers after it.

## Light against solid, and small against large

- **Profile.** On `solid` Sonnet raised 7 of 12 in full, and on `light` 0 of 2.
  Two defects are too few to say that it reviews `light` worse.
  What differs is the stake: `light` changes held 2 medium defects in six, and `solid` changes 12.
- **Size.** Sonnet's seven full catches are all on the two largest `solid` changes, where there was most to find.
  On the ten other changes Opus raised four medium defects, and Sonnet raised one of them, in part.
- **Price.** The ratio is the same for both profiles.

## The twelve changes

The list was fixed before any Sonnet round ran.

| Change | Profile | Size band | Changed lines | Opus BLOCKING / MEDIUM / lower |
| --- | --- | --- | --- | --- |
| `window-test-wait-delay-short` | light | small | 5 | 0 / 0 / 0 |
| `cleanup-lists-emptied-runs` | light | small | 49 | 0 / 1 / 0 |
| `verify-pass-over-edited-tree` | light | middle | 81 | 1 / 0 / 2 |
| `report-wake-mean-empty` | light | middle | 66 | 0 / 0 / 0 |
| `drift-await-stuck-half-write` | light | large | 314 | 1 / 1 / 3 |
| `architecture-glossary` | light | large | 1563 | 0 / 0 / 2 |
| `run-dir-sweep-anywhere` | solid | small | 131 | 0 / 2 / 2 |
| `landing-old-faults` | solid | small | 71 | 0 / 0 / 0 |
| `autorun-misses-c-followup-5a0578` | solid | middle | 349 | 1 / 2 / 4 |
| `python-fixture-named-test` | solid | middle | 360 | 0 / 0 / 5 |
| `rename-type-and-its-member` | solid | large | 765 | 0 / 5 / 3 |
| `farm-nuget-stale-restore` | solid | large | 902 | 1 / 6 / 4 |

The severities are the Opus reviewer's own, not a judge's.

The rule:

1. The candidates are the darn runs of profile `light` or `solid` that landed from 2026-12-27 to 2027-01-02
   and have a recorded first Code-Review round.
   Each of the 442 whose reviewer session is recorded ran it on `claude-opus-5-6`.
2. A candidate stays only when its reviewer read every piece of the round's diff whole,
   since the reviewed commits are gone and the diff is what rebuilds the code.
   That leaves 116 `light` and 154 `solid` runs.
3. Each profile's runs are sorted by the lines the round's diff adds and removes, and cut into three bands of equal count.
   The bands are 3 to 65, 65 to 142 and 146 to 2421 lines for `light`,
   and 8 to 297, 307 to 704 and 708 to 9955 for `solid`.
4. The two runs of each band with the lowest `sha256("sonnet-5-6-review-bench:select:<slug>")` are taken.
5. At least three of the twelve must be runs whose Opus round raised nothing BLOCKING or MEDIUM.
   The draw gave five, so nothing was swapped.

## Method

It is the method of `sonnet-fan-bench`, whose report `git show 068ad5d35:docs/research/sonnet-fan-bench.md` prints.

- **Code.** Each change was rebuilt from the diff pieces in the Opus reviewer's transcript, on the round's merge base.
  Every piece applied, and every changed file matches the hash the diff states for it, on all twelve.
  The rebuilt code stood as one commit that carries the original commit messages with their trailers.
- **Replay.** Each Sonnet round was the real review row, driven once with `lym loom step` in a worktree pair of its own.
  The pair held the run's records as they stood when round 1 started, with the same focus file.
  The reviewer was set to `sonnet[medium]` in the pair's local config alone.
  The same three lenses ran as in the Opus round, and as many forks: three, and five on `autorun-misses-c-followup-5a0578`.
  The run stopped before the fixer, and at most three rounds ran at once.
- **Judging.** One fresh `opus[medium]` subagent a change judged both reviews as A and B.
  Worktree names and commit hashes were made alike in both first.
  The judge checked each finding against the code, rated it by what it would cost had it landed, and matched the two reviews.
- **One round run again.** The first round of `window-test-wait-delay-short` read a commit without its original message,
  and both its findings were about the missing trailers.
  That was the bench's fault, so the round was run again on the right message, and the first review is not used.
  It cost $0.67, which no figure here includes.

## Limits

- One round a change and model: each round is one draw, and another draw can find more or less.
- Two medium defects on `light` carry that half of the recommendation.
- The judge runs on the same model as one of the two reviewers, and may find that model's reasoning more convincing.
  No second judge checked it.
- The judges were told no model, but the worktree they read the code in had Sonnet in its name.
  Nothing tied that name to A or B.
- The Sonnet rounds ran the review prompt of 2027-01-02, the Opus rounds that of their own day.
  The differences are in how a fix is worded and where forks put trial files,
  and for the changes from before 2026-12-29 one more rule about added `PATTERN` entries.
- Some commits the records name did not exist in the rebuilt worktrees,
  and the worktree's name was no board entry, so Sonnet could not look the entry up. The decision record holds its text.

## Files

[model-bench-sonnet-opus-5-6-review/](model-bench-sonnet-opus-5-6-review/) holds one folder a change:
`opus-review.md` and `sonnet-review.md`, both sessions' usage records, and the judge's `verdict.md`.
[key.md](model-bench-sonnet-opus-5-6-review/key.md) maps each verdict's A and B to the model.
This folder departs from the index's rule that a study commits no raw data, since this study was asked to keep its data.
