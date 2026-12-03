# Why the darn writer hands a red gate to the gate fixer

```yaml
date: 2026-12-02
commit: 3eecc4810
by: darn-red-gate-rate, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the fixer episode record and its report landed
  (`00b7499c1`, `fixer-outcome-record`; `1dc2db879`, `gate-report-fixer-episodes`);
  the writer's missing comment lint and the other listed fixes are still open.
```

Measured on 2026-12-02 from Claude Code transcripts, gate run records and the repository history.
The tables record one run on one machine and are not claiming to stay true.

## Answer

A comment-line lint, run first in the verify gate, causes the hand-overs: 18 of 20 recent sampled runs and 8 of 10 baseline ones.
The darn writer has no step that runs this lint, so it reaches the verify gate unchecked and fails there.
The rest are test failures: stale test expectations, a help-text length cap and one memory-guard kill.

The lint's share of hand-overs is nearly the same in both periods.
What changed is how often a run fails it, and how long the fixer then takes to clear it.
Within the cap, the sample shows the second but cannot prove the first; see "What the sample cannot show".

## Method

- Recent sample: 20 of the 214 darn runs whose gate fixer started from 2026-11-26 on, taken at even spacing by fixer start time.
  The 214 are the runs with a fixer transcript in the extract of the 258 darn runs since 2026-11-25.
- Baseline sample: 10 of the 98 runs whose fixer started before 2026-11-10 in the 2026-11-08 anatomy report's fixer table, at even spacing.
- Per run, from the fixer's transcript: the report the fixer read first, the files it edited, its reply and its `lym gate` calls.
  From the writer's transcript: every `lym gate`, `go test`, `go vet` and `go build` call before the fixer started, and every `lym loom` call.
  From `_bolt/.lym/gate/runs/`: the `darn-write` runs of the slug inside the fixer's window.
  Those records start on 2026-11-18, so a baseline run has none.
- A hand-back is a `Gate findings recorded at` prompt to the writer within 150 seconds of the fixer's end.
- Two sampled fixers (`loom-verbs-await-park-task`, `clone-reset-deletes-first`) first read a second-round report,
  so their red kind comes from their edits and commit message; the first-round report is not in the sample.
- The baseline's older lint message lists no findings, so the wrapped and long counts are blank for six baseline rows.

## Per-run table

`Own gate` is the writer's `lym gate` calls before the hand-over.
`Gate wall` is the sum of the `darn-write` gate runs inside the fixer's episode.

| Slug | Date | Period | Red | Handed back | Fixer time | Fixer gate calls | Gate wall | Files edited | Own gate |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| operator-verbs-readable-output | 11-02 | baseline | comment lint | no | 331 s | 2 | n/a | 1 | 2 |
| window-titles-show-handle | 11-03 | baseline | comment lint | no | 255 s | 1 | n/a | 1 | 3 |
| hibernate-wake-resume-switch | 11-03 | baseline | tests | no | 642 s | 3 | n/a | 2 | 0 |
| push-lock-busy-blocks | 11-03 | baseline | comment lint | no | 426 s | 2 | n/a | 2 | 0 |
| ide-open-files | 11-04 | baseline | comment lint | no | 634 s | 3 | n/a | 2 | 0 |
| profiles-follow-template | 11-05 | baseline | tests | no | 917 s | 4 | n/a | 2 | 0 |
| clone-reset-deletes-first | 11-05 | baseline | comment lint | yes | 365 s | 2 | n/a | 2 | 0 |
| codex-skill-load-false-missing | 11-07 | baseline | comment lint: 2 wrapped, 0 long | no | 392 s | 2 | n/a | 2 | 0 |
| dotgit-worktree-reader | 11-07 | baseline | comment lint: 10 wrapped, 0 long | no | 407 s | 2 | n/a | 6 | 0 |
| fabric-livestate-merge-templates | 11-07 | baseline | comment lint: 1 wrapped, 5 long | yes | 524 s | 2 | n/a | 2 | 0 |
| remove-record-rerun-pair-gone | 11-26 | recent | comment lint: 1 wrapped, 2 long | no | 232 s | 1 | 198 s | 3 | 0 |
| drift-stale-loosened-ruling | 11-26 | recent | comment lint: 4 wrapped, 0 long | no | 355 s | 2 | 329 s | 2 | 0 |
| enter-session-test-cleanup-race | 11-26 | recent | tests: memory-guard kill | no | 496 s | 3 | 25 s | 0 | 0 |
| gate-call-backgrounded-180s | 11-27 | recent | comment lint: 4 wrapped, 1 long | no | 605 s | 3 | 568 s | 3 | 0 |
| twill-nested-spawn-inherited | 11-27 | recent | comment lint: 3 wrapped, 0 long | no | 1160 s | 7 | 1056 s | 3 | 0 |
| worktree-create-transient-net | 11-27 | recent | comment lint: 1 wrapped, 3 long | no | 281 s | 1 | 244 s | 2 | 0 |
| pr-session-mail-stand-ins | 11-28 | recent | comment lint: 1 wrapped, 2 long | no | 797 s | 4 | 466 s | 2 | 2 |
| autonomy-unattended-level | 11-28 | recent | comment lint: 6 wrapped, 0 long | no | 1496 s | 6 | 1324 s | 12 | 0 |
| window-retile-verb | 11-28 | recent | comment lint: 4 wrapped, 1 long | no | 180 s | 1 | 101 s | 3 | 0 |
| loom-verbs-await-park-task | 11-29 | recent | tests: help-text length cap | no | 910 s | 5 | 476 s | 3 | 0 |
| arbiter-budget-escalations-task | 11-29 | recent | comment lint: 26 wrapped, 10 long, then 2 tests | yes | 922 s | 5 | 759 s | 22 | 0 |
| writer-timeout-notice | 11-29 | recent | comment lint: 4 wrapped, 5 long | no | 832 s | 4 | 568 s | 5 | 0 |
| plan-ahead-check | 11-30 | recent | comment lint: 11 wrapped, 22 long | no | 1805 s | 8 | 970 s | 20 | 0 |
| tmuxrec-leftover-reedcli-procs | 11-30 | recent | comment lint: 2 wrapped, 0 long | no | 938 s | 4 | 591 s | 1 | 0 |
| finalize-tier0-merged-scope | 11-30 | recent | comment lint: 6 wrapped, 1 long | no | 572 s | 3 | 500 s | 6 | 1 |
| claude-numbered-accounts | 12-01 | recent | comment lint: 15 wrapped, 12 long | no | 1792 s | 9 | 1157 s | 20 | 0 |
| area-creel-identity | 12-01 | recent | comment lint: 18 wrapped, 12 long | yes | 1808 s | 7 | 1740 s | 16 | 0 |
| farm-provisioning | 12-01 | recent | comment lint: 7 wrapped, 3 long | no | 1164 s | 5 | 649 s | 10 | 1 |
| land-pusher-skips-main | 12-01 | recent | comment lint: 2 wrapped, 1 long | no | 554 s | 6 | 197 s | 4 | 0 |
| chase-precedence-ladder | 12-02 | recent | comment lint: 7 wrapped, 1 long | no | 225 s | 1 | 26 s | 3 | 0 |

## Causes ranked by share

Shares are of the 20 recent sampled runs; the baseline's 10 are in brackets.

| Rank | Cause | Recent | Baseline |
| --- | --- | --- | --- |
| 1 | The verify gate's comment lint fails the round and the writer never ran it | 18 (90%) | 8 (80%) |
| 2 | A test fails on a stale expectation or a cap the change pushed past | 1 (5%) | 2 (20%) |
| 3 | A test binary is killed by the memory guard, an infra stop no source change fixes | 1 (5%) | 0 |

Facts under cause 1:

- The lint runs before any test in the verify gate, so the round reports "no test ran" and the fixer's first job is comments only.
  It lints every `//` comment line the change adds since the merge base, so a change that adds many comments adds many findings.
- No sampled writer ran `lym loom lint-comments` (0 of 30).
  The darn stencils never mention the lint.
  The live `darn-write` gate key lists no `comments` lint, so a writer's own `lym gate test --gate darn-write` call would not run it either.
  Five writers ran some `lym gate` call before the hand-over, and all five still failed the lint.
- Findings per recent lint-red run: median 5.5, up to 36.
  Every one of the 18 has at least one wrapped-break finding; 14 also have a line-length finding.
  A line-length finding was never the only one, so the length rule added in 2026-11-07 adds work to a fix but did not add hand-overs by itself.
- The lint masks tests: in `arbiter-budget-escalations-task` two tests failed only after the fixer cleared the lint, and the writer got a second round.
- Writers in the recent sample edit more files: 18.9 distinct files a run against 14.4 in the baseline sample.

Facts under the fixer's cost:

- A recent lint-red episode has a median of 814 s and 4 fixer `lym gate` calls; a baseline one 400 s and 2.
- In the 18 recent lint episodes, `darn-write` gate runs take 11,443 s of 15,718 s, 73% of the fixer's time.
  The fixer re-runs the full gate after a change that touches comments only.
- Two of 20 recent and two of 10 baseline episodes were handed back to the writer.
  The sample is too small to call the 23% against 34% difference.

## What the sample cannot show

- Why the rate of fixer episodes rose from 50% to 78% of runs.
  The sample holds only runs that had an episode, so it gives each cause's share of episodes, not a rate per run.
  If those shares held for all episodes, lint-caused episodes went from about 40% of runs (80% of 50%) to about 70% (90% of 78%),
  and test-caused ones stayed near 10% and 8%.
  This is arithmetic on two small samples, not a measurement.
- Whether the larger runs, the line-length rule of 2026-11-07 or the reflow tool change of 2026-11-23 moved the rate.
  The baseline has no gate run records, and its older lint message lists no findings to compare.
- Flaky tests: one memory-guard kill in 20 is the only sign of one, and the sample's one other test red was a deterministic failure.

## Fixes the causes point to

1. Make the writer check comments before it hands over (cause 1; removes up to 18 of 20 recent episodes).
   Either name `lym loom lint-comments --base <merge base>` in the darn stencil's end-of-change steps, or add `comments` to the `darn-write` key's lints.
   The first costs one second a run.
2. Reflow instead of spawning a fixer (cause 1).
   The comment reflow tool already uses the lint's own rules, so the verify gate could run it on its own findings and re-lint before it spends a fixer.
3. Re-run only the lint after a comments-only fix (fixer cost).
   The fixer's full gate re-runs are 73% of recent lint episodes' time, and a comment edit cannot change a test result.
4. Run the lint and the tests in one verify round and report both (masking).
   A red the lint hides then reaches the fixer once, not in a second round.
5. Treat a memory-guard kill as a retry, not a fixer episode (cause 3).
   The fixer changed nothing and the gate passed on its re-run.
6. Cause 2 needs no fix of its own; the test-expectation misses were in tests the change should have updated, and the writer's own test calls are by design few.

## What a durable fixer-episode record should hold

One record per episode, kept after the worktree goes:

- Identity: slug, the writer round it followed, the fixer session id, the model.
- Timing: start, end, and the cause of the end, one of `cleared`, `handed back`, `timed out`, `stopped`.
- Why it stopped, in words and as a code: the findings left, the timeout, an infra stop.
- What was red when it started: the kind (`comment lint`, `tests`, `infra`), the finding counts by lint rule, and the red tier and test names.
- What it did: the files it changed, the commits it made, the count and the total seconds of its gate re-runs, and the tier of each.
- Cost: turns and cost in dollars.
- What the writer had run before the hand-over: its own gate and lint calls.
- A pointer to the verify report and the fixer's reply, or the report's text, since both are deleted with the worktree.

With these, `lym gate report` could state per run and per period how many hand-overs came from the lint, how long fixers took, and how many ran into the timeout.
