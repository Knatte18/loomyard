# What review rounds and gates caught before landing, and the bugs that escaped

```yaml
date: 2026-12-03
commit: 9eb064333
by: review-catch-count, darn writer on claude-sonnet-5-5
status: declined
outcome: >-
  declined; it proposed nothing to build.
  It was made in answer to point 1 of [outside-review-2026-12-03](outside-review-2026-12-03.md).
  Of the comment-line findings behind most `verify` re-prompts,
  those of a review fixer now show in its own gate call, which lints comments (`345b070cf`).
```

An outside review asked what LoomYard's review rounds and gates buy over a one-shot agent
([outside-review-2026-12-03](outside-review-2026-12-03.md), point 1).
This study counts, for 40 landed runs, what was fixed before landing and which bugs were fixed later in the lines they landed.
No run was re-run and no agent was spawned; every figure is read from records and git history.

## Findings

- **242 review findings were recorded fixed before landing**, in 33 of 40 runs; the median run fixed 4.
- **142 of the 242 are LOW or NIT.** 31 are BLOCKING and 69 MEDIUM, as the reviewer graded them.
- **Gates sent a handed-off tree back 29 times at the `verify` entry**, in 22 runs.
  Only 5 of those followed a failed test tier.
  16 ran no test and have a fix report naming a comment line-wrap or line-length finding.
- **25 of 867 judged test tier runs under a gate key failed**, in 16 runs.
- **17 escapes are counted, 0.43 per landed run**, from 16 later bug-fix commits that change lines a sampled landing wrote.
  In only 7 of them do the traced lines carry the defect: **0.18 per landed run, in 3 of 40 runs**.
- **One run dominates.** `kde-window-placement-build`, the one `tapestry` run and the largest by findings,
  holds 47 of the 242 fixed findings and 5 of the 7 attributed escapes.
  Without it the attributed escapes are 2 in 39 runs, 0.05 per run.

## Window read

| | |
|---|---|
| Runs | the 40 oldest landings on `main` from 2026-11-15 on that carry a `Lym-Landing:` trailer |
| Landed | 2026-11-28 08:16 UTC (`97508444a`) to 18:23 UTC (`4c02bf38d`) |
| Recipes | 39 `darn`, 1 `tapestry` |
| Escape search | every first-parent commit on `main` after the first sampled landing, up to `9eb064333` (2026-12-03 11:21 UTC) |
| Exposure | about five days per run |

No commit on `main` between 2026-11-15 and the first sampled landing carries the trailer,
so an earlier run cannot be traced to by the rule this study uses.
Of the runs that can, the oldest were taken, which gives later commits the longest time to fix their bugs.

## Review findings fixed before landing

A finding is counted from a round's consolidated review, and as fixed when that round's fixer report
marks it `fixed` or `fixed-differently` (50 of the 242 are the latter).

| Row | BLOCKING | MEDIUM | LOW | NIT | All fixed | Raised | Median fixed per run | Runs with a fix |
|---|---|---|---|---|---|---|---|---|
| Plan review | 5 | 5 | 9 | 0 | 19 | 21 | 0 | 1 |
| Code-Review | 26 | 64 | 120 | 13 | 223 | 231 | 4 | 33 |
| PR-Review | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| All | 31 | 69 | 129 | 13 | 242 | 252 | 4 | 33 |
| Median per run, all rows | 0 | 1 | 2.5 | 0 | 4 | | | |

- Only the `tapestry` run has a Plan review row, so that row says nothing about other runs.
- No sampled run opened a pull request, so PR-Review reviewed nothing.
- 36 runs had a code review round; over those the median run fixed 4.5 Code-Review findings.
  The other 4 are study tasks with none.
- By the reviewer's class, the fixed findings are 148 `design`, 87 `consistency` and 7 `scope`.
- Of the 10 findings not counted as fixed, 8 are code findings held for the run's parent (3 of them
  re-raisings of 3 others), 1 plan finding was settled by a parent decision and 1 was deferred.

## Gate failures fixed before landing

Red-first is excluded everywhere. Every sampled run landed, so each failure below was cleared by a fix or a rerun.

### Test tier runs under a gate key

Each cell is failed / judged runs. An empty cell is a tier with no run under that key.

| Gate key | tier0 | tier1 | tier2 | Failed |
|---|---|---|---|---|
| `darn-write` | 8 / 157 | 5 / 84 | 1 / 82 | 14 |
| `code-burler-fix` | 3 / 89 | 1 / 47 | 0 / 36 | 4 |
| `finalize` | 3 / 84 | 1 / 84 | 1 / 84 | 5 |
| `card` | 1 / 89 | | | 1 |
| `parent-align` | 1 / 5 | 0 / 5 | 0 / 5 | 1 |
| `batch` | 0 / 5 | 0 / 3 | | 0 |
| `upkeep` | 0 / 3 | 0 / 2 | | 0 |
| `webster` | 0 / 1 | 0 / 1 | 0 / 1 | 0 |
| All | 16 / 433 | 7 / 226 | 2 / 208 | **25 / 867** |

- The median run had no failed tier run; the most in one run was 4.
  All 4 were `config-key-comment-sweep` iterating on a check its own task was adding.
- A run under a key is either the row's own gate or the same gate called by the agent in its session.
  The records do not tell them apart. An agent's test calls with no gate key are not counted.
- 6 further failed runs are set aside as judging no code: 4 abandoned and 2 timed out.
- Not every failure is a defect in the change.
  Three `finalize` runs failed on a timing or lock assertion in a package their landing did not touch
  (`beam-orch-reads-down`, `catchup-fetch-stops-start`, `discussed-payload-map-race`),
  and one `code-burler-fix` tier1 run on a user service manager error (`kde-window-placement-build`).
  Two tier2 runs failed with no failed test named.
  The records hold no tree identity, so a flaky failure cannot be told from a fixed one in general.

### Re-prompts by a row's gate entry

A re-prompt is a gate entry sending the writer back after its handoff, read from each run's status history.

| Row | Gate entry | Re-prompts |
|---|---|---|
| `Darn-Write` | `verify` | 8 |
| `Code-Burler-Fix` | `verify` | 21 |
| `Describe` | `Describe-Review` | 30 |

`Describe-Review` is a review of the change description and runs no test.
No other gate entry re-prompted. A failure a gate cleared without a re-prompt leaves no re-prompt here.

The 29 `verify` re-prompts:

| What preceded it | Count |
|---|---|
| A failed test tier run (4 of them tier0 only, 1 tier1 and tier2) | 5 |
| No tier run; the fix report names a comment line-wrap or line-length finding | 16 |
| No tier run; no report names the cause | 1 |
| A gate that spanned a night's machine stop | 4 |
| Every recorded tier passed; the records do not name the failed check | 3 |

## Escaped bugs

### How an escape was found and judged

1. For each later commit, every line it changes or removes was blamed at its parent with `git blame -w`.
   Markdown files, `testdata/`, blank lines and comment lines were left out.
2. 56 commits change a line a sampled landing wrote.
3. Each was read by its message and its traced lines, and counted when it corrects behaviour that was wrong.
   Features, refactors, renames, tuning, test restructuring and revisited design choices are not counted.
4. A counted escape is one pair of fixing commit and traced landing.

### Escapes whose traced lines carry the defect

| Fixing commit | Traced landing | Why it is a bug fix |
|---|---|---|
| `8e37cb65b` | `clone-reset-keeps-unpushed` | The new work check counted lock files of earlier layouts as ignored work, so a plain `clone --reset` was refused. |
| `52fb9a654` | `kde-window-placement-build` | A window kept a removed desktop as its home after its placement was recorded. |
| `997ccc9a3` | `kde-window-placement-build` | A window whose parent had no entry waited the whole 180 s, logged nothing and looked never to be placed. |
| `6c52dc984` | `kde-window-placement-build` | Homes were lost to new desktop ids after a reboot, and a placement that gave up left the window where it opened. The commit also adds behaviour. |
| `f9ec04981` | `kde-window-placement-build` | Windows past a desktop's grid were left outside every zone, and a window anchored on the viewed desktop instead of its parent's. |
| `4077c38ff` | `kde-window-placement-build` | A window with no known parent place counted from the viewed desktop and could skip a desktop with room. |
| `f64f3e70c` | `autonomy-unattended-level` | A mistyped `beam.autonomy` was dropped by the halt notices, so nobody was told why a run stayed off. |

### Escapes counted by the trace alone

These commits fix a bug, and `git blame` traces a changed line to the landing, but the defect is not in that line
or the landing had declared it.
They count under the trace rule and do not show that the landing introduced a bug.

| Fixing commit | Traced landing | Why it is a bug fix | Why the landing is not charged |
|---|---|---|---|
| `2d75c76dc` | `hardener-study-faults` | `clone --reset` removed unpushed records, board commits and ignored files. | The landing narrowed an older loss and said these were still removed. |
| `634be082a` | `hardener-study-faults` | A fetch that failed in the local repository was reported as an unreachable origin. | The traced line only wraps the fetch error. |
| `5272dd950` | `worktree-create-transient-net` | An origin whose path was gone stopped work as a refusal instead of leaving it owed. | The traced line is a test fixture. |
| `1cc2e3e8e` | `pr-session-mail-stand-ins` | Test git could open a password dialog and hang. | The traced lines are one test's own copy of the settings the fix centralises. |
| `da40dd217` | `card-gate-own-packages` | The landing gate could skip a tier on a pass of another tree. | The traced line is a list of gate keys given a named constant. |
| `62f846495` | `kde-window-placement-build` | The board showed a front queue number on a task that could not start. | The traced lines belong to the commit's other half, a settings section. |
| `62f846495` | `autonomy-unattended-level` | The same fix. | The traced line is in a test of the same settings section. |
| `132b6757f` | `gatecli-dotnet-redfirst-time` | A leaked test process failed the landing gate with no rerun. | The traced line is a test assertion on the leak message. |
| `56f209b9d` | `weaver-bench-fixes` | A recorded decision could not clear a failed batch without discarding its commits. | The traced line is one declaration in the verify path. |
| `65cc549bf` | `weaver-bench-fixes` | The status line recorded a role where it documents the row name. | The traced line gains the new field. |

### Not counted, though arguable

| Commit | Traced landing | Reading |
|---|---|---|
| `77320b323` | `card-gate-own-packages` | A card could break a repository-wide guard and pass its own gate; the landing had removed that step on purpose. |
| `5d45ab181` | `test-git-hermetic-network` | Test git could still reach a plain `http` origin; the landing had allowed that and said so. |
| `edf9502b3` | `jacquard-recipe`, `beam-member-parent` | A run with no stored record stopped only after its worktree was made, now refused at start. |

Counting all three would add 4 pairs, for 21 escapes, 0.53 per run.

## What the counts cannot show

- **A finding fixed is not proof that a one-shot agent would have made the same mistake.**
  The writer under review worked from a plan or a record, under repository rules and with gates in its session,
  so it is not the one-shot agent of the question, and some findings concern rules or records such an agent would not have.
  The counts are therefore not a measured floor on what a one-shot agent would ship.
- A finding is the reviewer's claim and its severity the reviewer's grade.
  "Fixed" is the fixer's own report; this study checked neither against the code.
- A gate failure is not a bug that would have shipped: it includes style checks, flaky tests,
  and a writer's repeated runs on one unfinished edit.
- The escape count is a lower bound for bugs and not for blame.
  A fix that only adds lines is not traced, a refactor that moved lines takes their blame with it,
  `git blame -w` was run without following moves, and a bug not yet fixed is not seen.
  Several `fabric` refactors landed inside the window.
- One reader judged which commits fix a bug and which traced lines carry it, with no second grading.
- The sample is 40 runs landed within one day of one hub, nearly all `darn`.
- Not counted: reviews inside the implementer row, the fix reviews, the description review's findings
  and what a writer corrected in its own session before any record.
- Halts are left out; [stop-classes-remeasure](stop-classes-remeasure.md) counts them.

## Sources

- Each run's records at its archive tag in the records repository:
  the round reviews and fixer reports under `_lym/reviews`, and `status.json` for the gate entries' re-prompts.
- The gate's test run records on the one machine, bounded to each run's start and `Finalize`.
  They are kept 14 days. A red-first run is recognised by its command.
- `main` for the landings, the later commits and `git blame`.

## Per run

Verify is the `verify` re-prompts, and failed tiers the failed tier runs under a gate key.
Escapes are pairs counted by the trace, with those whose lines carry the defect in brackets.

| Run | Plan fixed | Code fixed | BLOCKING / MEDIUM / LOW / NIT | Verify | Failed tiers | Escapes |
|---|---|---|---|---|---|---|
| `battencli-split-long-tests` | 0 | 3 | 1 / 0 / 2 / 0 | 2 | 0 | 0 |
| `shedcli-names-unreached` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `discussed-payload-map-race` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 1 | 0 |
| `worktree-create-transient-net` | 0 | 6 | 0 / 1 / 4 / 1 | 2 | 0 | 1 (0) |
| `gate-call-shows-slot-wait` | 0 | 6 | 1 / 3 / 2 / 0 | 1 | 1 | 0 |
| `reset-partial-commit-push` | 0 | 3 | 0 / 1 / 2 / 0 | 0 | 0 | 0 |
| `beam-member-parent` | 0 | 13 | 1 / 3 / 8 / 1 | 2 | 1 | 0 |
| `hardener-study-faults` | 0 | 17 | 0 / 7 / 10 / 0 | 3 | 2 | 2 (0) |
| `arras-visible-leftovers` | 0 | 3 | 1 / 0 / 1 / 1 | 1 | 1 | 0 |
| `battencli-wire-test-gofmt` | 0 | 2 | 0 / 1 / 1 / 0 | 0 | 0 | 0 |
| `creel-machine-outbound-flake` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `finalize-owed-tips-gate` | 0 | 5 | 0 / 3 / 2 / 0 | 1 | 0 | 0 |
| `catchup-fetch-stops-start` | 0 | 8 | 1 / 2 / 4 / 1 | 1 | 1 | 0 |
| `missing-origin-unreachable` | 0 | 7 | 0 / 2 / 5 / 0 | 1 | 1 | 0 |
| `review-fix-claims-checked` | 0 | 4 | 1 / 2 / 1 / 0 | 0 | 0 | 0 |
| `runpusher-removed-worktrees` | 0 | 5 | 0 / 1 / 4 / 0 | 0 | 0 | 0 |
| `darn-writer-measure-gates` | 0 | 4 | 1 / 2 / 1 / 0 | 0 | 0 | 0 |
| `bouncer-stalemate-uncommitted` | 0 | 4 | 0 / 1 / 3 / 0 | 0 | 0 | 0 |
| `gatecli-dotnet-redfirst-time` | 0 | 3 | 0 / 1 / 2 / 0 | 0 | 2 | 1 (0) |
| `pr-session-mail-stand-ins` | 0 | 9 | 2 / 1 / 6 / 0 | 1 | 0 | 1 (0) |
| `config-key-comment-sweep` | 0 | 9 | 1 / 2 / 5 / 1 | 1 | 4 | 0 |
| `beam-orch-reads-down` | 0 | 4 | 1 / 0 / 3 / 0 | 1 | 1 | 0 |
| `implementer-gate-time-measure` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `weaver-bench-fixes` | 0 | 5 | 1 / 1 / 3 / 0 | 1 | 0 | 2 (0) |
| `lock-holder-gates-first` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `darn-measure-rule-gaps` | 0 | 2 | 0 / 1 / 0 / 1 | 0 | 0 | 0 |
| `clone-reset-keeps-unpushed` | 0 | 9 | 1 / 5 / 3 / 0 | 2 | 3 | 1 (1) |
| `jacquard-run-profiles` | 0 | 4 | 0 / 0 / 2 / 2 | 1 | 0 | 0 |
| `batch-gate-tier1-own-packages` | 0 | 7 | 1 / 1 / 5 / 0 | 0 | 1 | 0 |
| `landing-ledger-own-tip` | 0 | 4 | 0 / 1 / 2 / 1 | 2 | 0 | 0 |
| `septim-farm-study` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `autonomy-unattended-level` | 0 | 7 | 2 / 3 / 2 / 0 | 1 | 1 | 2 (1) |
| `jacquard-recipe` | 0 | 12 | 2 / 3 / 7 / 0 | 1 | 1 | 0 |
| `card-gate-own-packages` | 0 | 7 | 0 / 2 / 5 / 0 | 1 | 1 | 1 (0) |
| `test-speed-effect-measure` | 0 | 0 | 0 / 0 / 0 / 0 | 0 | 0 | 0 |
| `review-fork-guard-ln-push` | 0 | 11 | 0 / 2 / 8 / 1 | 1 | 0 | 0 |
| `test-git-hermetic-network` | 0 | 4 | 0 / 0 / 3 / 1 | 1 | 0 | 0 |
| `creel-delivery-reed-tier1` | 0 | 4 | 1 / 0 / 3 / 0 | 0 | 0 | 0 |
| `kde-window-placement-build` (`tapestry`) | 19 | 28 | 12 / 16 / 17 / 2 | 1 | 3 | 6 (5) |
| `stop-settlement-table` | 0 | 4 | 0 / 1 / 3 / 0 | 0 | 0 | 0 |
| Total | 19 | 223 | 31 / 69 / 129 / 13 | 29 | 25 | 17 (7) |
