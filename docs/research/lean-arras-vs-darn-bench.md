# Lean arras against darn on two landed tasks

```yaml
date: 2026-12-09
commit: e49384891
by: lean-arras-vs-darn-bench, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Measured 2026-12-09.
`docs/research/tokens/spend-2026-12-02/report.md` puts the darn writer on Opus at about a quarter of a week's spend.
This bench asks whether the arras recipe under profile `lean` builds the same change for less,
at a quality as good.

## Answer

- **Lean arras cost more on both tasks, not less**: $5.23 against $3.38, and $7.06 against $3.61,
  1.5 and 2.0 times the darn writer.
  The one-shot Opus plan alone cost $2.76 and $3.80, 82% and 105% of the whole darn run.
- **It took 2.6 and 3.1 times as long**: 20m30s against 7m56s, and 32m31s against 10m31s.
- **Every result passed tier0 to tier2** of the packages it changed.
- **The blind review split one task each way.**
  On the report task it preferred darn, 28 to 24 of 40:
  lean arras changed the persisted batch state of both implementers to answer a report question.
  On the raddle task it preferred lean arras, 30 to 26, for its tests and for leaving filing alone;
  darn's result carried two MEDIUM defects there.
- **Lean arras is no fit as a cheaper darn** for tasks of 200 to 800 changed Go lines.
  Its plan writer spends about what the darn writer spends on the whole change,
  and Weaver and its gate fixer come on top.
  Neither task shows a kind of task where it wins on cost.
  Whether its plan buys quality on a task of many separate checks, as the raddle task is,
  would take more tasks than this bench ran.

| | Report task, darn | Report task, lean arras | Raddle task, darn | Raddle task, lean arras |
|---|---|---|---|---|
| USD | 3.38 | 5.23 | 3.61 | 7.06 |
| Wall minutes of the building rows | 7.9 | 20.5 | 10.5 | 32.5 |
| Tier0 to tier2 of the changed packages | pass | pass | pass | pass |
| Judged score of 40 | 28 | 24 | 26 | 30 |
| Review defects B/H/M/L | 0/1/0/2 | 0/1/2/5 | 0/0/2/7 | 0/0/0/8 |
| Changed lines (+ −) | 217 / 31 | 345 / 37 | 525 / 31 | 643 / 54 |
| Of which test lines | 78 | 192 | 183 | 235 |
| Files changed | 11 | 25 | 17 | 20 |

B/H/M/L is BLOCKING, HIGH, MEDIUM and LOW.
The landed changes, which the review saw as a reference it did not score,
were 312 / 41 lines in 12 files and 499 / 56 lines in 19 files.

## Cost and time by part

| Part | Report task, darn | Report task, lean arras | Raddle task, darn | Raddle task, lean arras |
|---|---|---|---|---|
| Darn writer, `opus[medium]` | 3.38 | | 3.61 | |
| Plan writer, `opus[medium]` | | 2.27 | | 3.37 |
| Plan writer's own lookup subagents, Sonnet | | 0.49 | | 0.42 |
| Weaver, `sonnet[medium]` | | 1.84 | | 2.23 |
| Gate fixer, Sonnet | | 0.63 | | 1.03 |
| Total USD | 3.38 | 5.23 | 3.61 | 7.06 |
| Plan-Write wall | | 5m23s | | 9m24s |
| Weave or Darn-Write wall | 7m56s | 15m05s | 10m31s | 23m06s |

Each Weaver run cut its plan into five batches, one commit each,
and no batch climbed `weaver.ladder` past its Sonnet rung.
The gate fixer ran four sessions on the report task and six on the raddle task; no darn writer called one.
The darn row also writes the change description, which arras leaves to its later Describe row,
so the darn figures hold work the arras figures do not, and the gap is if anything wider than shown.

## What the review found

Commit `81f3798b9` last held this study's two review verdicts, with every defect they list, under `docs/research/lean-arras-vs-darn-bench/`.
The drawn order was: report task X = darn, raddle task X = lean arras.

- **Report task.**
  Darn kept the change in the report package and read the existing `waiting` batch status from the state file's history,
  so the old runs the entry cites count too.
  Its HIGH defect counts a resumed Weaver attempt as waiting, since Weaver commits its state only when an attempt ends.
  Lean arras added a `ParentWaits` field to the shared batch record,
  written from both implementers' record, begin, recover and run paths.
  So only runs after the change count, and it reads them at the tip alone: one HIGH and two MEDIUM, one of them scope.
- **Raddle task.**
  Both covered the seven checks in the same shape.
  Darn's missing-edge check also runs when Raddle-File files the proposal,
  so a run that starts after approval blocks filing,
  and its cost-line check passes a line that states no count: two MEDIUM.
  Lean arras kept the edge checks out of filing and required every cost line to state its sum.
  It tested the run-in-flight path end to end against a real pair, and has no defect above LOW.

On the raddle task both arms stayed inside the entry's packages,
and touched the same spec, stencil and research files the landed change touched.
On the report task lean arras changed implementer code paths the landed change left alone,
which the review counts against it.

## The tasks and why they were picked

The pool was the runs indexed as landed from 2026-12-02 to 2026-12-08
whose landing commit changed 200 to 800 lines of Go.
They were ordered by `sha256("lean-arras-vs-darn-bench:<full landing commit>")` and taken in that order,
keeping a darn run with a stored decision record,
and passing over a task whose fix needs a live session or files outside the repository,
until two from different packages were found.

| Task | Landing (base) | Changed Go lines | Packages |
|---|---|---|---|
| `timing-report-implementer-split`: the timing report splits review and the change description out of the implementer phase and counts a waiting batch as a wait | `9eb2daaea` (`f9c33bad7`) | 353 | reportengine, runplan, weaverengine, websterengine |
| `raddle-proposal-checks`: mechanical checks on a raddle proposal before Raddle-File | `86523fd83` (`f18ec1b47`) | 525 | boardengine, discussionparser, loomcli, loomshed, raddleparser |

Passed over: `area-claude-first-boot`, whose fix depends on what a first area boot shows live;
`usage-limit-recording`, which cuts its corpus case from transcripts outside the repository;
and `prreview-real-github-test`, which runs against GitHub.

## Method

- **Pairs.** Four bench pairs, `lean-arras-vs-darn-bench-b1` to `-b4`, made with `lym fabric add` and never landed.
  Each code branch was reset to the landing's parent and force-pushed there before its arm built.
  The first pair's first push had sent the fork tip to origin before the reset, and its run took that tip;
  it was reset to the base before its writer built.
- **Record.** Each pair got the task's stored decision record without the landed run's Code-Review carry-over block,
  plus one added entry, the same in every arm:
  commits after the branch's base never overtake the entry.
  The pairs inherit the records history of the pair they were made from,
  so a commit carrying a `Lym-Record-Replaced` trailer marks the bench record as the record's start,
  as `lym loom decision replace` does.
- **Arm D.** Recipe darn, seeded with `lym shed seed self --recipe darn`, writer `opus[medium]`,
  `drift.scope: off` and `loom.code.max_bounces: 0`, paused with `lym loom pause --after Darn-Write`.
- **Arm L.** Recipe arras with profile `lean`'s values:
  `arras.implementer: weaver`, `arras.plan.model: opus[medium]`,
  `arras.plan.lenses` empty and `arras.plan.max_bounces: 0`.
  Weaver ran on the hub's `weaver.ladder`, Sonnet first.
  Drift was off and `loom.code.max_bounces` 0, as in arm D, and the run paused after Weave.
  An arras first start needs a board entry holding a stored record, which a bench pair has not,
  so each arm L pair got a hand-written first `status.json`, as the 2026-11 plan-split bench did,
  and Record-Seed kept the record on disk.
- **The report task's darn run stopped once.**
  Its writer had committed and written its description when the record check found an inherited entry missing,
  before the trailer above was added.
  An arbiter settled the stop and ran a second writer session, which committed nothing.
  The arm's result is the first writer's commit `d2cf47a0c`,
  and its cost leaves out the second session, $0.47, and the arbiter and tackler, $0.36.
- **Load.** At most two arms ran at once, the two darn arms first and the two arras arms after,
  bar under a minute in which the stopped darn run's second session overlapped them.
- **Tests.** `lym gate test --tier <0, 1 or 2> --host local` over the packages the arm's own diff changes,
  on its final commit: 12 calls.
- **Review.** One fresh `claude-opus-5-5` subagent per task at effort high.
  It was given the task's decision record, the two diffs as X and Y with 20 lines of context,
  the landed diff as a reference it does not score, and read-only access to the base commit.
  The X and Y order was drawn from `sha256("lean-arras-vs-darn-bench:judge:<slug>")`.
  It scored each diff 1 to 10 on meeting the record, correctness, tests and fit,
  and listed each defect it verified with file and line.
- **Spend.** `go run ./tools/tokencount -detail` over each pair,
  at the list prices in `internal/shuttleengine/claudeengine/pricing.go`.
  The report task's two darn writer sessions were priced apart, from their transcripts, at the same prices.
  Wall time is each building row's span in the run's status history.
- **Limits.** One run per arm and task, and one judge per task.
  A single run of either arm can land anywhere in its own spread,
  so the cost ratio, which held on both tasks, is firmer than the quality split.
