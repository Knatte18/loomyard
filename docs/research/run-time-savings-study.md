# Where darn and arras runs still lose time, ranked by minutes saved per run

```yaml
date: 2026-12-11
commit: 8d54ca18f
by: run-time-savings-study, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; rank 2 is declined, since a break the import graph cannot see must stop the landing rather than reach the main branch,
  so Finalize runs every tier over the whole tree at each landing.
  Rank 3 is declined, since the Bouncer already verifies the BLOCKING findings a fixer reports fixed
  before it escalates a round.
  Of the week's 67 round-1 continues of every kind, 64 answered a decision-class escalation, which needs a fixer, not a verify pass,
  and 3 were budget continues over open BLOCKING entries.
  Of the 31 runs whose round 2 raised a BLOCKING finding, 14 held a round-1 finding still open,
  mostly one the parent held; 8 held a defect the round-1 fix introduced, 8 one round 1 missed,
  and 1 a MEDIUM finding fixed in part.
  Ranks 1, 4 and 5 are still open.
```

A landed darn run now takes a median of 34 minutes of active time.
This study looks for the next savings in darn and arras runs.
It reads reports, run records and code only: no run, trial or bench was made.

## Sources and window

Every `lym report` verb ran from the hub's prime worktree:

- `lym report timing --since 2026-11-27`, in markdown and JSON, over 753 runs;
- `lym report cost --since 2026-11-27 --format markdown`;
- `lym report fixers` and `lym report landed`.

Beside them, the study read:

- `lym gate report --since 2026-12-05` and the gate's tier run records under `_bolt/.lym/gate/runs/`;
- the row transitions in each archived run's `status.json` history, its `_lym/usage/session-*.json` files and its
  Code-Review records under `_lym/reviews/code/`;
- the `## Flaky test failures` sections of the landing commits on `main`;
- the code named under each finding.

The darn figures cover the 334 darn runs that started and landed from 2026-12-05 to 2026-12-11, 48 a day.
The arras figures cover its 10 landed runs since 2026-11-27, the last on 2026-12-06, under one a day.
The gate report and the tier run records count a few calls apart at the window's edge,
since one dates a call in local time and the other by its UTC file name.
Row times come from commit times, so a machine sleep inside a row counts in it; medians are used to blunt that.

## Where a darn run's time goes

Last week a landed darn run took 41 minutes of active time on average, 34 at the median.
Write took 17 minutes on average, review 14 and Publish-Finalize 12, the parent lock wait of 2.2 minutes included.

| Row | Median | p90 | Seconds per run, mean |
| --- | --- | --- | --- |
| Darn-Write | 610 s | 1705 s | 1633 |
| Finalize | 424 s | 1644 s | 1317 |
| Code-Burler-Fix | 257 s | 731 s | 887 |
| Code-Burler-Review | 264 s | 422 s | 353 |
| Describe | 69 s | 108 s | 257 |
| Code-Bouncer, each entry | 23 s | 41 s | 62 |
| Worktree-Create | 30 s | 51 s | 33 |
| Each other row | 0 to 2 s | 2 s | 2 or less |

Code-Bouncer runs 2.7 times per run: the seed pass, the judge pass and the entries of a second round.
The means run far above the medians because the commit times count machine sleep.

## Ranked places

Minutes per day are minutes per run times 48 runs a day.
They are active minutes summed over the day's runs, not wall-clock minutes of the day, since runs overlap.

| Rank | Place | Minutes per run | Minutes per day | Change size | Worth doing |
| --- | --- | --- | --- | --- | --- |
| 1 | Finalize fails on whole-repository guards the writer's gate never runs | about 1.8 | about 85 | small | yes |
| 2 | Finalize runs tier 1 and tier 2 over the whole tree on every call | 0.4 to 3.3, by host | 20 to 160 | medium | yes |
| 3 | A full second Code-Review round follows each continued BLOCKING escalation | up to 1.5 | up to 70 | medium | yes, after a read of what round 2 caught |
| 4 | Describe runs alone between Code-Review and Finalize | about 1.0 | about 50 | medium | yes |
| 5 | Recurring tier 2 failures send Finalize to its fixer or a re-run | 0.5 to 1, rough | 25 to 50 | small per test | yes |
| 6 | The Bouncer's seed pass runs alone before the review | about 0.35 | about 17 | small | not alone |
| 7 | Worktree-Create claims, pushes and builds the pair after the run starts | about 0.4 | about 20 | medium | not now |
| 8 | The writer's verify gate fails and wakes the cold fixer | about 0.6 | about 30 | covered elsewhere | no new note |

The places interact.
Rank 1 removes about half of rank 2's second calls, so rank 2's saving after rank 1 sits nearer its low end.
A shorter Finalize gate also shortens the parent lock hold, which ranks 1, 2 and 5 all cut and none counts.

### 1. Finalize fails on whole-repository guards the writer's gate never runs

Evidence:

- Last week 565 Finalize gate calls ran for 281 runs.
  The first call failed for 150 of those runs.
  Over the run records, 163 runs had a failing Finalize tier 2 call.
- In 79 of the 163, every failing test lived in `cmd/lym` or `internal/pattern`;
  99 had at least one failure there.
- The failures by distinct run:
  `TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet` in 67 runs,
  `TestCLIForm_EveryCommand` in 21,
  `TestOverview_RealFilePassesCheck` in 15,
  `TestTierTags_OneTierPerTestFile` and `TestHermeticGitEnv_GitSpawningPackagesHaveTestMain` in 6 each,
  `TestTierPurity_UntaggedTestsSpawnNothing` in 4.
- The repository-wide guards carry `//lym:only parent-align finalize`, as `cmd/lym/filelength_test.go:106` does,
  so the `darn-write` and `code-burler-fix` keys hold them back.
  Those keys run scope `own`, the changed packages alone (`_bolt/_lym/config/gate.yaml`),
  so `cmd/lym` and `internal/pattern` run there only when the diff changes them.
- A failing Finalize gate frees the lock and starts the landing fixer (`internal/landingshed/finalize.go:1344-1351`).
  Last week 107 fixer sessions ran, at a median of 359 s, and 65 fix reviews at 32 s.
  The fixed tree then gates again: 183 of the 565 calls followed a failed call, at a median call wall of 181 s.

Proposed change: let the `darn-write` and `code-burler-fix` keys run the `cmd/lym` and `internal/pattern` guard tests
whatever the diff, by naming both keys in the guards' `//lym:only` markers,
and by having those keys' guard steps reach the two packages under scope `own`.

Saving: a guard-only failure costs a fixer session, a fix review and a second call, about 9.5 minutes.
In 79 of 334 runs that is 2.2 minutes a run.
The guards cost about 9 s per call: `cmd/lym`'s package time fell to 8 to 9 s when its guards began sharing one parse,
as measured in [test-speed-deep-analysis-2026-12-10](speed/test-speed-deep-analysis-2026-12-10/report.md).
At 2.75 writer-key calls a run that adds about 25 s, for a net 1.8 minutes a run.

Size: small, mostly marker lines and the guard step's package choice.

### 2. Finalize runs tier 1 and tier 2 over the whole tree on every call

Evidence:

- The `finalize` key runs tiers 0, 1, 2 and 4 at scope `all`;
  tier 2 covers tiers 0 and 1, so a call runs tier 2 and the GitHub tier 4.
- 511 of the 565 calls ran the whole tree, about 40,800 tests; 54 ran narrowed.
- A call ran 2.0 times per run: 183 times after a failed call, 101 after a passed one,
  when the parent moved under a pre-verified run or a batch gated again.
- Finalize tier runs summed 469 s per run.

| Tier 2 run in Finalize | Runs | Median | p90 |
| --- | --- | --- | --- |
| Whole tree, this machine | 316 | 259 s | 495 s |
| Whole tree, farm | 246 | 97 s | 182 s |
| Narrowed, this machine | 15 | 127 s | 419 s |
| Narrowed, farm | 10 | 84 s | 122 s |

- `internal/landingshed/finalize.go:1223-1232` narrows the whole call only when the merge-in brought no parent
  commits and another key passed the same tree.
  When it brought parent commits, only tier 0 is narrowed, to the task's merge base;
  tiers 1 and 2 run whole.
- `verifytree.Verify` skips only the same command on the same tree, and the writer's key never matches Finalize's.

Proposed change: narrow tiers 1 and 2 in Finalize as tier 0 already is,
to the packages the task's diff from its merge base changes and their dependents.
Keep the refusals that already force a whole run: a beam landing, a high-risk path or an untrusted file.
Run the whole tree on a schedule instead of on every landing.
`cmd/lym` depends on nearly every package, so its guards stay in almost every narrowed call.

Saving: at last week's host mix a narrowed tier 2 run took about 43 percent less, about 3.3 minutes a run.
When every tier 2 run reaches the farm the cut shrinks to about 13 percent, about 0.4 minutes a run.
The hub ran Finalize tier runs on this machine from 2026-12-08 until midday 2026-12-11,
and on 2026-12-06 and 2026-12-07 no farm was connected for about half of them.
`beam.gate_host` became `farm-first` on 2026-12-11.
Only 25 narrowed tier 2 runs are on record, so the ratio is rough.

Size: medium: the narrowing rule in `landingshed`, and a scheduled whole-tree call.

### 3. A full second Code-Review round follows each continued BLOCKING escalation

Evidence:

- 296 of the 334 runs ran Code-Review; the 38 others ran a profile with no review budget.
- Round 1 returned BLOCKING in 108 runs.
  `blocking_escalates: true` (`contracts/recipes/darn-recipe.yaml:204`) sends an open BLOCKING finding at a spent
  budget to the arbiter.
  136 arbiter sessions ran in 103 runs, at a median of 53 s after 31 s to start.
  66 circling decisions read `continue`, from a decision.
- Round 2 ran in 106 runs, about one run in three.
  Its review took a median of 167 s, its fixer 229 s in the 69 rounds that started one, and its judge 21 s.
- Round 2 raised a BLOCKING finding in 31 runs, only MEDIUM, LOW or NIT findings in 49, and nothing in 26.

Proposed change: when round 1's fixer reports a BLOCKING finding fixed and the arbiter continues,
have the Bouncer's verify pass check that fix, at about 18 s, in place of a whole review round.
Run round 2 only when the verify pass finds the fix incomplete.
First read the 31 round-2 BLOCKING findings: whether each was the round-1 finding left open, or a new defect.

Saving: up to 4.9 minutes a round-2 run, 1.5 minutes a run.
Round 2 found nothing in a quarter of the runs that ran it, but it found a BLOCKING finding in more than a quarter,
so the saving is an upper bound until that read is done.

Size: medium: the Bouncer's routing after an arbiter continue, and its verify stencil.

### 4. Describe runs alone between Code-Review and Finalize

Evidence:

- Describe ran in 297 runs, at a median of 69 s, p90 108 s.
  Its writer, at 70 s, and its review seat, at 52 s, run side by side,
  and the writer waits for the reviewer's report (`internal/landingshed/describe.go:129-188`).
- Finalize parses the description first (`internal/landingshed/finalize.go:324-407`),
  but needs it only for the landing commit and the pull request.
  Its merge-in, queue entry and pre-verify gate run with no lock and take minutes.

Proposed change: start Describe when Finalize starts, and read the description just before the landing commit,
before the lock is taken.
A Describe that fails holds the run there as a Describe failure holds it today.

Saving: Describe's 69 s, in 297 of 334 runs, about 1.0 minute a run.

Size: medium: row order in the darn recipe and Finalize's read of the description.

### 5. Recurring tier 2 failures send Finalize to its fixer or a re-run

Evidence:

- 106 runs had a failing Finalize tier 2 test outside `cmd/lym` and `internal/pattern`.
- Of the 296 landings on `main` last week, 45 carry a `## Flaky test failures` section:
  tests that failed in the landing gate and passed when run once more on the same head.
- Recurring failures by distinct run:
  `internal/areacli` `TestArea` in 14 runs, timing out on a live tmux server or a supervisor record;
  `internal/farmserve` `TestRunnerMode` in 11, killed by its memory cap;
  `internal/autonomyengine` `TestModule_RelaysAQuestionThroughTheOrch` in 8;
  `internal/gatecli` `TestGateTest_DetachedRun_FrontLifeCycle` and `TestFarmFlowsOnOneLiveFarm` in 6 each;
  `internal/loomcli` `TestSmokeProviderlessHubFlows` in 6.
- Some failures come in waves while a test is broken on `main`:
  `internal/configcli` `TestConfigOverRealHub` failed 19 runs, all on 2026-12-05.
- Some are real breakage in a dependent package that scope `own` leaves out,
  such as `internal/testkit/envkit`'s seam tests in 7 runs.

Proposed change: fix the recurring tests named above, one by one,
starting with `TestArea` and `TestRunnerMode`.

Saving: rough, 0.5 to 1 minute a run.
A flake that passes when run once more costs only that re-run;
one that fails twice costs a fixer session and a second call, like rank 1.

Size: small per test.

### 6. The Bouncer's seed pass runs alone before the review

The seed pass (`internal/shedadapters/bouncer.go:1970`) writes round 1's focus file before the review starts.
It ran 297 times at a median of 23 s, about 0.35 minutes a run.
Folding it into the reviewer's own start would save that.
That is small beside its change, so it is not worth doing alone.

### 7. Worktree-Create claims, pushes and builds the pair after the run starts

Worktree-Create took a median of 30 s, p90 51 s.
It claims the board entry with a pushed board write, then adds the pair under the prime lock
(`internal/battencli/wire.go:1034-1128`).
The pair could be made before the run starts, since the row already skips a complete pair, saving about 25 s a run.
The prime lock is shared with every other run's start, so the gain is not worth the change now.

### 8. The writer's verify gate fails and wakes the cold fixer

90 of the 334 runs woke the Darn-Write gate fixer, 92 episodes in all.
76 passed and 16 handed back to the writer, for 12,541 s, about 0.6 minutes a run before the gate's re-runs.
[darn-red-gate-rate-2026-12-02](loom/darn-red-gate-rate-2026-12-02/report.md) already lists the open fixes,
the writer's missing comment lint among them, so this study files no note for it.

## Places that hold little time

- **Idle time between rows.**
  The loop runs each row as a child process and starts the next at once (`internal/shedverbs/loop.go:430-496`).
  An agent session started a median of 1 to 3 s after its row's commit,
  and the next row started 1 s after a session ended.
  The Drift, Preflight, Record-Write, PR-Review and Friction-Reflect rows take 0 to 2 s each.
- **Agent start-up.**
  The records hold a session's start and end, not its first useful output, so the time to first output is not measured.
  From row commit to session start took 1 to 3 s for every row's main session.
  The setup context was cut in [setup-context-2026-12-09](tokens/setup-context-2026-12-09/report.md).
- **The lock queue and batch wait.**
  The landing batch wait averaged 8 s a run, and the lock queue summed under a minute a day.
  The parent lock wait averaged 133 s a run, with a median of 0 s and p90 420 s, waited by 119 of 334 runs.
  It is the other runs' locked gate time, so ranks 1, 2 and 5 cut it.
- **Gate slot waits.**
  The median wait per run is 0 to 1 s for every key.
  Waits summed about 3 minutes a run over every key and row, in long tails.
  One run alone waited 36,803 s for `tier1` targets.
- **Tier order within a call.**
  Tiers in one call run in sequence (`internal/gatecli/run.go:249`),
  but a covered tier is dropped, so the writer's keys run tier 1 alone and Finalize runs tier 2 and the 6-second tier 4.
  Running them side by side would save little.

## Arras

The arras recipe, renamed from jacquard, landed 10 runs in 14 days, the last on 2026-12-06.
Its runs took 119 to 375 minutes of active time.

| Row | Median | Entries per run |
| --- | --- | --- |
| Plan-Write | 1685 s | 1.0 |
| Plan-Burler-Review | 694 s | 2.1 |
| Plan-Burler-Fix | 447 s | 2.1 |
| Weave | 4238 s | 0.6 |
| Webster | 5551 s | 0.6 |
| Code-Burler-Review | 328 s | 1.3 |
| Code-Burler-Fix | 1001 s | 1.3 |
| Parent-Align | 420 s | 1.0 |
| Finalize | 435 s | 1.0 |

- **Plan and its review.**
  Plan review's second round raised a BLOCKING finding in 6 of the 9 runs that ran one,
  so the plan rounds are not a place to cut.
- **Card and batch overhead.**
  Weaver batch sessions started a median of 27 minutes after their row began, since the batches of one row run in turn.
  [implementer-time-breakdown](implementer-time-breakdown.md) holds that phase's open cuts,
  and [weaver-parallel-study](weaver-parallel-study.md) declined parallel batches.
- **Code-Burler-Fix.**
  Its row took a median of 1001 s, four times darn's, over an implementer's larger diff.

Under one arras run a day, no arras place reaches the minutes per day of ranks 1 to 5, and this study files none.

## Notes filed

One board note per proposal ranked worth doing:

- rank 1: `writer-gate-runs-guards`;
- rank 2: `finalize-narrow-tiers`;
- rank 3: `code-round2-verify-fix`;
- rank 4: `describe-beside-finalize`;
- rank 5: `finalize-recurring-flakes`.
