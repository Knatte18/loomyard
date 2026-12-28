# The plan for the code cuts

```yaml
date: 2026-12-27
commit: 30636220d
by: code-cuts-plan, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  all 31 cuts are made and on `main`, and `measures/table.md` joins their figures;
  the last comparison of the old and the new version was dropped by the operator's choice,
  because the cuts landed one by one among other work and no commit holds `main` without them;
  each cut has a file under `measures/`, named for its slug,
  among them cut 1, one abort check for all commands (`cuts-abort-guard`),
  cut 2, the copies of the JSON key merge and the file watcher (`cuts-json-keep-watch`),
  cut 3, the arbiter's copy of the tackler's attempt (`cuts-one-attempt`),
  cut 4, the decision path of a waiting child and the doubled watch states (`cuts-batten-decisions`),
  cut 5, one answer to which machine owns a run (`cuts-ownership-check`),
  cut 6, eleven hand-written atomic writes (`cuts-one-atomic-write`),
  cut 7, the copies of "does it run" and "is it locked" (`cuts-process-and-locks`),
  cut 8, one paced wait, one sleep and one keeper of a row's session (`cuts-one-paced-wait`),
  cut 9, the push child nothing starts (`cuts-old-push-child`),
  cut 10, fabric's hooks nothing sets, its unseen git hook and its unused reads (`cuts-fabric-unused`),
  cut 11, loom paths that can no longer occur (`cuts-loom-dead-paths`),
  cut 12, one wiring of the driver for batten and loom (`cuts-run-wiring`),
  cut 13, the second wiring of Drift (`cuts-drift-wiring`),
  cut 14, one reading of a gate run's result (`cuts-gate-reports`),
  cut 15, the repeated rules for what a gate runs (`cuts-gate-scopes`),
  cut 16, shared steps for a farm's releases and languages (`cuts-farm-releases`),
  cut 17, terminal operations nothing calls (`cuts-reed-dead-code`),
  cut 18, session code and test settings without a user (`cuts-session-leftovers`),
  cut 19, the typed send path no engine takes (`cuts-one-send-path`),
  cut 20, the rules both engines hold a copy of (`cuts-engine-shared-rules`),
  cut 21, the repeated steps to build an engine, a model and a prompt (`cuts-launch-wiring`),
  cut 22, the second copy of mail that leaves the hub (`cuts-mail-and-slack`),
  cut 23, second copies in board writes and reports and repeated board tests (`cuts-board-and-reports`),
  cut 24, small second copies in the dobby and the orch (`cuts-dobby-orch`),
  cut 25, plan and Weaver code nothing reads (`cuts-plan-weaver`),
  cut 26, one reader of code fences and of record sections (`cuts-record-parsers`),
  cut 27, copies of loading, looking up and moving a config key (`cuts-config-loading`),
  cut 28, config rewrites every hub has run (`cuts-old-config-rewrites`),
  cut 29, the readers of the dobby's old records (`cuts-old-dobby-records`),
  cut 30, the readers of old account and token files (`cuts-old-account-records`),
  and cut 31, test helpers and cases that stood in many files (`cuts-test-repeats`);
  of the operator's choices, `tools/plandag`, `tools/mdreflow` and `tools/wordswap` are removed (`cuts-tool-programs`),
  and so are `lym creel hold`, `release` and `forward` (`cuts-creel-verbs`),
  the choice of which request instructions the orch's role text names (`cuts-orch-instructions`),
  the table that sorts plan references with the log lines on bound plan handles (`cuts-ref-shape-table`),
  and fabric's hub-wide pull, three flags, stored commit pairs, records side of a merge, second status reader
  and rewrite of `fabric.warp_exclude` (`cuts-fabric-choices`),
  the wait loop's check on itself (`cuts-launch-wiring`),
  the second record of a farm machine (`cuts-farm-machine-records`),
  both menus, `--if-absent` and `--unless-name` of `lym reed add`, `lym config --set` without a hub,
  two settings of `reed.yaml` and the `cautious` batcher profile (`cuts-config-and-reed-options`),
  `lym loom run`, `lym shed run`, `lym loom validate-plan --rework`, the `MultiLLM` row,
  the recipe keys no recipe sets and the merge record's overlap block (`cuts-run-verbs-and-rows`),
  and the language-model driver with every verb of `lym shed` but `seed` (`cuts-llm-driver`);
  `lym rewrite reflow` and `lym rewrite swap` now do what `tools/mdreflow` and `tools/wordswap` did;
  nothing has yet acted on the rest of the plan.
```

This plan joins the fourteen reports in this folder into one list of cuts, in the order to make them.

## Answer

- **31 cuts keep behaviour.**
  Together they take out about 11,700 of 448,000 production lines and about 9,000 test lines.
  Every figure of lines is an estimate from reading, taken from the reports; no cut has been tried.
- **The gain is fewer places to fix, not a smaller or faster program.**
  Most of the cuts end a second copy of a rule, and several copies have already drifted into faults.
  Besides the number of tests and the size of the program, the only figure expected to move
  is the processes the tests start, in two cuts.
- **Three cuts, about 3,000 production lines, wait for the operator:**
  they remove code that carries old records over, and the other machines must have run it first.
- **Everything that removes a feature, a verb, a setting or a rule is the operator's choice**
  and stands in the board note `code-cuts-feature-choices`, with advice for each.
- **One finding did not hold:** a rewrite two reports took for finished runs again with each new release.

## The cuts, in order

Cuts that remove a source of faults come first, then the deletions, then what only shortens tests.
A cut stands later than its gain asks for where it shares files with one before it.
"Lines" are production / test.
"Waits for" names cuts that share files with it, and open bug entries that change the same code.

| # | Cut | What goes | Lines | Profile | Waits for |
| --- | --- | --- | --- | --- | --- |
| 1 | `cuts-abort-guard` | an abort check written at 209 places | 600 / 0 | solid | — |
| 2 | `cuts-json-keep-watch` | second and third copies of the JSON key merge and the file watcher | 430 / 100 | solid | — |
| 3 | `cuts-one-attempt` | the arbiter's copy of the tackler's attempt | 250 / few | solid | 1, `tackler-arbiter-fix-each-lacks`, `arbiter-lacks-tackler-fixes` |
| 4 | `cuts-batten-decisions` | a dead decision path, and a memory record declared twice | 310 / 260 | solid | — |
| 5 | `cuts-ownership-check` | the owner check spelled by each caller | 180 / 0 | solid | 1, `early-merge-leaves-ignored-files` |
| 6 | `cuts-one-atomic-write` | eleven hand-written atomic writes | 155 / 0 | solid | `atomic-write-leaves-tmp-files` |
| 7 | `cuts-process-and-locks` | copies of "does it run" and "is it locked" | 120 / 70 | solid | 5, `pid-records-without-start-time` |
| 8 | `cuts-one-paced-wait` | copies of a paced wait, a sleep and a kept session | 220 / 0 | solid | 4, 6, 7 |
| 9 | `cuts-old-push-child` | a push child nothing starts | 365 / 250 | solid | 1, 6 |
| 10 | `cuts-fabric-unused` | hooks nothing sets, an unseen git hook, unused reads | 545 / 190 | solid | 9, `origin-url-error-reads-no-origin` |
| 11 | `cuts-loom-dead-paths` | readers and checks for rounds, modes and values that cannot occur | 555 / 670 | solid | 8 |
| 12 | `cuts-run-wiring` | the second wiring of the Go driver | 160 / few | light | 3, 11 |
| 13 | `cuts-drift-wiring` | the second wiring of Drift | 160 / 75 | light | 11 |
| 14 | `cuts-gate-reports` | repeated readings of a gate run's result | 360 / 35 | solid | 8, `verified-tree-skips-gate-config`, `fixer-edit-check-skipped` |
| 15 | `cuts-gate-scopes` | repeated rules for what a gate runs | 570 / 170 | solid | 14, `embed-quoted-pattern-space`, `vscode-settings-bom-skipped` |
| 16 | `cuts-farm-releases` | frames no farm can ask for, repeated release steps, doubled tests | 290 / 410 | solid | 2, 15 |
| 17 | `cuts-reed-dead-code` | terminal operations nothing calls | 490 / 480 | solid | 6, 7, `tmux-dev-build-refused-at-boot`, `watchdog-retires-on-half-build` |
| 18 | `cuts-session-leftovers` | session methods, fields and test settings without a user | 145 / 390 | light | — |
| 19 | `cuts-one-send-path` | the typed send path no engine takes | 200 / not sized | solid | 18 |
| 20 | `cuts-engine-shared-rules` | rules both engines hold a copy of | 480 / few | solid | 1, 19, `hook-verbs-seed-stencils` |
| 21 | `cuts-launch-wiring` | repeated steps to build an engine, a model and a prompt | 330 / 0 | light | 12, 13, 15, 17, 20 |
| 22 | `cuts-mail-and-slack` | the second copy of mail that leaves the hub | 210 / few | solid | 7, `creel-carry-drops-answered`, `slack-give-up-timer-shared` |
| 23 | `cuts-board-and-reports` | second copies in board writes and reports, repeated board tests | 145 / 420 | solid | 2, 9, 21, `board-push-lock-refuses-starts`, `report-wake-mean-empty` |
| 24 | `cuts-dobby-orch` | small second copies in the dobby and the orch | 265 / 90 | light | 23 |
| 25 | `cuts-plan-weaver` | guards, unread state and a finished rename program | 520 / 330 | solid | 21, `delete-check-matches-strings`, `weaver-fixer-name-unrecorded` |
| 26 | `cuts-record-parsers` | seven readers of code fences, eight of sections | 195 / 0 | solid | 23, `plan-labels-read-in-fences`, `raddle-check-misses-refusals` |
| 27 | `cuts-config-loading` | copies of loading, looking up and moving a config key | 455 / 10 | light | 10, 24, `config-editor-undoes-partial-fix`, `old-dobby-logs-never-removed` |
| 28 | `cuts-old-config-rewrites` | config rewrites every hub has run | 1,590 / 2,440 | solid | 27, the operator |
| 29 | `cuts-old-dobby-records` | readers of the dobby's old records | 970 / 650 | solid | 26, 28, `relay-sent-ids-never-leave`, the operator |
| 30 | `cuts-old-account-records` | readers of old account and token files | 415 / 370 | solid | 28, the operator |
| 31 | `cuts-test-repeats` | test helpers and cases that stand in many files | 240 / 1,500 | light | 16, 22, 29, 30 |

The 240 lines of the last row are test support.
`code-cuts-compare` follows them all:
it joins the measured figures into `measures/table.md` and runs the last comparison of the old and the new version.

- **Five cuts can start first:** 1, 2, 4 and 18 at once, and 6 when its bug entry is fixed.
- **The longest chain is 13 cuts,** from the first to the last.
  When time runs short, stop anywhere: each cut stands alone, and the chain only keeps two writers out of one file.
- **Profile `light`** stands where a mistake shows as a failed test or a wrong text.
  `solid` stands where it could lose work, lose mail, drive a run twice, break a landing or leave tests out of a gate unseen.
- Before the first cut, `main` must come into the beam with the four fixes the project names.
  Three have landed there: `b02ffb2d6`, `da42d6594` and `97a5fa485`.
  `replay-crash-loses-commits` had not on 2026-12-27.

## What each cut should show

The method, `measures/method.md` in this folder, sets the smallest difference that counts.
It asks two whole gate runs of each cut, one of which can often be the last run of the cut before.

- **Number of tests falls:** 4, 9, 10, 11, 13, 15 to 18, 23 to 25, 28 to 31, and perhaps 3 and 19.
- **Processes the tests start:** 10 should lower them, since each checkout starts a script and up to two git processes today;
  17 should lower them a little.
  9 must not raise them.
- **Size of the `lym` binary** should fall in 28 and 29, and may in 1; the others are likely below the limit of 100 KB.
- **CPU time of a command** must not rise: `lym board list` in 2, `lym config gate --resolved` in 27.
- **Gate CPU time:** no cut is expected to pass the method's limit of 10 %.
- **No figure for certain, but one rule in place of several copies:**
  1, 2, 5 to 8, 12, 14, 20 to 22, 26 and 27.
  In 1, 2, 5, 6, 7, 8, 14, 20, 26 and 27 a copy already lacks a step or gives another answer than the rest.

## The findings over 500 lines, checked again

Each was looked up again in the source at the commit above: by searching for callers, and by counting lines.
No test was run.

| Finding | Report says | What the source shows |
| --- | --- | --- |
| Config rewrites | 1,600 / 2,400 | Holds but for one file. The code registers 44; 38 hold their mark in all nine hubs here, and 37 of those go. |
| One abort check | 600 / 0 | Holds. 209 places, each followed by a bare return, and one production run of the command tree. |
| The old push child | 365 / 250 | Holds. Only hidden flags reach it, and only tests pass them. |
| PR-Rework readers | 200 / 400 | Holds. No writer in the code, and no such round in any hub here. |
| Repeated session tests | 0 / 520 | The copies stand where named. Whether a case is covered was not checked again; cuts 18 and 31 ask for that. |
| Repeated terminal tests | 0 / 550 | As above. |
| The detached step loop | 650 / 1,500 | Not dead: every run of `lym batten run` goes through it. A change of design, so the operator's. |
| The check gate of `lym adopt` | 2,100 | In use. The seven files that hold it have 1,680 lines. The operator's. |
| The daily squash of the board | 900 | In use: this hub has it on. Its four files hold 700 lines. The operator's. |
| The hardener | 2,400 / 2,450 | In use. Its two packages hold 1,630 / 1,710. The operator's. |
| `lym burler` and standalone mode | 875 / 2,300 | Holds: the three packages have 830 / 2,290, and nothing else starts a standalone run. The operator's. |
| The relay between machines | 850 / 425 | In use: this machine relays. The operator's. |
| `helplint`, `machinecost`, `mdreflow`, `godocreflow`, `tokencount` | 540 to 1,700 each | The counts hold but for the tests of `helplint`, 147 and not 136. The operator's. |
| `testtiming -resources` | 540 / 200 | Holds: 580 lines in its files, of which two functions stay. The operator's. |
| Windows support, and fewer release paths | 650 and 500 | Not checked. Neither is a cut as it stands: one is a choice for the whole program, the other needs a design. |

## Dropped, and settled between reports

- **The rewrite of `fabric.warp_exclude` stays.**
  `cuts-base` and `cuts-state-copies` list `fabricengine/reinterpret.go` among the finished rewrites,
  since its mark stands everywhere.
  The code gives it a new id each time a release adds a path, so it is a mechanism in use.
  `cuts-fabric-engine` has it right as proposal C.
- **`claudeengine/reinterpret.go` goes.**
  `cuts-sessions` left it since one hub sets the key it reads; its mark stands in all nine hubs, so it never runs again.
- **The mechanism of the rewrites stays** with its three fields, which `cuts-state-copies` would remove:
  the next change of a value's meaning needs them.
- **`gitkit`'s template copy goes, and `hubforge` keeps its own.**
  `cuts-base` 12 would have `hubforge` call the functions `cuts-git-records` 3 removes.
- **The fold of `beam.autonomy_cells` and the old level name `halts` stay:** hubs here still hold the old form.
- **`selfexec` and the watchdog:** `cuts-state-copies` has their checks the wrong way round.
  `selfexec` waits for two sightings of a changed binary, and the watchdog acts on one.
  No cut builds on it; `watchdog-retires-on-half-build` holds the fault.
- **Where one finding stands in several reports,** the longest list was taken:
  `cuts-same-job-twice` 5 for atomic writes, `cuts-landing-review` 1 for model specs,
  `cuts-daemon` 9 with the places `cuts-terminals` adds for held locks.

## The rewrites that go

A hub that lacks the mark `reinterpreted-<id>` of any of these must run a current version once before cut 28:

- `agents-board-policy-skill`, `reed-board-policy-skill`, `batcher-active-retired`, `claude-pacing-weights-rescaled`
- `beam-autonomy-full`, `beam-autonomy-levels`, `beam-autonomy-two-levels`, `beam-per-task-settings`, `beam-pull-request-merge-in`,
  `beam-pull-request-modes`, `beam-triage-batch-cap`, `beam-triage-filer-wait`
- `drift-judge-ask-parent-default`, `drift-skip-file-retired`
- `gate-code-burler-fix-lints-comments`, `gate-diff-only-narrows-by-risk-and-scoper`, `gate-farm-tier-parallel-per-farm`,
  `gate-harden-live-copies-retired`, `gate-risk-profile-lays-code-settings`, `gate-rust-scoper-narrows-to-crates`,
  `gate-writer-keys-scope-own`
- `loom-code-auto-accept-escalates-blocking`, `loom-raddle-auto-approve-every-level`, `motif-discussion-interactive-every-level`,
  `orch-remote-control-off-by-default`
- `profiles-arras-dropped`, `profiles-autonomy-full`, `profiles-autonomy-levels`, `profiles-autonomy-two-levels`,
  `profiles-drift-judge-ask-parent-default`, `profiles-jacquard-blocks`, `profiles-jacquard-renamed-arras`,
  `profiles-pawl-default-dropped`, `profiles-per-recipe-blocks`, `profiles-pull-request-modes`, `profiles-triage-batch-cap`,
  `profiles-triage-filer-wait`

Six stay, since a hub on this machine lacks their mark: `beam-autonomy-off-on`, `profiles-autonomy-off-on`,
`gate-farm-enabled-names-every-farm`, `gate-hub-names-its-tmux-tier`, `gate-narrowing-acts-on-every-language`
and `language-scribe-code-skills`.

## Waits for the operator

- **Cuts 28 to 30** need every other machine to have run a current version.
  The board note `code-cuts-plan-decisions` holds the steps that show it.
- **The queue backstop, wired twice** (`cuts-state-copies` 7, 40 lines) is no cut yet:
  it falls away if the operator removes the mark it reads, and otherwise becomes a small cut of its own.
- **The scribe skill rename** (`cuts-plan-languages` 9, 78 lines) goes once `oddments`, `tenter-legacy`
  and the hubs on other machines hold its mark.

## Left out

These keep behaviour but have neither a figure they would move nor another reason than their lines.
Take them when the file is open anyway.

| Finding | Lines | Why it is left out |
| --- | --- | --- |
| Command adapters in `fabriccli` (`cuts-fabric-engine` 3) | 70 | repeated lines, no drift; cut 1 takes the abort check out of them |
| The lookup of the prime worktree (`cuts-daemon` 10) | 40 | no copy is wrong, and error texts would change |
| The opening of each report verb (`cuts-board-messages` 5) | 60 | no drift found |
| Call and page loops in the Slack client (`cuts-board-messages` 6) | 55 | no drift found, and three calls must stay apart |
| The second farm starter in the tests (`cuts-network` 9) | 50 | it buys the least and needs a changed rule |
| Poll loops written into tests (`cuts-base` 15) | 200 | 73 loops not read one by one; cut 31 gives them a helper |
| `SeedFabricConfig`, `minInt`, `indexOfInt` (`cuts-base`) | under 20 | too small alone |
| The conversion of a peer record in `gatecli` and `peercli` (part of `cuts-gate` 10) | under 15 | too small alone, in a package no other cut opens |
| `Request.Owned`, `Status.Activity` and `Landing.ParentBranch` (`cuts-state-copies` 9) | 65 | the study is not sure of the first two, and the third is one field |
| Rows of `machinecli` and `machinesetup` tests (`cuts-terminals` 9) | 80 | one reader's finding, never checked |
| Unreachable engine branches beside cut 19 (`cuts-sessions` 1) | 60 to 80 | a later step, once cut 19 has shown what the tests need |
| Working directory lookups, three-line refusals and small helpers (`cuts-same-job-twice`) | 150 and more | the study found no reason but lines |

Already held by an open entry, so no cut of their own:
three starters of one pusher (`pusher-stderr-discarded`), the watchdog's own binary check (`watchdog-retires-on-half-build`)
and the second tmux version floor (`tmux-dev-build-refused-at-boot`).

One more fault was found: `lym retro` opens the board without several of the checks its comment says it has
(`cuts-board-messages` 9).
Mending it changes behaviour, so it is filed as a bug and is no cut.

## Limits

- The reports read commit `30636220d`.
  `main` has moved since, and every place must be looked up again when its cut starts.
- The check of hubs and records covers the nine hubs on this machine alone.
- The bundles follow paths, not tries: a cut may turn out too large for one run, and can then be split at its numbered parts.
