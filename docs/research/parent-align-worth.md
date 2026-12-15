# What Parent-Align catches and costs on arras and tapestry runs

```yaml
date: 2026-12-15
commit: fe5b84287
by: parent-align-worth, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  Parent-Align dropped from arras and tapestry, and Weave given a guard pass on the darn-guards key (arras-drop-parent-align).
```

`arras` runs `Parent-Align` between Weave and Code-Review:
it merges the parent's tip into the task, runs the `parent-align` gate key over the merged tree
and runs the merge fixer, which settles conflicts and gate failures and reads the parent's commits against the decision record.
`tapestry` runs the same row, since its `Arras` block runs `arras-recipe.yaml`'s rows inline.
Finalize merges the parent again and gates again before it lands.
`darn` has no `Parent-Align` row: its Finalize does the one merge.
Does the row still pay for itself, and does it pay more on tapestry, whose runs last longer?
Every figure comes from archived run records, the code repository's history and `lym report cost`;
no run, trial or gate call was made.

## Answer

- **Every conflict Parent-Align resolved would have met Finalize instead.**
  It resolved a merge conflict in 10 of 21 arras runs and 8 of 34 tapestry runs.
  On the 11 arras task branches the code repository still holds,
  each of the 6 merges that conflicted at Parent-Align conflicts in the same files
  when the task's pre-merge head is merged with the parent tip Finalize landed on.
  None of the other 4 merges would have conflicted at Finalize.
- **Its gate failed in 8 of the 15 arras runs whose fixer reports were kept, mostly on the task's own code.**
  The fixer made 13 commits.
  9 fix guard tests the task broke by itself, such as a file over its length cap or a test that calls `t.Parallel` before its tier gate.
  The `parent-align` gate is the first gate of an arras run to run them:
  they are marked for the `darn-guards`, `parent-align` and `finalize` keys alone,
  and Weave, unlike Darn-Write, has no guard pass.
  4 fix what the merge itself broke: two sides that each kept a file under its cap and together passed it,
  `PATTERN.md` past its headroom line, and comments a parent policy change made false.
  Finalize's gate, the `finalize` key, runs the same guard tests over the whole tree, so it would have caught all 13.
- **It saved Code-Review little.**
  Code-Review reviewed the fixer's commits and raised two findings on them in 15 runs,
  one MEDIUM for an allowlist widened with no `Loosened-Check` trailer and one LOW for a changes list that omitted a commit.
  Neither is a behaviour defect.
- **It does not quiet Finalize.**
  After Parent-Align, Finalize still resolved a conflict in 5 of 21 arras runs and ran its fixer in 3.
  Darn's Finalize, with no Parent-Align, resolved one in 10% of 1042 runs and ran its fixer in 19%.
- **It costs $0.86 and a median 6.4 minutes an arras run, 1.5% of the run's dollars.**
  On tapestry it costs $0.88 and 6.2 minutes, 1.4%.
  Dropping it saves less, because Finalize then takes on the conflicts and the failures:
  about $0.30 and 5 minutes an arras run, the fixer sessions that found nothing to fix and the gate run itself.
- **Run length does not change the answer.**
  Tapestry runs are longer before Parent-Align, a median 4.2 hours against 2.7,
  but in both recipes only Code-Review and the rows that describe the change stand between Parent-Align and Finalize,
  a median 0.4 to 0.5 hours.
  Whatever the parent did during a long run, Finalize would merge it 25 minutes later.
  Tapestry's longer runs also had fewer conflicts at Parent-Align than arras's: 24% of runs against 48%.

## Recommendation

**Drop `Parent-Align` from arras, as darn has, and give Weave a guard pass.**
The row's merge only moves conflicts 25 minutes earlier, and its gate is the one cheap catch it adds:
the task's own guard breaches, before Code-Review.
A guard pass on Weave's gate, the `darn-guards` key that Darn-Write's gate already runs, catches those before Code-Review with no merge.
Today only the Darn-Write, Plan-Write and Discussion-Write rows accept a gate element's `guards` key,
so Weave needs that key, or its verify gate the guard tests, before the row goes.
The four merge breaks then meet Finalize's fixer, as every darn run's do.

Keeping the merge without the gate is the weaker choice:
it still pays a conflict agent and a fixer before Code-Review,
and it leaves both the guard breaches and the merge breaks to Finalize.
Its one gain, Code-Review over the conflict resolutions, drew no finding on record.

**Tapestry gives no reason of its own to keep the row.**
The data does not show the long-run effect the row was built for.
Keeping it costs a tapestry run 1.4% of its dollars, and no tapestry run has landed since 2026-12-04, so keeping it there is cheap.
Tapestry runs arras's rows inline from `arras-recipe.yaml`, so dropping the row from arras drops it from tapestry too.
Keeping it for tapestry alone needs an entry gate on the row that tells the two recipes apart.

## Sample

| | Value |
| --- | --- |
| arras runs | 21 landed: 12 `arras` (2026-12-06 to 2026-12-15) and 9 `jacquard`, the recipe's name before 2026-12-05 (2026-11-30 to 2026-12-05) |
| arras profiles | 19 `solid`, 1 `light` (`hub-view-board-cost`), 1 `lean` (`pytest-counter`) |
| arras fixer reports | kept for 15 runs: the 12 `arras` runs, `autonomy-table`, `motif-jacquard-config` and `pytest-counter` |
| arras task branches | the code repository holds the task tip of 11 runs, every `arras` run but `autonomy-core` |
| tapestry runs | 34 landed, 2026-11-05 to 2026-12-04, all `solid`; one kept fixer report, no task branch |
| darn runs | 1042 landed since 2026-11-15, as the recipe with no `Parent-Align` |
| `lym report cost --since 2026-12-01` | `arras solid`: 12 runs, $53.42 and 13.18 hours a run |

A run is landed when its Finalize row ended `done`.
Benches with no profile are left out.

## Runs and price

Minutes are Parent-Align's row time, from its first entry's start to its last entry's end.
Dollars are the sessions whose row is `Parent-Align`: the conflict resolver, the merge fixer and, once, an arbiter.

| Recipe | Runs | Row minutes, median | Row minutes, mean | Agent dollars a run | Share of run dollars | Conflict | Fixer ran | Stuck |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| arras | 21 | 6.4 | 12.5 | $0.86 | 1.5% | 10 | 21 | 1 |
| tapestry | 34 | 6.2 | 9.1 | $0.88 | 1.4% | 8 | 31 | 3 |

Over the 21 arras runs Parent-Align cost $18.12 and about 4 hours of row time; over the 34 tapestry runs, $30.04 and about 5.2 hours.
The fixer accounts for $0.67 of an arras run's $0.86, and the conflict resolver for $0.16.
The fixer runs whenever the parent brought commits, passing gate or not, to read them against the decision record.
In a median arras run 2.8 minutes of the row are no agent: the merge and the gate.

Three arras rows are left out of the minutes.
`bolt-squash-daily` and `tented-verbs-via-broker` entered Parent-Align at 23:21 on 2026-12-11
and stayed there until their fixers started at 11:11 on 2026-12-13, 36 hours on which no record names the cause.
`tent-git-shim-broker` spent 69 of its 70 minutes there before its fixer started.
Five tapestry runs before 2026-11-12 recorded no row start, so their row time reads as zero.

### How far the parent moved

On the 10 arras branches with a Parent-Align merge commit,
Parent-Align brought in a median 4.5 parent commits, 64 in all,
and the parent gained a median 1.5 more, 29 in all, before Finalize landed.

| Recipe | Run hours, median | Start to Parent-Align, median hours | Parent-Align to Finalize, median hours | Parent-Align to Finalize, mean hours |
| --- | --- | --- | --- | --- |
| arras | 3.2 | 2.7 | 0.49 | 1.75 |
| tapestry | 5.7 | 4.2 | 0.38 | 2.40 |

## What Parent-Align found on the 15 arras runs with fixer reports

| Run | Landed | Conflict | Gate | Fix commits: task's own | Fix commits: merge | Dollars | Minutes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| motif-jacquard-config | 2026-12-02 | yes | passed | | | $1.21 | 6.8 |
| autonomy-table | 2026-12-04 | yes | passed | | | $0.81 | 3.7 |
| pytest-counter | 2026-12-05 | yes | passed | | | $0.95 | 24.6 |
| autonomy-core | 2026-12-06 | | passed | | | $0.50 | 4.4 |
| autonomy-cells-overrides | 2026-12-11 | yes | failed | | 1 | $0.98 | 4.6 |
| strand-broker-daemon | 2026-12-11 | yes | failed | 1 | | $1.05 | 5.5 |
| bolt-squash-daily | 2026-12-13 | | passed | | | $0.41 | |
| tented-verbs-via-broker | 2026-12-13 | | failed | 1 | | $0.57 | |
| hub-view-actions | 2026-12-14 | yes | failed | 1 | 1 | $1.11 | 8.1 |
| hub-view-frame | 2026-12-14 | | passed | | | $0.39 | 5.3 |
| release-sign-install | 2026-12-14 | yes | failed | 2 | | $0.90 | 12.7 |
| tent-git-host-runs | 2026-12-14 | yes | failed | 3 | 1 | $2.03 | 8.8 |
| tent-git-shim-broker | 2026-12-14 | | failed | 1 | | $0.48 | |
| farm-release-swap | 2026-12-15 | yes | passed | | | $0.79 | 5.8 |
| hub-view-board-cost | 2026-12-15 | | failed | | 1 | $1.75 | 6.4 |
| **Total** | | 9 | 8 failed | 9 | 4 | $13.93 | |

The task's own breaches the gate caught:

| Run | Guard test | Breach |
| --- | --- | --- |
| hub-view-actions | `TestTierPurity_UntaggedTestsSpawnNothing` | a tier1 test file of the task calls a tmux helper outside the tmux tier |
| release-sign-install | `TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet` | the task's paragraph puts `internal/gatecli/doc.go` at 1001 lines |
| release-sign-install | `TestTierTags_OneTierPerTestFile` | the task's tests call `t.Parallel` before `tiergate.Require` |
| strand-broker-daemon | `TestShuttleStop_RemoveStrandOnlyInAllowedPackages` | the task's broker removes a strand from a package the allowlist lacks |
| tent-git-host-runs | `TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet` | the task grows `internal/websterengine/runlevel.go` past its ratchet |
| tent-git-host-runs | `TestSpawnObservability_ProductionSpawnsAreLogged` | the task's tenter fixture is not on the allowlist |
| tent-git-host-runs | `TestTierPurity_UntaggedTestsSpawnNothing` | a tier1-only call the task adds is not banned at tier0 |
| tent-git-shim-broker | `TestTierTags_OneTierPerTestFile` | a task test calls `t.Parallel` before `tiergate.Require` |
| tented-verbs-via-broker | `TestTierTags_OneTierPerTestFile` | a task test calls `t.Parallel` before `tiergate.Require`; the fixer notes the guard had not run on the branch before |

What the merge broke:

| Run | Breach |
| --- | --- |
| autonomy-cells-overrides | the conflict resolution kept a comment the parent dropped, putting `internal/loomcli/wiring.go` one line over its ratchet |
| hub-view-actions | the task's line and the parent's together put `internal/dobbyengine/doc.go` at 1001 lines |
| hub-view-board-cost | each side kept `PATTERN.md` under its headroom line and the merge passed it by 167 bytes; the fixer escalated, an arbiter ruled which entries to cut, and a second fixer cut them |
| tent-git-host-runs | the parent's tent policy no longer lets a confined session read two directories that the task's comments say it reads |

In the 7 runs whose gate passed, the fixer read the parent's commits against the decision record and found no conflict with it.

## What Finalize saw

| Recipe | Runs | Finalize minutes, median | Agent dollars a run | Conflict | Fixer ran | Stuck |
| --- | --- | --- | --- | --- | --- | --- |
| arras, after Parent-Align | 21 | 10.0 | $0.29 | 5 | 3 | 1 |
| tapestry, after Parent-Align | 34 | 4.0 | $0.13 | 4 | 2 | 1 |
| darn, no Parent-Align | 1042 | 7.3 | $0.20 | 106 | 195 | 13 |

Of the three arras Finalize fixers, one cut lines the Code-Review fixes had added past a ratchet,
one found a farm test failing on the local machine alone and committed nothing,
and one changed a test an earlier decision had made stale, under a fix review.

By run length, darn's Finalize rates do not climb with the hours a run took:

| darn runs | Runs | Conflict | Fixer ran | Stuck |
| --- | --- | --- | --- | --- |
| under 1 hour | 670 | 6% | 15% | 0.3% |
| 1 to 3 hours | 262 | 19% | 27% | 1.9% |
| 3 to 8 hours | 35 | 11% | 17% | 2.9% |
| 8 hours or more | 75 | 12% | 25% | 6.7% |

The share of long darn runs that halt at Finalize rises, from 0.3% to 6.7%, on 5 of 75 runs.
Arras and tapestry, with Parent-Align, halted at Finalize in 1 of 21 and 1 of 34.

## Method

- Runs: every archive tag of the records repository, read with `git cat-file` on `refs/tags/archive/<slug>/<sha>`:
  `_lym/usage/run.json` for recipe and profile, `_lym/shed/<slug>/status.json` for each row's entries, start and end,
  `_lym/usage/session-*.json` for each session's row, role, start, end and dollars,
  `_lym/kept/landing-fixer/*` for the Parent-Align and Finalize fixer reports,
  and `_lym/kept/landing.json` for the task tip and landing commit.
- Conflict and fixer: a session of role `conflict` or `fixer` whose row is `Parent-Align` or `Finalize`.
- Fix commits and their cause: each fixer report's `## Parent changes` and `## Fixes` sections, sorted by the author from their text.
- Parent movement and conflicts at Finalize: the merge commits on each surviving task branch;
  `git merge-tree --write-tree` of the task's pre-merge head with the parent tip Parent-Align merged,
  and with the parent tip Finalize landed on.
- Which gates run the guard tests: the `//lym:only` markers in `cmd/lym` and the `gates` keys of the hub's `gate.yaml`.

## Limits

- Landings are squash commits, so a task branch is readable only while the code repository keeps its tip:
  the conflict check covers 11 arras runs and no tapestry run.
- The fixer reports were kept from 2026-12-02 on, so the sorted findings cover 15 arras runs and one tapestry run.
  Tapestry's figures are counts of sessions and row times, not of what its fixers changed.
- The saving from dropping the row is an estimate:
  it assumes Finalize meets the same conflicts and failures and runs its fixer only where Parent-Align's fixer committed something.
  A run with more parent commits between Code-Review and the landing could meet more at Finalize.
- Code-Review's two findings show what it said about the fixer's commits, not what it would have said about Finalize's,
  which it never sees.
- Tapestry's runs ended on 2026-12-04, before most of the arras runs began, so the two recipes ran against different parent traffic.
