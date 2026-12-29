# Research

Measurement studies of LoomYard's own runs and tools, grouped by topic.
A study is a single report file, or a folder that holds `report.md`.
A folder inside a topic groups a series of near-identical studies.
Each report records its own runs at a point in time and is not rewritten when the code changes;
only its preamble follows what became of the study.
A study commits its report with the figures the report needs, and no raw data, extracted tables or one-off scripts.
An older report names the commit that last held its data; `git show <commit>:<path>` reads a file from it.
Only an older study that is still open keeps a test beside its report, when its open question needs that test.

## The report preamble

Every report this index lists opens with a preamble, a fenced `yaml` block right under its title:

```yaml
date: 2026-12-03
commit: b7b1c294e
by: one-shot-comparison, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

- `date`: the day the study ran, as `YYYY-MM-DD`.
- `commit`: the `main` commit the study read or ran against.
- `by`: the slug of the run that wrote it, or who wrote it, and the model where an agent wrote it.
- `status`: one of `open`, `acted-on`, `declined` and `superseded`.
- `outcome`: what was done because of the study, each item with its landing commit or slug;
  for `declined`, why it was declined;
  for `superseded`, a link to the report of the study that replaced it.

The preamble holds these fields and no others.
A field the sources do not give is written `unknown`; `status` and `outcome` always have a value.
A new study starts at `status: open`.
Each study's entry in this index ends with the study's outcome, which may be shorter than the preamble's.
For an `open`, `declined` or `superseded` study that outcome opens with the status;
for an `acted-on` study it opens with none of the three.
A landing that acts on a study, declines it or replaces it updates that report's preamble and its index entry in the same landing,
and leaves the rest of the report as it was.
`cmd/lym/researchpreamble_test.go` holds every listed report to this.

## autonomy — runs without an operator

- [orch-unattended-rules](orch-unattended-rules.md) — which full-autonomy rules the orch role holds, and which wait for severe-halt and stall posts that are not built.
  Outcome: the dobby got the unbuilt posts, chases, reminders and warning, and the role the three rules (`eba83180a`, `severe-halt-post-stall-chase`; `1ed1c397b`, `chase-arbiter-unsettled-halt`).
- [stop-classes-2026-11-27](autonomy/stop-classes-2026-11-27.md) — which stops runs hit over two weeks, who settled them, a proposed settlement table, and the notices that fired for correct waits.
  Outcome: a settlement table now has the driver retry known stops (`e0e69cc36`, `driver-settles-stops`), and a background pusher retries network failures quietly, sending commits in clusters at most once per interval (`3fb0787e3`); the quiet notice still fires for the two correct waits of section 5.
- [stop-classes-remeasure](stop-classes-remeasure.md) — halts per landed run after the stop fixes, by class, against the 2026-11-27 count.
  Outcome: the arbiter's hold is written before its agent starts, so its verbs are no longer refused (`895a67e2a`, `arbiter-verbs-refused-no-hold`);
  it rules `decision` findings itself (`3229d5a47`), at every autonomy level since `1cf49012a`; halts were not counted again by this method.
- [stall-watch-holes](stall-watch-holes.md) — two weeks of runs that stood still with no one acting on them, and the five causes in the dobby's stall watch.
  Outcome: causes 2, 3 and 4 are fixed by `stall-watch-fixes` in the stall watch, with `lym beam chase-wait` for the orch;
  cause 5 is fixed, as a piecer may pause, hold, resume and revive the run it was started for, and no other (`piecer-hold-own-run`);
  cause 1 is fixed, as the activity reading reads an API error that ends a run's first turn,
  and a run with no API-error re-sends re-sends a standing stall once and ends when that does not clear it (`step-loop-idle-stalled-unbounded`);
  such a run waits out a stall on the usage limit and sends the turn once more at the reset.
- [run-fault-trial](run-fault-trial.md) — eight faults made on purpose in runs of the sandbox hub `lyt`, and which of them a run recovers from without a person.
  Outcome: open; the runs recovered from an ended writer, driver, dobby and creel daemon,
  a farm switched off had no effect on them,
  a conflicting parent change ended in a stop on a farm fault, an alternating test became a question,
  and of the three faults that need a fix, items 1 and 2, both from fault 7, are acted on.
  For item 1, the farm is sent the modules of every `go.sum` in the worktree,
  and a run that fails there for a dependency the farm lacks is run again on the hub's machine.
  For item 2, the conflict session reads the decision record and hands back a conflict whose sides ask for different results,
  which halts the landing.
  Nothing has yet acted on item 3.
- [goal-driven-research](goal-driven-research.md) — what it takes for agents to work for hours towards one stated goal, from published experiments, papers and Claude Code's own features, what lym has of it, each gap with options and a size, and the smallest trial worth running.
  Outcome: open; gap 9 is acted on (`run-note-default-project`):
  a run agent's note that names no project now goes into the project of the run's entry,
  and the sampler's prompt follows that rule; the study's other gaps stand as written.
- [snake-goal-trial](snake-goal-trial.md) — the first goal project, the game Snake in the sandbox hub `lyt`, from the interview on, and every place a person had to step in.
  Outcome: open; the goal was reached, and the asking state that outlived its dialog is fixed (`77686dfc4`, `ask-state-outlives-dialog`);
  so are the run that read `running` while it waited on a dialog and the early notice of that dialog (`dialog-wait-misreported`).
  Also fixed are the installed build writing over a dev build's stencils, the driver's gate resolving to the installed binary
  and the notice naming a plain `lym` (`installed-lym-reseeds-dev-hub`).
- [full-auto-stretch-2026-12-28](autonomy/full-auto-stretch-2026-12-28.md) — thirteen hours of runs on their own: the stops, the unused capacity, the orch's choices and what woke it, with five proposals.
  Outcome: open; the timing report now gives halted stops their time and counts their waits,
  `lym hindsight` answers the study's table of questions but the one on tests not run (`hindsight-verb`),
  lym tells the operator when a farm's threads change, with the time limits as they were,
  and the orch gets no mail of the three kinds proposal 4 names, but for a retried fault that lasts 15 minutes;
  a bug no longer waits on an enhancement, and the board-tidy agent, not the orch, drops the needless waits of proposal 2;
  proposals 3 and 5 stand.

## board — the rendered board and the policy for keeping it

- [board-policy-darn-default](board-policy-darn-default.md) — recipe wording in the shipped board policy that predated `darn` as the default, and where else it was checked.
  Outcome: the board policy's Tasks section was reworded to propose tasks under the default recipe (`6c53acb73`, `board-policy-darn-default`).
- [bolt-readme-settings-study](bolt-readme-settings-study.md) — which hub and beam settings the Bolt README should show, where each is read from, and what showing them costs.
  Outcome: the Bolt README got the `## Settings` section, and a `lym config` write that may change a shown value re-renders the board (`62f846495`, `board-readme-views`).
- [gui-contents-research](gui-contents-research.md) — what an interactive HTML view of a hub should show and let the operator do, by view, where lym holds each item's data, a must, should or later list, and the items the Go-template and htmx stack makes hard.
  Outcome: `lym view` and `docs/guides/hub-view.md` are built on the study (`hub-view-frame` to `hub-view-runs`, `hub-view-board-cost`);
  the Now, Runs, Board and Hubs layouts stand, and the Cost layout was built and later taken out.

## bug-hunt — code read for faults no test caught

- [bug-hunt-2026-12/guards](bug-hunt-2026-12/guards.md) — rules and guards an agent passes by accident in ordinary work, and private content that can leave the machine, with the fifteen shown by a test and filed as bug notes, those shown but left unfiled, the suspicions not shown and the places found sound.
  Outcome: open; `shell-guard-command-prefix` fixed the weaknesses `shell-guard-command-prefix`, `shell-guard-apostrophe` and `shell-guard-after-heredoc`, and `verify-pass-over-edited-tree`, `circling-accept-any-session`, `weaver-reset-drops-commit`, `remove-misses-hidden-untracked`, `run-agent-status-write`, `autonomy-set-by-task-session`, `merge-verbs-in-any-worktree`, `farm-run-sends-secret-file`, `selfreport-name-spellings`, `secret-file-names-missed` and `bench-pair-submodule-work` are fixed; `pull-request-text-secret` is not yet acted on.
- [interrupted](bug-hunt-2026-12/interrupted.md) — what is lost or stuck when lym is stopped between two steps that belong together, with the fifteen weaknesses filed as bug notes, those left unfiled, the suspicions not shown and the places found sound.
  Outcome: open; `decision-record-torn-write` and `stop-all-leaves-hub-paused` are fixed.
- [bug-hunt-fabric](bug-hunt-fabric.md) — faults read in the fabric, board, push and hub reconcile packages, with the twelve filed as bug notes, those left unfiled and the places found sound.
  Outcome: open; every filed fault is fixed, except that in `board-write-error-after-save` a file write failing after the save still returns an error; of the unfiled faults, the prime half of the hub-wide write's rollback is gone with the fold of the prime's config (`cuts-old-dobby-records`).
- [bug-hunt-gate](bug-hunt-gate.md) — faults read in the gate, gate slot, cold fixer, farm and drift packages, with the eleven filed as bug notes, those left unfiled and the places found sound.
  Outcome: open; card-line-kill-reused-pgid, gate-slot-inherit-any-holder, gate-run-record-name-collision, gate-slot-hold-bound-doc and card-verify-plan-edit-doc are fixed; the other filed faults are open.
- [waits](bug-hunt-2026-12/waits.md) — where lym can wait or try again for ever, with the thirteen places shown by a failing test and filed as bug notes, the suspicions that could not be shown and the places found sound.
  Outcome: open; `draft-stops-run-deadline`, `reed-op-lock-hung-tmux`, `farm-hold-silent-listener`, `slack-post-blocks-all-orchs`, `slack-dial-no-deadline`, `board-lock-behind-git-signer`, `hibernate-unread-trigger-untold` and `gh-token-bound-outlived` are fixed; the other five are not yet acted on.
- [bug-hunt-sessions](bug-hunt-sessions.md) — faults read in the session, mail, orch, autonomy, dobby and beam packages, with the twelve filed as bug notes, those left unfiled and the places found sound.
  Outcome: open; `creel-cross-hub-reply-sender`, `creel-journal-torn-mid-file`, `creel-machine-dedup-loses-mail`, `dobby-tidy-notice-stalls-tick`, `dobby-land-notice-ends-episode`, `dobby-watch-drop-hides-stop`, `beam-ready-skips-owner-check`, `beam-merge-parent-after-ready`, `orch-usage-limit-lost-on-save` and `shuttle-run-record-stale-save` are fixed, and the other filed faults are not yet acted on; of the unfiled faults, the autonomy module's forward files are now pruned.
- [hidden-failures](bug-hunt-2026-12/hidden-failures.md) — places where something went wrong or never ran and lym reports success, nothing or a wrong cause, with the fifteen filed as bug notes, those not shown and the places found sound.
  Outcome: open; of the fifteen filed weaknesses, `accept-drops-findings` fixed `accept-drops-findings`, `prose-only-finding-dropped` and `lens-without-report-unseen`, `farm-run-sends-secret-file` fixed `csharp-red-first-refusal-ok` and `junit-reader-takes-any-xml`, and `csharp-test-attributes-unseen` and `plan-parser-drops-card-text` are fixed; the other eight are not yet acted on; of the unfiled ones, the `DirtyPaths` case is fixed by `remove-misses-hidden-untracked`.
- [concurrent](bug-hunt-2026-12/concurrent.md) — faults that show when two processes, runs or machines touch the same thing at once, fifteen filed with a failing test each, with the suspicions not shown and the places found sound.
  Outcome: open; `intake-concludes-newer-agent` is not yet acted on; the other fourteen filed faults are fixed.
- [leftovers](bug-hunt-2026-12/leftovers.md) — what still relies on something the cuts of 2026-12-28 removed or merged, with the five weaknesses filed as bug notes, those left unfiled and the places found sound.
  Outcome: open; `card-fence-hides-labels` is fixed; the other four filed weaknesses are not yet acted on.
- [csharp-gate](bug-hunt-languages-2026-12/csharp-gate.md) — faults in how lym restores, builds and tests C# projects on this machine and on the farm, each shown by a run or a test and filed as a bug note, with what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [csharp-code](bug-hunt-languages-2026-12/csharp-code.md) — faults in how lym looks up C# names, checks plans, moves code, picks and judges tests and is set up for C#, with the seventeen filed as bug notes, four in quarry, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [bug-hunt-languages-2026-12/rust](bug-hunt-languages-2026-12/rust.md) — faults in how lym handles Rust projects, from the preset to the landing gates, each shown by a test and filed as a bug note, with those left unfiled, the faults in quarry, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [python](bug-hunt-languages-2026-12/python.md) — faults in how lym handles ordinary Python projects, from setup to landing, with twenty-two filed as bug notes, two in quarry, those left unfiled and what was tried without a fault.
  Outcome: open; nothing has yet acted on the study.
- [typescript](bug-hunt-languages-2026-12/typescript.md) — faults in the support for TypeScript projects, from setup to landing, with the eighteen filed as bug notes, three in quarry, what was tried without a fault and what was not tried.
  Outcome: open; `ts-scope-misses-package-names`, `ts-scope-misses-vitest-loaders`, `ts-scope-byte-order-mark` and `red-first-base-snapshot` are fixed; the other fourteen filed faults and the three in quarry are not yet acted on.

## burler — review rounds, lenses and fixers

- [arras-code-perch-yield](arras-code-perch-yield.md) — what the Code-Review perch found on 35 plan-reviewed arras runs and 40 darn runs of the same weeks: defects against test, docs, convention and scope findings, by round and lens, its cost, and a cheaper perch per recipe.
  Outcome: the code-tests lens left the review-code fans (`492ad0530`), and every starting profile runs the Code-Review perch for one round (`324ef1cda`); the reviewer models are unchanged.
- [arras-second-plan-review-worth](arras-second-plan-review-worth.md) — what the second Plan-Review round that `solid` gives arras found on the 10 runs that had one, sorted against the gates and Code-Review, its price, and whether to keep it.
  Outcome: parts filed from a Sketch run light, and only an arras part whose change crosses a trust or process boundary (tenting, the broker, release, the farm) keeps solid, the second Plan-Review round it buys.
- [sonnet-fan-bench](sonnet-fan-bench.md) — six first rounds of Discussion, Plan and Code-Review replayed with their full lens fans on Sonnet, against the recorded Opus rounds: defects each found, cost and time, and a model per perch.
  Outcome: open; nothing has yet acted on the study.
- [burler-fan-tuning-bench-2026-10-16](burler/burler-fan-tuning-bench-2026-10-16/report.md) — whether a tuned lens fan broadens a Burler review.
  Outcome: the tuned fan landed as `review-discussion`, with a walkthrough lens, a wider `existing-paths` and no off-lens escape (`005be19f8`); round one of Discussion-Review runs it by default (`118da09e9`).
- [burler-fork-review-audit-2026-10-16](burler/burler-fork-review-audit-2026-10-16/report.md) — a reviewer master that forks its review, fixes, and reviews its own fix.
  Outcome: stage 0, a fixer that checks its own fix with forks, was built (`005be19f8`) and extended to the later review segments (`4bf8eb40b`); the reviewer master that fixes, stages 1-4, was not built.
- [changed-symbols-review-check](changed-symbols-review-check.md) — whether a list of the symbols a diff changes, with where each is used, would have pointed reviewers at 18 defects they missed.
  Outcome: declined; the list is not built: it would have pointed clearly at none of the 18 and come near two, where the reviewers already had the place.
- [code-review-cost-per-input.md](code-review-cost-per-input.md) — what the Code-Burler-Review row's extra minutes went to between two sets of darn runs, mostly the wait for the assistant reviewer, with candidate cuts.
  Outcome: declined; the assistant reviewer whose wait it measures is off, and its three changes come first if that reviewer is ever turned on.
- [concrete-review-findings-2026-11-03](burler/concrete-review-findings-2026-11-03/report.md) — whether Plan and Discussion reviewers already write concrete findings.
  Outcome: declined; no stricter rule was added to the review stencils and the review bench was not run, since the findings already named their place and change (`524d7a931`).
- [edit-loop-notice-fires-on-fixers](edit-loop-notice-fires-on-fixers.md) — why every edit-loop notice came from a fix session that went on: the red-check's restoring edits, each counted as a return to earlier content.
  Outcome: open; nothing has yet acted on the study.
- [fixers-on-sonnet-2026-11-03](burler/fixers-on-sonnet-2026-11-03/report.md) — Plan and Discussion fixers on Sonnet against Opus.
  Outcome: the hub's `arras.yaml` sets the Plan-Review fixer to `sonnet[medium]` (Bolt commit `0f8402f045d`), while the shipped template still resolves to `opus[medium]`; the Discussion fixer stays on Opus, as recommended.
- [hardener-works-study.md](hardener-works-study.md) — whether the hardener's two fabric campaigns found and fixed real faults, kept focus and converged, and what they cost.
  Outcome: hardener rounds now raise what they drive and converge on one rule (`248543129`), and the six faults read in code were fixed (`7cb004818`, `hardener-study-faults`); the opus-against-`sonnet[high]` round comparison is open.
- [review-setup-audit-2026-10-28](burler/review-setup-audit-2026-10-28/report.md) — what each part of the review setup is worth, read from landed loom runs.
  Outcome: lenses retuned, light profiles review code solo (`6d92bff1a`, `review-setup-tuning`) and machine checks added (`0d3253133`, `validator-checks`); against review feeding on itself, a forked fixer checks its own fix, and a later round's new finding must be blocking and on a changed file (`44431fefa`).
- [session-fork-spike.md](burler/session-fork-spike.md) — whether a review forked over lenses from one session finds more than one reviewer.
  Outcome: fork-based cluster review was built into burler on in-session fork subagents (`87e4cf652`).

### lens-fan — the cost of the lens fan

- [lens-fan-cost-analysis.md](burler/lens-fan/lens-fan-cost-analysis.md) — the cost of the Burler lens fan on one run's reviews.
  Outcome: a required pre-fork read, a 6-call fork cap and fans fitted to each segment landed (`005be19f8`); the handler's holistic review still runs after the forks are spawned.
- [lens-fan-lab-phase0.md](burler/lens-fan/lens-fan-lab-phase0.md) — what the fan's forks read, and variants of the master's instructions.
  Outcome: variant D, a pre-read for the forks closed by a reading manifest, with a 6-call fork cap, landed in the fanned review stencils (`005be19f8`).
- [lens-fan-lab-phase1.md](burler/lens-fan/lens-fan-lab-phase1.md) — measured runs of the master-instruction variants.
  Outcome: the recommended D text landed (`005be19f8`), and round one of Discussion-Review later defaulted to a lens fan despite the advice to stay solo (`118da09e9`); the quarry kick-start pack for reviewers is open.
- [lens-fan-overlap](lens-fan-overlap.md) — per review, fix and writer fan, which lenses raise findings another lens also raised, which raise surviving findings alone, and which fans could shrink.
  Outcome: the `fix-code` fan was cut to three lenses, a new `fix-code-consistency` lens keeping every check of `fix-affected-set`; every other fan stays as it is.

## claude — Claude Code features

- [code-mode-bench-2026-11-16](claude/code-mode-bench-2026-11-16/report.md) — Code Mode and shell pipelines on the Plan writer, one sample per arm.
  Outcome: declined; Code Mode was not adopted for the Plan writer. A later web study corrected the `Poll` explanation of its flat turn count (`5b6fd5e54`).
- [code-mode-darn-bench-2026-11-17](claude/code-mode-darn-bench-2026-11-17/report.md) — Code Mode on a darn writer repeating one edit across packages, one sample per arm, and a check that the shell guard holds in a script.
  Outcome: declined; Code Mode was not adopted for the darn writer, whose output quality under it is unmeasured. The deciding bench the report describes has not run.
- [code-mode-web-research-2026-11-16](claude/code-mode-web-research-2026-11-16/report.md) — how Anthropic and users say to use Code Mode, each tip judged for lym's writers, and a correction to the bench's reading of `Poll`.
  Outcome: its guard check and darn-writer bench ran (`654879db8`); Code Mode was not adopted, and the Plan-writer arm that filters inside scripts has not run.
- [model-bench-sonnet-5-6](model-bench-sonnet-5-6.md) — Sonnet 5.6 against Sonnet 5.5 as darn writer and as Code-Review reviewer with a lens fan, one session each: speed, cost, quality by blind judges, and a model per role.
  Outcome: open; nothing has yet acted on the study.
- [token-refresh-margin-2026-12-11](claude/token-refresh-margin-2026-12-11.md) — the margin before expiry inside which Claude Code refreshes its OAuth access token, and whether `claude auth status` refreshes it, read from the installed program.
  Outcome: open; the margin was not found, since the program's logic is compiled bytecode, and `loginRenewAhead` stays at 15 minutes.

## cleanup — what to cut

- [unused-features-2026-11-18](cleanup/unused-features-2026-11-18/report.md) — verbs and config keys with no use in three weeks of transcripts and hub configs, as a candidate list for the operator.
  Outcome: `lym board retire-legacy` was later removed with other migration code (`3d3b48127`), `lym creel forward`, `hold` and `release` by the cut `cuts-creel-verbs`, and `lym config menu` and `lym ide menu` by the cut `cuts-config-and-reed-options`; the choice among the other listed verbs and config keys is open.

- [code-cuts-2026-12](cleanup/code-cuts-2026-12/report.md) — fourteen studies of what code can go with the same behaviour left, joined into one ordered plan of 31 cuts, with what was dropped, left out or is the operator's choice.
  Outcome: all 31 cuts are made and on `main`, and `cleanup/code-cuts-2026-12/measures/table.md` joins their figures; the last comparison of the old and the new version was dropped by the operator's choice, because the cuts landed one by one among other work and no commit holds `main` without them; each cut has a file under `cleanup/code-cuts-2026-12/measures/`, named for its slug, among them cut 1, one abort check for all commands (`cuts-abort-guard`), cut 2, the copies of the JSON key merge and the file watcher (`cuts-json-keep-watch`), cut 3, the arbiter's copy of the tackler's attempt (`cuts-one-attempt`), cut 4, the decision path of a waiting child and the doubled watch states (`cuts-batten-decisions`), cut 5, one answer to which machine owns a run (`cuts-ownership-check`), cut 6, eleven hand-written atomic writes (`cuts-one-atomic-write`), cut 7, the copies of "does it run" and "is it locked" (`cuts-process-and-locks`), cut 8, one paced wait, one sleep and one keeper of a row's session (`cuts-one-paced-wait`), cut 9, the push child nothing starts (`cuts-old-push-child`), cut 10, fabric's hooks nothing sets, its unseen git hook and its unused reads (`cuts-fabric-unused`), cut 11, loom paths that can no longer occur (`cuts-loom-dead-paths`), cut 12, one wiring of the driver for batten and loom (`cuts-run-wiring`), cut 13, the second wiring of Drift (`cuts-drift-wiring`), cut 14, one reading of a gate run's result (`cuts-gate-reports`), cut 15, the repeated rules for what a gate runs (`cuts-gate-scopes`), cut 16, shared steps for a farm's releases and languages (`cuts-farm-releases`), cut 17, terminal operations nothing calls (`cuts-reed-dead-code`), cut 18, session code and test settings without a user (`cuts-session-leftovers`), cut 19, the typed send path no engine takes (`cuts-one-send-path`), cut 20, the rules both engines hold a copy of (`cuts-engine-shared-rules`), cut 21, the repeated steps to build an engine, a model and a prompt (`cuts-launch-wiring`), cut 22, the second copy of mail that leaves the hub (`cuts-mail-and-slack`), cut 23, second copies in board writes and reports and repeated board tests (`cuts-board-and-reports`), cut 24, small second copies in the dobby and the orch (`cuts-dobby-orch`), cut 25, plan and Weaver code nothing reads (`cuts-plan-weaver`), cut 26, one reader of code fences and of record sections (`cuts-record-parsers`), cut 27, copies of loading, looking up and moving a config key (`cuts-config-loading`), cut 28, config rewrites every hub has run (`cuts-old-config-rewrites`), cut 29, the readers of the dobby's old records (`cuts-old-dobby-records`), cut 30, the readers of old account and token files (`cuts-old-account-records`), and cut 31, test helpers and cases that stood in many files (`cuts-test-repeats`); of the operator's choices, `tools/plandag`, `tools/mdreflow` and `tools/wordswap` are removed (`cuts-tool-programs`), and so are `lym creel hold`, `release` and `forward` (`cuts-creel-verbs`), the choice of which request instructions the orch's role text names (`cuts-orch-instructions`), the table that sorts plan references with the log lines on bound plan handles (`cuts-ref-shape-table`), and fabric's hub-wide pull, three flags, stored commit pairs, records side of a merge, second status reader and rewrite of `fabric.warp_exclude` (`cuts-fabric-choices`), the wait loop's check on itself (`cuts-launch-wiring`), the second record of a farm machine (`cuts-farm-machine-records`), both menus, `--if-absent` and `--unless-name` of `lym reed add`, `lym config --set` without a hub, two settings of `reed.yaml` and the `cautious` batcher profile (`cuts-config-and-reed-options`), `lym loom run`, `lym shed run`, `lym loom validate-plan --rework`, the `MultiLLM` row, the recipe keys no recipe sets and the merge record's overlap block (`cuts-run-verbs-and-rows`), and the language-model driver with every verb of `lym shed` but `seed` (`cuts-llm-driver`); `lym rewrite reflow` and `lym rewrite swap` now do what `tools/mdreflow` and `tools/wordswap` did; nothing has yet acted on the rest of the plan.
- [code-cuts-2026-12 measured together](cleanup/code-cuts-2026-12/measures/table.md) — each code cut's figures before and after in one table, with their sums for tests, test processes, git calls and binary size.
  Outcome: open; nothing has yet acted on the study.

## codex — the Codex engine

- [codex-feasibility.md](codex/codex-feasibility.md) — which Claude couplings stand between lym and the Codex CLI.
  Outcome: its engine plumbing and `codexengine` were built, with skills, guards and hook mail (`d35dd56dc`, `935fb407d`, `e3aedbc58`); the orch stays on Claude, and `codexengine` has no fork audit, transcript reading or pricing.
- [codex-spike-2026-10-24](codex/codex-spike-2026-10-24/report.md) — a hands-on spike of the Codex CLI: its pane, hooks and sessions.
  Outcome: `codexengine` was built from it, for single-session roles (`935fb407d`).
- [codex-twill-spike-2026-10-24](codex/codex-twill-spike-2026-10-24/report.md) — a fan of Codex forks with inherited context.
  Outcome: the stencils' Codex fork wording was checked against it (`40c66912c`) and launches set the subagent thread cap (`f8cc499cb`); no guard denies a spawn without `fork_turns: "all"`.
- [codex-hook-delivery-2026-10-28](codex/codex-hook-delivery-2026-10-28/report.md) — whether Codex can take creel posts through hooks.
  Outcome: creel delivers mail to Codex by `PostToolUse` and `Stop` blocks with the trust sentence, and wakes an idle session with `codex queue` (`e3aedbc58`).
- [stencil-engine-audit-2026-10-24](codex/stencil-engine-audit-2026-10-24/report.md) — the Claude-specific mechanics in the stencils, and what a second engine needs.
  Outcome: engine-keyed include blocks were built (`935fb407d`), Claude-only wording moved into per-engine copies held by a scan (`40c66912c`), and producers render for their launch engine (`3a8546350`); the orch stays on Claude.

### engine-trial — real Codex launches through lym

- [codex-engine-trial-home-sandbox-2026-11-03.md](codex/engine-trial/codex-engine-trial-home-sandbox-2026-11-03.md) — home, trust, sandbox and refusals.
  Outcome: the three filed faults, `run` taking no model spec, `open` refusing Codex and a test writing the real Codex home, were fixed (`cd897ef0b`).
- [codex-engine-trial-hooks-guards-skills-2026-11-03.md](codex/engine-trial/codex-engine-trial-hooks-guards-skills-2026-11-03.md) — hooks, shell guards and skills.
  Outcome: both filed faults, the hidden anchor that always died and the Codex state that always read unknown, were fixed (`dde941fcf`).
- [codex-engine-trial-pane-load-2026-11-03.md](codex/engine-trial/codex-engine-trial-pane-load-2026-11-03.md) — pane, sends, creel by the pane path, and load.
  Outcome: the three filed faults, an opened session never read idle, `asking` after Codex exited and no creel socket in the sandbox, were fixed (`6762816f0`).
- [codex-engine-trial-darn-e2e-2026-11-05.md](codex/engine-trial/codex-engine-trial-darn-e2e-2026-11-05.md) — a darn run with a Codex writer.
  Outcome: the sandbox's commit refusal and read-only Go cache were fixed (`fe2663d3f`), after which the resumed run landed; the landing credit block now credits Codex (`81e74d768`).
- [codex-creel-trial-2026-11-05.md](codex/engine-trial/codex-creel-trial-2026-11-05.md) — creel mail reaching Codex sessions through the new hooks.
  Outcome: the one filed fault, the extra pane line typed during an idle wake, was fixed (`af100b7bf`).

### astra — Codex Astra as a plan reviewer

- [codex-astra-solo-bench-2026-10-25](codex/astra/codex-astra-solo-bench-2026-10-25/report.md) — Codex Astra against solo Opus as a plan reviewer.
  Outcome: superseded; no change from this bench alone; later Astra benches tuned the reviewer, and Codex shipped as an optional non-gating assistant beside the Claude reviewer, replacing none (`935fb407d`).
- [codex-astra-solo-high-bench-2026-10-27](codex/astra/codex-astra-solo-high-bench-2026-10-27/report.md) — Astra at high effort against medium effort, solo, on one plan.
  Outcome: declined; high effort was not taken up for review, and the later assistant reviews on landed runs ran at `astra[medium]`.
- [codex-astra-fan-bench-2026-10-27](codex/astra/codex-astra-fan-bench-2026-10-27/report.md) — an Astra lens fan against the Claude fan on one plan.
  Outcome: declined; the cold-call lens fan was not adopted, and the Codex assistant reviewer's fan spawns forks that inherit its context instead (`935fb407d`).
- [codex-astra-fork-fan-bench-2026-10-27](codex/astra/codex-astra-fork-fan-bench-2026-10-27/report.md) — an Astra fan with real forks against the Claude fan.
  Outcome: forks with inherited context became the Codex assistant reviewer's lens fan, in the Codex `assist-fan` engine block (`935fb407d`).
- [codex-astra-context-parity-bench-2026-10-27](codex/astra/codex-astra-context-parity-bench-2026-10-27/report.md) — the Astra fork fan given the Claude reviewers' context.
  Outcome: superseded; no change from this run alone; the later tuned-prompt and block v2 benches kept this context, and their reading block ships in the Codex assistant reviewer (`935fb407d`).
- [codex-astra-tuned-prompt-bench-2026-10-27](codex/astra/codex-astra-tuned-prompt-bench-2026-10-27/report.md) — the Astra forked fan with a tuned reviewer prompt against the Claude fan.
  Outcome: its reading block, extended to block v2 and given a decision-record yardstick, ships as the Codex assistant reviewer's reading directions (`935fb407d`).
- [codex-astra-tuned-p1-high-bench-2026-10-27](codex/astra/codex-astra-tuned-p1-high-bench-2026-10-27/report.md) — the tuned prompt on plan P1 at high effort.
  Outcome: block v2 added a search for every reader of a changed symbol, the read behind this run's missed `BLOCKING` finding, and ships in the Codex assistant reviewer (`935fb407d`).
- [codex-astra-tuned-p1-med-bench-2026-10-27](codex/astra/codex-astra-tuned-p1-med-bench-2026-10-27/report.md) — the tuned prompt on plan P1 at medium effort.
  Outcome: block v2 added clauses for both missed `BLOCKING` findings, on card order and on every reader of a changed symbol; the shipped Codex assistant reading keeps the reader search (`935fb407d`).
- [codex-astra-tuned-p4-med-bench-2026-10-27](codex/astra/codex-astra-tuned-p4-med-bench-2026-10-27/report.md) — the tuned prompt on plan P4 at medium effort.
  Outcome: the reading block lived on as block v2 in the Codex assistant reviewer (`935fb407d`), which ran at `astra[medium]` on real darn runs.

### v2 — the Astra forked fan with reading block v2

- [codex-v2-p1-bench-2026-10-27](codex/v2/codex-v2-p1-bench-2026-10-27/report.md) — on plan P1: one high run against two medium runs.
  Outcome: block v2, less its card-order clause, and the 20-call fork cap ship in the Codex assistant reviewer's lens fan (`935fb407d`), which ran at medium effort on real darn runs.
- [codex-v2-p2-bench-2026-10-27](codex/v2/codex-v2-p2-bench-2026-10-27/report.md) — with a 20-call fork cap on plan P2: one high run against two medium runs.
  Outcome: block v2 and the 20-call cap shipped in the Codex assistant reviewer's fan (`935fb407d`); a rerun with gap-study texts aimed at its misses showed no gain.
- [codex-v2-p4-bench-2026-10-27](codex/v2/codex-v2-p4-bench-2026-10-27/report.md) — with a 20-call fork cap on plan P4: one high run against two medium runs.
  Outcome: block v2 and the 20-call cap shipped in the Codex assistant reviewer's fan although they gained nothing on `P4` (`935fb407d`); it ran at medium effort on real darn runs.
- [codex-p2-gap-texts-bench-2026-10-27](codex/v2/codex-p2-gap-texts-bench-2026-10-27/report.md) — on plan P2 with three texts from the gap study: two medium runs.
  Outcome: declined; the three texts showed no measurable gain and are in neither the lenses nor the Codex reading block that shipped (`935fb407d`).

### review — Codex reviews against Claude reviews

- [codex-review-bench-2026-10-25](codex/review/codex-review-bench-2026-10-25/report.md) — Codex as a Burler reviewer against Claude reviews.
  Outcome: Codex got a non-gating assistant seat beside the Claude reviewer, replacing none (`935fb407d`); the config template runs no assistant by default.
- [claude-review-gaps-2026-10-27](codex/review/claude-review-gaps-2026-10-27/report.md) — what the Claude lens fan misses that Codex Astra finds.
  Outcome: the check of each card against every other entered Plan-Review (`1ae03e17f`, `review-fix-claims-checked`); a Codex run of proposals 1, 2 and 4 showed no measurable gain, and the last two texts are declined.
- [codex-code-review-bench-2026-10-28](codex/review/codex-code-review-bench-2026-10-28/report.md) — the Astra forked fan as Code reviewer on two darn diffs.
  Outcome: Codex did not replace the Claude fan; its missed decision-record findings led to a yardstick line (`770d13362`), which ships in the non-gating Codex assistant's reading directions (`935fb407d`).
- [codex-review-yardstick-2026-10-28](codex/review/codex-review-yardstick-2026-10-28/report.md) — Codex code review with the decision record as yardstick.
  Outcome: the yardstick line ships in the Codex assistant reviewer's reading directions (`935fb407d`); the record findings it still missed on `fixer-overcap-review` led to no further change.
- [assist-fan-trial-2026-11-06](codex/review/assist-fan-trial-2026-11-06/report.md) — the first real run of Astra with the Code-Review lens fan as an assistant reviewer.
  Outcome: the first real fanned seat ran no lenses over a prompt conflict, since fixed (`77e7a9c75`); the Codex block still says `wait`, and docs still route every plan conflict to the plan fixer, as this trial found.
- [assist-verdict-2026-11-18](codex/review/assist-verdict-2026-11-18/report.md) — what Codex as the assistant Code-Review reviewer added and missed over the rounds of landed darn runs, with a verdict proposal.
  Outcome: declined; the extra Codex reviewer stays off, since Codex is disabled.

### darn-writer — the darn writer on Codex

- [codex-darn-writer-replay-neve-2026-11-15](codex/darn-writer/codex-darn-writer-replay-neve-2026-11-15/report.md) — Codex `astra[high]` doing the darn writer's work on a landed task, from a hand-built prompt.
  Outcome: superseded; the operator ruled the run did not count, as its session lacked Claude's starting point; Codex launches gained it (`f8cc499cb`, `40c66912c`), and the bench was rerun through the real producer (`96b20f1c8`).
- [codex-darn-writer-bench-neve-2026-11-17](codex/darn-writer/codex-darn-writer-bench-neve-2026-11-17/report.md) — the same darn writer replay with `astra[high]` through the real `Darn-Write` producer.
  Outcome: declined; Codex is not approved as a darn writer, since one small task is too little to judge by; the question lies with `codex-engine-parity`.

## creel — mail between sessions

- [creel-hook-delivery-2026-10-25](creel/creel-hook-delivery-2026-10-25/report.md) — creel mail delivery through a tool-boundary hook.
  Outcome: creel got the recommended `PostToolUse` delivery (`d52c4f678`), then `Stop` and idle-wake hooks with the reply rule in the system prompt (`ad248d99d`). Codex hook delivery followed (`e3aedbc58`).
- [creel-hook-channels-2026-10-28](creel/creel-hook-channels-2026-10-28/report.md) — which hook channels deliver a creel post, and which the operator sees.
  Outcome: creel delivery was rebuilt on the `PostToolUse`, `Stop` and `asyncRewake` hooks (`ad248d99d`), later changed so one mail reaches model and operator once (`0500886de`). Codex followed (`e3aedbc58`).
- [creel-midturn-trust-2026-10-28](creel/creel-midturn-trust-2026-10-28/report.md) — whether a mid-turn creel post gets acted on, and whether the operator sees it.
  Outcome: shuttle added a creel trust sentence to Claude sessions and delivered mid-turn mail visibly (`ad248d99d`), later without a `block` (`0500886de`). Codex sessions got the sentence too (`e3aedbc58`).

### audit — creel stage 1

- [creel-audit-2026-10-15](creel/audit/creel-audit-2026-10-15/report.md) — the stage 1 audit.
  Outcome: the filed defects (#657 to #664) were fixed and scenarios C1 to C13 added to the sandbox suite (`30641c51b`). The 2026-10-16 re-test confirmed the fixes live, but the llm smoke test still failed then.
- [creel-audit-2026-10-16](creel/audit/creel-audit-2026-10-16/report.md) — the first re-test.
  Outcome: the new findings were fixed (`cd501eb49`, `b1b481aaf`), the stencil warning last (`6993a6c98`). The llm smoke test was changed in `cd501eb49`; the 2026-10-17 re-test did not run it.
- [creel-audit-2026-10-17](creel/audit/creel-audit-2026-10-17/report.md) — the second re-test.
  Outcome: the three new defects (#699 to #701) were fixed (`9ab148898`), and creel commands stopped printing the stencil warning (`6993a6c98`).

## deepen-modules — where the hardest code asks too much of its reader

- [sessions](deepen-modules-2026-12/sessions.md) — what makes the session engine, the mail journal and the status bar hard to change, in three proposals.
  Outcome: resuming a session goes by one plan (`one-plan-to-resume-a-session`) and the mail copy keeps every field (`mail-copy-keeps-every-field`); the rest was dropped.
- [board](deepen-modules-2026-12/board.md) — what makes the board's engine hard to change, in five proposals.
  Outcome: one read of the board (`one-read-of-the-board`) and one way to open it (`one-way-to-open-the-board`) were built; the rest were dropped.
- [gate](deepen-modules-2026-12/gate.md) — what makes `lym gate test` hard to change, in five proposals.
  Outcome: why a run judged no code is named once (`one-cause-for-unjudged-gates`); the rest were dropped.
- [dobby](deepen-modules-2026-12/dobby.md) — where the dobby and batten ask a reader to know too much, in five proposals.
  Outcome: one rule for run slots (`one-rule-for-run-slots`) and one life cycle for the helper agents (`one-helper-agent-life-cycle`) were built; the rest were dropped.
- [fabric](deepen-modules-2026-12/fabric.md) — what makes fabric's engine hard to use and change, in four proposals.
  Outcome: one way to publish (`one-way-to-publish`), removals that keep work (`unasked-removal-keeps-work`) and one way to commit records (`one-way-to-commit-records`) were built; the rest was dropped.
- [loom](deepen-modules-2026-12/loom.md) — what makes a task's run and landing hard to change, in four proposals.
  Outcome: one closing sequence for landings (`landing-closing-sequence`) and one answer from a gate result (`one-cause-for-unjudged-gates`) were built; the rest were dropped.

## docs — the repository's own documentation

- [readme-refresh-module-layers](readme-refresh-module-layers.md) — which statements in the top-level `README.md` had fallen behind the code, and what replaced them.
  Outcome: the README was corrected (`abeb7b235`, `readme-refresh-module-layers`), the stale overview and help text fixed (`9fdace8a4`, `overview-and-loom-help-stale`) and the unverified table dropped (`e3f97e797`).
- [overview-and-loom-help-stale](overview-and-loom-help-stale.md) — which statements in the opening of `docs/architecture/overview.md` and in `lym loom --help` had fallen behind the code, and what replaced them.
  Outcome: both texts were corrected (`9fdace8a4`, `overview-and-loom-help-stale`), and the items left unchanged were fixed after (`271c9e0a9`, `stale-overview-help-leftovers`).
- [research-index-outcomes](research-index-outcomes.md) — what came of each study, how that was read, and what the studies an outside review cited led to.
  Outcome: each study's index line and report now carry an outcome line (`research-index-outcomes`).
- [outside-review-2026-12-03](outside-review-2026-12-03.md) — an outside agent's review of LoomYard: its strengths, eight weaknesses and proposals, and a priority.
  Outcome: halts were measured again (`56fa1f886`) and studies got outcome lines; a review catch count landed (`review-catch-count`), a file size cap and a one-shot comparison are released; CI and renaming were declined; the traffic and review points rest on older reports, of problems already fixed.
- [outside-review-2026-12-27](outside-review-2026-12-27.md) — an independent agent's review of the whole project: whether it is a good orchestration system, its faults, architecture, tests, history and readiness to be published, with 23 ranked findings.
  Outcome: open; F10, F22 and the missed C# extension methods are acted on (`bare-gate-test-tier0-only`), and nothing has yet acted on the rest.

## drift — the Drift stages

- [drift-whole-review-2026-11-04.md](drift/drift-whole-review-2026-11-04.md) — Drift as a whole: a map, a fault analysis and a reworked design.
  Outcome: the two interim repairs landed (`83735e65b`), then the rework: lym diffs captures in code against a sealed expectation, and a separate agent judges the values (`3882070d4`).

### csharp-trial — Drift on the C# sandbox hub

- [drift-csharp-trial-2026-11-03.md](drift/csharp-trial/drift-csharp-trial-2026-11-03.md) — the first trial.
  Outcome: the faults left open were fixed, among them a compare after review (`843a03f15`), the `drift.yaml` migration (`6ea0fe616`) and the arbiter stalled on an API error (`141aab413`).
- [drift-csharp-trial-2-2026-11-03.md](drift/csharp-trial/drift-csharp-trial-2-2026-11-03.md) — the second trial.
  Outcome: all three faults were fixed (`bd51b6529`, `71e3bb4c3`, `d33b3f64c`); the untried goal, an unintended regression on a real run, is still open.

## engines — candidate agent engines

- [gemini-antigravity-engine-study-2026-11-17.md](engines/gemini-antigravity-engine-study-2026-11-17.md) — the work to support Gemini CLI or Antigravity CLI as a third agent engine, measured against Codex.
  Outcome: declined; neither Gemini CLI nor Antigravity fits being driven by lym on a consumer plan.

## gate — where gate runs execute

- [septim-gate-bench](gate/septim-gate-bench.md) — `tier0`, `tier1` and `tier2` on the second machine with all cores and warm runs that run every test.
  Outcome: the gate farm was built to run tiers on Septim (`9bcd3c373`, `farm-tier-run`), and `TestFailBatch` no longer needs a git checkout (`bb240857e`, `webster-test-fixes`); concurrent runs there are still unmeasured.
- [septim-gate-measure](gate/septim-gate-measure.md) — `tier1` and `tier2` timed in WSL2 on the second machine, set against Neve's run records.
  Outcome: the gate farm was built for Septim (`8cc33e0e4`, `farm-core-connect`; `9bcd3c373`, `farm-tier-run`), and its start probes refuse mirrored networking (`abfd2cdc9`, `farm-start-probes`).
- [septim-farm-trial-2026-12-02](gate/septim-farm-trial-2026-12-02.md) — the first trial of the farm on Septim: pairing over SSH, start probes, disk changes, `apt-get` against its recordings, name resolution, and how tmux-tier tests fail on the farm.
  Outcome: tmux tests were fixed (`ee7f5e353`, `farm-tier2-green`), and a host switch (`93abe2e0a`, `gate-host-choice`) and SSH setup (`1021f40a8`, `septim-ssh-shortcut`) added; parity, peak memory and `/mnt/wslg` are still open.
- [septim-farm-tmux-tier-2026-12-02](gate/septim-farm-tmux-tier-2026-12-02.md) — why tmux-tier tests fail on the farm on Septim: no `SHELL` and no UTF-8 locale in a run, and the proposed fix.
  Outcome: every farm run got `SHELL` and a UTF-8 `LANG` (`ff14cb361`, `farm-run-shell-locale`), and `SHELL` later became `/bin/bash` (`ee7f5e353`, `farm-tier2-green`).
- [farm-tmux-rest-2026-12-02](gate/farm-tmux-rest-2026-12-02.md) — what still failed on Septim's farm after runs got `SHELL` and `LANG`, the causes found, and proposed fixes.
  Outcome: farm runs use `/bin/bash`, and the `loomcli` account and memory-cap failures were fixed (`ee7f5e353`, `farm-tier2-green`); `TestRunnerMode` failing nested and tracing the failed exec are still open.
- [septim-farm-study](gate/septim-farm-study.md) — how much work and how realistic it is to run tier runs in WSL2 on a second machine, with the code stored there or only held in RAM.
  Outcome: the farm was built, holding the sent tree and caches in RAM (`9bcd3c373`, `farm-tier-run`), and a tier can be kept local (`cf9dcd1ee`, `gate-tier-local-only`); C# tiers on the farm are still open.
- [farm-dotnet-live-trial](farm-dotnet-live-trial.md) — a .NET hub's fast tier on Septim's farm against the same tier locally: a `shared_build` tier never reaches the farm, and on the farm `dotnet` does not start.
  Outcome: both faults are fixed (`3a2f0a419`, `7164ad350`, `a13411626`, `a127d1b64`),
  and the timed farm runs were made in the study below and in [csharp-farm-trial](csharp-farm-trial.md);
  no warm .NET tree was built, as each farm run builds its own.
- [farm-csharp-offline-proof](farm-csharp-offline-proof.md) — a .NET hub's tier2 on Septim's farm, after the hub began sending each NuGet range's lowest version: it restores offline, `Microsoft.TestPlatform.ObjectModel` 17.12.0 included, and passes 138 of 138 as the local run does.
  Outcome: declined; nothing proposed to build: it proves that `83c515604`, already landed, works, and found no further package to send.
- [farm-build-store-timing](farm-build-store-timing.md) — `internal/gatecli`'s tier2 on Septim's farm, twice before and twice after its test farms began sharing caches: no change stands above the spread of one commit's repeats, and a test pins that the trim leaves linked caches alone.
  Outcome: declined; nothing proposed to build: the shared caches of `3bef79e21` stay, and the trim test landed with the study (`c8858dca6`).
- [dotnet-clr-crash-cause](dotnet-clr-crash-cause.md) — why `dotnet` aborts with `Internal CLR error. (0x80131506)` in the .NET fixture tests: 27 crashes, 25 of them in farm runs, and every crash report with the SDK's background workload update check still running.
  Outcome: the farm's .NET row set the workload update switch to `1`, which the SDK ignores; it now sets `true`, as do the local .NET fixture tests (`dotnet-workload-notify-off`).
- [farm-tier2-after-throttle](farm-tier2-after-throttle.md) — whole-tree `tier2` on Septim's farm before, under and after the `-p=2` throttle: `-p` explains the rise from 88 s to 203 s of median wall, and the one run after it took 87 s.
  Outcome: open; nothing has yet acted on the study.
- [pyt-septim-farm-trial](pyt-septim-farm-trial.md) — a Python hub's darn task with every gate call, all tier0, on Septim's farm: it landed with no fault, the farm got Python 3.12.16 and uv 0.13.9, and pytest passed 76 of 76 on three runs and 64 of 64 on the targets run.
  Outcome: open; nothing has yet acted on the study.
- [ts-farm-node-toolchain](ts-farm-node-toolchain.md) — the TypeScript sandbox hub paired with the farm: its vitest tier run there, and what the logs show of the Node toolchain.
  Outcome: the send of a Node distribution, which the study did not exercise, was then run and seen (`ts-farm-node-too-followup-f07ee1`).
- [ts-farm-node-dist-send](ts-farm-node-dist-send.md) — a gate call with a Node version the farm lacked: the listener's lines for the send, and the vitest tier's result on the farm.
  Outcome: open; nothing has yet acted on the study.
- [finalize-webster-gate-time](finalize-webster-gate-time.md) — where finalize and webster gate time goes per host and package, why Neve takes about three times Septim's time, and running the reached packages alone against splitting one call across both machines.
  Outcome: open; section 5's third step is acted on, as every test binary's entry point now links no `lymdirs`; the coverage gap in its open points is closed (`farm-skipped-tests-run-local`); placement, the split call and Neve's parallelism are not.
- [neve-gate-parallelism-bench](neve-gate-parallelism-bench.md) — whole-tree `tier2` on Neve at `-p=4`, 6 and 8: wall time, CPU, processes and load per setting, and a `-p=8` call that failed a load-bound test.
  Outcome: open; the broker smoke test's caller calls that end on the host's answer now run under the 30 s loaded cap, so the 3 s answer window that failed at `-p=8` is widened; raising Neve's fallback to `-p=8` is not decided.
- [peer-machines-live-trial](peer-machines-live-trial.md) — the peer link on Neve and Septim under WSL2: start, approval both ways and one tier 1 run on Septim, which passed 47 of 47 once Septim's approval named the hub, and a call after a revoke, refused for a release deploy instead.
  Outcome: open; the own-user probe's failure on native Linux, on a WSL-only interop check and a swap check whose way forward is WSL-only, is filed (`farm-probe-wsl-only-on-wsl`); the silent hub-less re-approve and the missing version verb are not acted on.
- [farm-new-cpu-gate-times](farm-new-cpu-gate-times.md) — a landing gate's `tier2` on Septim's Ryzen 9 9950X3D against the 9800X3D on the same two commits, at 16 and at 32 threads: 28 and 39 % less wall time at 32, of which the step from 16 gave 6 to 9 %, two gates at once, whose failures at 32 came from a limit on file watches, what `internal/gatecli`, the longest package, waits for, and three, four and six gates at once: three pass in 121 to 124 s, and six fill the farm's RAM root.
  Outcome: open; WSL on Septim now has all 32 threads and a file-watch limit of 512, up from 128; the farm tests' toolchain directory is filled in advance and the race in `TestUntilStop_EnvelopeCurrency` is fixed (`farm-pair-watch-limit-decisions`); the hub view's two restart tests now hold their port across a restart (step 5); the likely cause of the `lymnet/peerservice` failure in the round of six, a port held by a forked child, is removed but was not proven (`farm-load-test-failures`); the finding that three whole gates fit and six do not, the limit of 12 units and the policy reread are not acted on.
- [farm-disk-measure](farm-disk-measure.md) — whole gates on Septim with the farm's files on disk and in RAM, for LoomYard, a small and a large C# solution, one to four at once: a warm LoomYard gate takes 76 s on disk against 62 s in RAM, two at once pass on disk and three fail tests, C# gates do not feel the disk, and what each gate takes in memory.
  Outcome: open; the farm now keeps the temporary files of a run on disk in its RAM root (`farm-run-temp-in-ram`), and [the study after it](farm-disk-measure-decisions.md) measured one to four gates again (step 2), finds the wait for the disk gone, proposes a limit of three whole gates and sees no cause for steps 3 and 5; the races behind four of the five tests that failed are fixed (step 4), one of them in the hub view's server; the likely cause of the fifth failure, in `lymnet/peerservice`, a port held by a forked child, is removed but was not proven (step 4); steps 1, 3 and 5 are not acted on.
- [farm-disk-measure-decisions](farm-disk-measure-decisions.md) — whole LoomYard gates at once on Septim with a run's temporary files in RAM and the rest on disk: the wait for the disk is gone, eight of nine gates passed three at once, six of eight failed four at once on tests with fixed time limits, and the farm's shares per run suffice.
  Outcome: open; the three tests with fixed limits and the watchdog that missed a busy binary on a full CPU are repaired (step 2), but four whole gates at once were not measured again; the race in `TestPIDsWithEnv_FindsTheProcessCarryingTheEntry` is fixed in `PIDsWithEnv` itself (step 3, `pids-with-env-test-exec-race`); the farm server's log now holds its info lines, a run's fall back to disk among them (step 4); step 1 is not acted on.
- [farm-skips-run-b-followup-0332a0](farm-skips-run-b-followup-0332a0.md) — the first two landing gates that start the tests Septim's farm skips beside the farm run: the local tests started 84 s before the farm part ended in the second, and each gate started 48 of them against 154 before.
  Outcome: open; nothing has yet acted on the study.
- [farm-lock-files-followup-7cec45](farm-lock-files-followup-7cec45.md) — tiers in subfolders with their own lock files, run on a live farm: the npm, pytest and Cargo tiers passed, and a `uv run --locked` tier failed on a package download.
  Outcome: a tier whose command runs `uv sync` or a syncing `uv run` now stays on the hub's machine, naming why (`farm-uv-run-fails-offline`).

## glyph — glyphs in plans, and what Webster forks read

- [glyphs-against-paths](glyph/glyphs-against-paths.md) — ten landed Go tasks planned by Opus 5.6 and built by Sonnet 5.6 twice, with glyphs and with plain paths: no difference in wrong names or in the judged code, and a cheaper build with glyphs that may come from batching.
  Outcome: open; nothing has yet acted on the study.
- [glyph-audit-2026-10-12](glyph/glyph-audit-2026-10-12/report.md) — the Webster kick-start pack.
  Outcome: the Burler side of the pack was not built; Webster's pack was reshaped per card (`17ce60630`) and later removed (`c4ef8c0cd`).
- [glyph-audit-2026-10-13](glyph/glyph-audit-2026-10-13/report.md) — read-all-first forks against earlier Webster forks.
  Outcome: the end-of-prompt variant it proposed was built, with the pack in its own file (`53c50b40b`); the kick-start pack was later removed (`c4ef8c0cd`).
- [glyph-audit-2026-10-15](glyph/glyph-audit-2026-10-15/report.md) — the pack-file layout against read-all-first forks.
  Outcome: a per-card pack layout replaced the pack file as the default (`58d8c527a`); the kick-start pack was later removed (`c4ef8c0cd`).
- [glyph-audit-2026-10-17](glyph/glyph-audit-2026-10-17/report.md) — what Webster forks read.
  Outcome: the Webster kick-start pack was removed in every layout, since no layout lowered exploration against no pack; glyphs stay in plans and plan gates (`c4ef8c0cd`).

## hindsight — audits of a stretch of time in the hub

- [hindsight-20261229-062100](hindsight/hindsight-20261229-062100/report.md) — a night of fault fixes, from 2026-12-28 21:00 to 2026-12-29 06:21 UTC: waits between tasks that shared no changed file, drafts that waited while places stood free, and what woke the orch, with six proposals.
  Outcome: open; nothing has yet acted on the study.

## languages — hubs of a language

- [hub-several-languages](hub-several-languages.md) — what one hub of several languages gets today, place by place, three designs for it, and the tasks the recommended one takes.
  Outcome: a tier may now set its own `scoper` and `build`, and the hub's languages are derived from its tiers (`tier-names-its-language`); each language's tiers now narrow through their own row, a tier may name further input files, and a tier whose counter belongs to another language runs whole (`gate-scope-per-language`); the shell guard, session settings, cache trimming, setup report, lens sets and plan glyphs read every language of the hub (`hub-languages-around-gate`); a farm run goes in the language of its tier (`farm-run-tier-language`); the test-first check runs once per language of the changed tests, and a preset adds a language to a hub that has others (`second-language-setup`), which completes the recommended design's tasks.
- [csharp-run-trial](csharp-run-trial.md) — five real C# tasks on the sandbox hub `cs` from start to landing: time, cost and gate calls per run, and the faults they showed.
  Outcome: every report over landed runs now reads the runs of a hub anchored in a subdirectory; a gate call naming several .NET test projects now runs each of them, and a tier run that fails before any test runs names its log's last error line.
- [csharp-farm-trial](csharp-farm-trial.md) — the gates of four C# runs that add or change NuGet packages, and five direct gate calls, on Septim's farm: every kind of package tried works there, and the five faults they showed.
  Outcome: all five faults are acted on: a landing batch's gate now has its changes to tracked files discarded after each run (fault 1); and, for faults 2 to 5 (`farm-gate-unrestored-local`), a gate restores an unrestored .NET project before it places the run, and a call pinned to the farm is refused when that fails; every gate run turns the workload update check off; a restore on the farm makes no audit; and a run that fails before any test lists each distinct error line; decided on 2026-12-26 (`swappable-params-lens-ca1502`): `beam.gate_host` is `auto` for a small solution and `farm` for a large one, the farm's cache bound stays until two hubs meet it, no verb reports the sending time for now, and the orch makes the worktree a trial needs in a sandbox hub.
- [typescript-hub-trial](typescript-hub-trial.md) — a darn task on a new TypeScript hub: what its gate, test reach, landing and farm did, and one note per gap.
  Outcome: the `node_modules` finding was acted on: a TypeScript hub's agent sessions export `npm_config_yes=false` and use an npm cache of their own, so npx neither fetches unasked a package the project does not hold nor runs one cached outside that cache; the `fresh-hub-reconcile-notice` finding was acted on, since a new hub's clone now marks every config reinterpretation without applying it; the `hub-language-setup-by-hand` finding was acted on, since `lym config preset typescript` writes the guide's scoper, build step, tier, inert paths, refused raw runs and lens set into the hub's config; the `trial-writer-cannot-wire-hub` finding was acted on, since filing a task whose body asks its run to clone a hub, write hub-wide config or file tasks on another hub now warns that those steps are taken before the run; the `ts-farm-node-toolchain` finding was acted on (`ts-farm-node-toolchain`), since the hub was paired and its vitest tier passed on the farm with fnm's Node, with no change to lym; the `ts-language-skills-missing` finding was acted on, since the scribe plugin now ships TypeScript comment, testing and build skills and `lym config preset typescript` names them in `language.skills`; the other findings wait on their own notes.
- [mixed-language-run-trial](mixed-language-run-trial.md) — three tasks on a hub of several languages from start to landing: which needed an orch, which tiers each gate ran, and the faults they showed.
  Outcome: every fault is acted on: the tier 8 failure (`farm-uv-run-fails-offline`), faults 1 and 2, since a failure the parent already has is no longer blamed on the landing run and a finalize run with no verdict on the farm ends on the hub's machine, faults 3 to 5 (`bare-gate-test-tier0-only`), and fault 6, since a run's session leaves out the skills of languages its task does not name (`roles-load-all-language-skills`).

## loom — planning and agent instructions

- [one-instruction-per-job](one-instruction-per-job.md) — the jobs lym's stencils, orch role, specs and skills each instruct in more than one place, where the copies disagree, one shared text and its loading per job, and a PATTERN entry with a scan against new copies.
  Outcome: job 4, test economy, landed as the shipped fragment `loom-fragment-test-economy`; rows 1, 2, 3, 7 and 11 of the first table are settled in place, and `PATTERN-one-job-text` with its repeated-line list and phrase table holds off new copies; rubrics, the Bouncer's stencils and the arbiter's now include fragments, and a fragment may include one more; the rules writers and reviewers share, jobs 1 to 3 on the stencil side, 5, 6, 20 and 21 with row 10, each stand in one text, `loom-fragment-run-limits`, the final-summary spec printed by `lym loom description-rules`, `loom-fragment-card-claims`, `loom-fragment-rename-mechanic`, `loom-fragment-design-write-limits` and the raddle proposal spec, with their phrase rows; the rules for changing code, jobs 7 to 13 with rows 4 to 6, each stand in one text (`stencil-shared-code-rules`): `loom-fragment-external-tools` with the detached-process ban in the edit directive, the gate fixers' fix, what-to-leave and commit fragments, `implementer-fragment-card` and `implementer-fragment-report-fields`, the darn writer's measurement and docs-and-commits fragments, the shell guard's gate rule, `fan-fragment-run`, `fan-fragment-dispositions` and the `await-ready` engine block; Weaver still reports OK only when every gate passed, against decision 2's recommendation; the calls on a run, jobs 14 to 17 with the orch's side of job 3 and rows 8 and 9, stand in the run-calls spec printed by `lym loom call-rules` and in one orch file for the three review requests, `role-review-request.md`: the run's parent settles every call itself, following a recorded operator decision where one answers it, and the orch files a lym bug where `role-findings.md` sends it, as decision 3 recommends; the board texts, jobs 18, 19 and 22, each stand in one text (`skills-only-load-sources`): the intake rule set printed by `lym board intake rules`, the board policy's topic printed by `lym board policy operator-word`, one of the topic specs the `board-policy` skill now only indexes, and heddle's shipped `lym-build-places` entry, which every agent's instruction file carries.
- [one-shot-comparison](one-shot-comparison.md) — a one-shot Opus agent against LoomYard's landed result on three tasks: tests, a blind review, size, time and spend.
  Outcome: declined; it proposed nothing to build, and takes up point 1 of [outside-review-2026-12-03](outside-review-2026-12-03.md) on three tasks, against an agent with no review.
- [lean-arras-vs-darn-bench](lean-arras-vs-darn-bench.md) — the `lean` arras profile, a one-shot Opus plan and a Sonnet Weaver, against an Opus darn writer on two landed tasks: cost, time, tests and a blind review.
  Outcome: open; nothing has yet acted on the study.
- [harness-cost-bench](harness-cost-bench.md) — a darn run with profile `light` against one unreviewed Opus session on two landed tasks: dollars, tokens, changed lines, the plain diff's gate result and which Code-Review findings it still holds.
  Outcome: open; nothing has yet acted on the study.
- [parent-align-worth](parent-align-worth.md) — what the Parent-Align row's merge, gate and fixer found on 21 arras and 34 tapestry runs, what Finalize met after it and on darn runs without it, its price, and whether to keep it.
  Outcome: Parent-Align dropped from arras and tapestry, and Weave given a guard pass on the darn-guards key.
- [claude-md-rule-map-2026-10-29.md](loom/claude-md-rule-map-2026-10-29.md) — each rule of `CLAUDE.md` mapped to where lym's agents already get it.
  Outcome: the proposed headless-spawn and filesystem-link entries and scans landed (`bbba4ad00`), and `CLAUDE.md` was deleted after the rules only it held got new homes (`8cbd26dd4`).
- [plan-writer-audit-2026-10-24](loom/plan-writer-audit-2026-10-24/report.md) — the Plan writer's cost, rounds, wall time and `relevant.md` coverage.
  Outcome: superseded; a measurement; the re-measurement of Plan phase cost and size on 2026-11-08 superseded its cost figures (`5c7a821ac`).
- [writer-cost-remeasure-2026-11-08](loom/writer-cost-remeasure-2026-11-08/report.md) — writer lookups and Plan phase cost, re-measured on the tapestry runs after the Discussion lookup change.
  Outcome: a tapestry-sized note is now proposed as a Motif first (`c8e43ac48`); forking the lenses earlier, excerpts in place of whole-file reads and per-part Plan review are still open.
- [darn-writer-anatomy-2026-11-08](loom/darn-writer-anatomy-2026-11-08/report.md) — the darn writer's cost by token kind and activity, gate-wait cache rewrites, and what a writer that leaves gate failures to a fixer would save.
  Outcome: Opus stays the writer for code, and the `docs` and `driver` profiles write on Sonnet.
- [darn-cost-2026-11-08](loom/darn-cost-2026-11-08/report.md) — what a darn costs by phase, and a darn family against tapestry runs.
  Outcome: raddle was changed to run more darn parts at once (`15bdd976f`) and later to file fewer, larger parts (`8c2df4358`, `raddle-and-lens-cost`); the darn writer still defaults to Opus.
- [advisor-model-trial-2026-11-11](loom/advisor-model-trial-2026-11-11/report.md) — tuning a darn writer prompt for an Opus advisor; stopped before any rerun, with the advisor's settings key and what blocks a per-run advisor.
  Outcome: the missing per-run route landed as `lym shuttle run --advisor` (`25f46fc17`) and a three-task bench followed (`f98e284cc`); the prompt tuning itself is still open.
- [advisor-model-bench-2026-11-12](loom/advisor-model-bench-2026-11-12/report.md) — a Sonnet darn writer with an Opus advisor on three landed darn tasks, against their recorded Opus runs.
  Outcome: declined for now; no advisor config key was added and the darn writer stays on Opus, as the bench showed no quality gain and a saving that shrinks with task size.
- [plan-writer-bench-2026-11-12](loom/plan-writer-bench-2026-11-12/report.md) — a twill plan against a solo Opus and a solo Fable plan on one task.
  Outcome: declined as a default change, so the twill plan stays; a run profile can now turn the plan writer's lens forks off and plan solo (`b9f1e399d`, `plan-lenses-profile-key`).
- [reparent-running-task-2026-11-12.md](loom/reparent-running-task-2026-11-12.md) — every place a task records its parent or membership, and what a re-parent verb would write.
  Outcome: an orch procedure now moves a task by cancelling its run and starting a fresh one under the new parent (`43d4bc6ea`); no re-parenting verb was built.
- [lym-state-map-2026-11-15.md](loom/lym-state-map-2026-11-15.md) — every piece of state lym keeps, where it lives and whether git holds it, the steps of `lym adopt`, the adopt failures on record and a first-draft state machine of a run.
  Outcome: the adopt redesign that followed derives a run's state from tracked records (`27eefef65`) and runs adopt in the foreground over pushed state (`71d6ee1a0`).
- [adopt-build-revision-2026-11-16](loom/adopt-build-revision-2026-11-16/report.md) — what the remaining members of the beam `adopt-build` take, deliver and depend on after the run FSM and the orch's own-session resume landed, with revised bodies and decision records.
  Outcome: the revised members landed as the rest of the adopt redesign (`71d6ee1a0`).
- [writer-explorers-bench-2026-11-18](loom/writer-explorers-bench-2026-11-18/report.md) — the Discussion and Plan writers benched with and without explorer subagents.
  Outcome: declined; nothing changed, and both writers keep their explorer subagents.
- [darn-red-gate-rate-2026-12-02](loom/darn-red-gate-rate-2026-12-02/report.md) — why most darn writers hand a red verify gate to the gate fixer, and what a durable fixer-episode record should hold.
  Outcome: the fixer episode record and its report landed (`00b7499c1`, `fixer-outcome-record`; `1dc2db879`, `gate-report-fixer-episodes`); the writer's missing comment lint and the other listed fixes are still open.

### plan-split — splitting a plan into parts

- [plan-split-bench-2026-11-01](loom/plan-split/plan-split-bench-2026-11-01/report.md) — Parts-Write and Parts-Plan-Write against Plan-Write.
  Outcome: plan split stays off by default, and the parts gate now refuses an export that already exists or breaks a name check (`fe753d409`).
- [plan-split-tune-2026-11-02](loom/plan-split/plan-split-tune-2026-11-02/report.md) — round 1 changes to the plan-split writers, and their replay.
  Outcome: the round 1 changes landed (`fe753d409`) and both replay inputs joined, so no further tuning followed; plan split stays off by default.

## platform — where lym runs

- [lym-in-tent-trial](lym-in-tent-trial.md) — a trial of lym inside a tent of tenter v1.1.0 on the sandbox hub `sand`: mail, commands, hooks, git, processes, links and start time.
  Outcome: open; nothing has yet acted on the study.
- [linux-portability-survey.md](platform/linux-portability-survey.md) — what broke when the Go test suite first ran on Linux.
  Outcome: the Claude engine's path bug, the Windows-only tests and the slow board test were fixed (`1aa916654`); every finding was recorded as passing on 2026-07-15 (`5f8fe53af`).
- [sandboxing-options-2026-10-30.md](platform/sandboxing-options-2026-10-30.md) — sandboxing options for a closed area for lym.
  Outcome: declined; no `bwrap` area was built, and the closed area later built on Landlock was removed from lym for per-session confinement (`remove-closed-area`). Agent shells refuse the session bus (`2ed54e596`); the README warning is open.
- [landlock-area-2026-11-23.md](platform/landlock-area-2026-11-23.md) — whether a lym-started Landlock area closes the bus and other hubs' tmux without root, measured with a probe.
  Outcome: no ABI 8 area was built, and the proposed shell-guard rows against the session bus and hub tmux servers landed (`2ed54e596`); the area later built on Landlock ABI 9 was removed from lym for per-session confinement (`remove-closed-area`).
- [sandbox-without-new-kernel-2026-11-23.md](platform/sandbox-without-new-kernel-2026-11-23.md) — what closes the bus and other hubs' tmux on kernel 7.0 without root: a seccomp connect supervisor, measured with one probe, and with a second that tries to hide a socket from a process of the same user.
  Outcome: the shell-guard rows landed (`2ed54e596`). The seccomp supervisor was dropped for Landlock ABI 9 (`42dbd22ee`, `landlock-abi9-kernel-study`); the closed area later built was removed from lym for per-session confinement (`remove-closed-area`).
- [landlock-abi9-kernel-2026-11-30.md](platform/landlock-abi9-kernel-2026-11-30.md) — which kernel brings Landlock ABI 9, how Neve installs and rolls it back, and what the closed-area design loses, checked with a probe.
  Outcome: creel's area groundwork landed with a socket directory per hub and no `SCM_CREDENTIALS` sender (`12d67a1ed`, `area-creel-identity`); the closed area's Stage 1 was built on this study, and the whole area was later removed from lym, the confinement moving to the tenter module (`remove-closed-area`). Neve now runs 7.3.0-1007-oem, which answers Landlock ABI 11; the probe passed there on 2026-12-05, and the area's boot test ran there in full for the first time (`area-abi9-proof`).
- [landlock-cost-2026-12.md](platform/landlock-cost-2026-12.md) — what the closed area's Landlock ruleset and seccomp filter cost per process start, file operation and git step on Neve, measured with `tools/machinecost probe -landlock` at the study's commit.
  Outcome: declined; the restriction it measured was removed from lym with the closed area, for confining each session through the tenter module (`remove-closed-area`).
- [landlock-trials-2026-12.md](platform/landlock-trials-2026-12.md) — how Landlock behaves on Neve's ABI 11 kernel for each assumption the closed area rests on, tried in seven standalone programs outside lym.
  Outcome: declined; the closed area whose assumptions it tried was removed (`3f489b06d`, `remove-closed-area`), and so was the confinement per session that replaced it (`60beb0e38`, `00123295c`);
  before that, trial 7 led the area to close inherited descriptors (`f5da785ec`, `area-restrict-hygiene`), and trial 5 was measured further in the study below.
- [account-dir-trial-2026-12.md](platform/account-dir-trial-2026-12.md) — whether a Landlock layout keeps an area agent from changing what its next Claude Code session loads, measured in six real sessions and a grant set trial outside lym, with one recommended design.
  Outcome: declined; the design was for sessions inside the closed area, which was removed (`3f489b06d`, `remove-closed-area`), as was the confinement per session that replaced it (`60beb0e38`, `00123295c`).
- [area-access-probes-2026-12.md](platform/area-access-probes-2026-12.md) — whether Landlock's TCP port rule, a filter refusing UDP and raw sockets and one logging CONNECT proxy make the area's only network exit, and whether a session narrows itself to its own worktree inside the hub's domain, tried in standalone probes on Neve.
  Outcome: open; question 5 is open again: `lym area session`, which acted on it, was removed when the area's confinement moved to the tenter module; question 4 is acted on, as a background before-tool hook logs each Claude web search and fetch in the hub's web log, while the network exit is not built and Multipath TCP passing the port rule is unaddressed.
- [area-outside-needs-survey.md](area-outside-needs-survey.md) — every denial and every need outside the area that a hub's life meets inside a closed area, from two walks under `strace` on Neve, with a choice for each and the design questions, built by its walk test, `internal/areacli/survey_linux_test.go` at the study's commit.
  Outcome: declined; the closed area it walked was removed from lym, with the grant-list entries and the cgroup walk that acted on questions 1, 2, 3, 5, 6 and 8, for confining each session through the tenter module (`remove-closed-area`); `lym claude login` still hands Claude the terminal as its standard output (`area-claude-login-print`).
- [area-trial-lyt.md](area-trial-lyt.md) — agents started under tenter on the sandbox hub `lyt`, step by step from way out to hosts reached, each step's run and result.
  Outcome: open; a gate call from a tented agent gets a nested start with no access to the account's config directory or variables,
  though it still reaches the provider through the session's proxy, the agent policy lets the rm guard wrapper run,
  and the refusal of `git revert` stays but names `git restore`;
  the `lym reed attach --help` finding is corrected, and `lym reed attach` now refuses any positional word;
  steps 4 to 7 were tried in a second trial (area-trial-lyt-steps-4-7);
  nothing has yet acted on the other findings; steps 1 and 2 are green, step 3 is red, step 8, a host list, is green, steps 4 to 7 were not run in this trial.
- [area-trial-lyt-steps-4-7](area-trial-lyt-steps-4-7.md) — a second trial on `lyt` of the first trial's steps 4 to 7: reach from inside a tent, daily use, creel and cost.
  Outcome: open; step 4 is green, step 6 is green for a post relayed by the autonomy module with no direct post to the orch run, step 5 is red, since a restarted hub's orch is refused a start with tenting on, and step 7 is not run;
  the tenter start check's limit is raised from 30 s to two minutes,
  and a check its limit ends says so instead of blaming the lym binary;
  creel judges a sender tented by its own launch record, not the hub's switch, so a tenting hub's orch posts untented,
  and the refusal of a tented sender's mail to another hub's orch names the orch of the sender's hub as the way forward;
  a gate target typed from the worktree root now reaches a tier whose `dir` is a subdirectory;
  a hub-wide config write commits and leaves the push to the board's background pusher,
  so it no longer waits on the records push lock;
  a tented session's shell commands no longer read `~/.bashrc`, so none prints that it was denied;
  nothing has yet acted on the other findings.
- [area-trial-sandboxes-round-3](area-trial-sandboxes-round-3.md) — a third trial of tenter on the sandbox hubs `lyt`, `cs` and `sbone`: daily use and cost on `lyt`, and steps 1 to 5 on the other two.
  Outcome: open; a tented start is now refused while the hub's host git policy is missing or not approved, before any session starts;
  a hub's reconcile now removes a `{skip_file}` argument left in its drift commands and tells the hub's orch;
  a revive now names each session it leaves stopped, with the way out, and tells the orch above its run;
  the commit refused under an approved policy met a `lym` binary replaced while tenter started, which is now started again;
  the orch of a hub that lists a sandbox hub may now defer a run's drift baseline there,
  on the host and through the strand broker;
  nothing has yet acted on the other findings; `lyt` pause, resume and a hub restart are green and a tenting-on run took 6.6 min against 5.3 min off,
  while step 3 is red on `cs` and `sbone`, where no tented writer could commit before the host git policy was approved;
  after the approval a tented dotnet build failed the gate on `cs`, and on `sbone` the commit was refused again;
  step 4 is green on `sbone`, and step 5 ran on neither;
  step 3 was rerun on both and is still red (`trial-step3-rerun-cs-sbone`);
  a second rerun is green on `sbone` and `lyt` and red on `cs` at the tented tests (`trial-step3-rer-1b9c97-decisions`);
  a third rerun is green on `cs` (`trial-step3-rer-c9a015-decisions`).
- [trial-step3-rerun-cs-sbone](trial-step3-rerun-cs-sbone.md) — step 3 of the third trial rerun on `cs` and `sbone` with the tenter v0.13.0 agent policy: what refused each run, and the probe behind it.
  Outcome: the write probe now counts no write that lands in tenter's private home (`tent-probe-private-home`),
  and step 3 was rerun on both hubs and `lyt` (`trial-step3-rer-1b9c97-decisions`).
- [trial-step3-rer-1b9c97-decisions](trial-step3-rer-1b9c97-decisions.md) — step 3 of the third trial rerun with the write probe fixed: each hub's outcome, the loopback bind refused on `cs` and the load around each call.
  Outcome: open; no tented start was refused, `sbone` and `lyt` landed tented,
  and `cs` is red because the tent denies the loopback bind vstest needs;
  the tent now allows local TCP (`e9d520791`, `tent-local-tcp-blocks-vstest`), and a rerun is green on `cs` (`trial-step3-rer-c9a015-decisions`);
  the `session_bytes` overruns are traced to tented .NET restores,
  and docs/tenter-network.md records their measured basis (`tent-session-bytes-overrun`).
- [trial-step3-rer-c9a015-decisions](trial-step3-rer-c9a015-decisions.md) — step 3 of the third trial rerun on `cs` with local TCP allowed in its tent: the run's steps, its tented test calls, the budget overruns and the load around each call.
  Outcome: open; `cs` is green, landed tented as `a751c9b`, and keeps tenting on;
  tented sessions still overrun `session_bytes`;
  the orch is told which keys of a hub's approved policy lag the shipped one,
  and the missing worktree `.claude` prints no line (`tent-policy-lag-claude-notice`).
- [tenting-dotnet-nuget-denied](tenting-dotnet-nuget-denied.md) — why `dotnet restore` and `dotnet build` fail inside a tent on `cs`: MSBuild's worker nodes cannot bind their pipe in `/tmp`, and behind that NuGet cannot read `~/.nuget/NuGet/NuGet.Config`, with the grants that cure both and why the `/tmp` one should not ship as it stands.
  Outcome: open; the shipped agent policy took tenter v0.13.0's private `/tmp` and home, in which NuGet keeps its own config, and a read-only grant on `~/.nuget/packages`.
- [llm-code-run-unconfined](llm-code-run-unconfined.md) — every path by which lym, outside any tent, starts a process that runs code or config an LLM may have written in a worktree or in Bolt, with what closes each and one proposed change per path.
  Outcome: open; proposed changes 2 and 8 are made: `GOTOOLCHAIN=local` and `-mod=readonly` on the gate's prebuild, source key and package expansion and on `impactset`'s `go list` calls, and `GOTOOLCHAIN=local` on the farm's hub-side Go calls;
  path 9's change in gitexec is acted on,
  so lym's git runs only lym's own hooks and none of the repository's hooks, filters, merge drivers, ssh commands, credential helpers or signing programs;
  path 15 is closed as far as VS Code allows: lym launches task worktrees with no trust flag and records no trust, and the operator declines trust for them;
  paths 1, 3, 4, 5 and 6 are closed: while `shuttle.tenting` is on, gate tier commands and build steps, raw card Verify lines, Drift's capture and compare,
  the hardener's dev deploy and the rename checks run under tenter with the hub's one `_tenter/`, and a step tenter cannot start fails instead of running unconfined;
  proposed changes 10 and 11 are made: a hub worktree's tracked config file refuses executable and sourced-file keys, on load and on write, and `shuttle.tenting` is set only in the hub's default layer;
  for paths 9, 12, 13 and 14, a session launch under tenter is refused when its policy lets it write
  the repositories' git config, worktree config or hooks, the Claude plugin tree,
  a Claude session's account settings or credentials, Bolt's config directories, lym's install directory or the gate's prebuilt `lym` binaries;
  a write grant on a subdirectory or file beneath one of those directories,
  such as one plugin's install directory or `hooks/pre-commit`, is refused too,
  as the launch's probe walks every directory beneath and append-tests every regular file there;
  timed outside tenter on a copy of a Claude account's plugin tree of 8,841 entries,
  with every write made to fail as under a tent that denies the tree,
  that walk took 0.14 to 0.17 s, far under the check's time limit;
  lym writes no policy, and the other proposed changes are not made.
- [tent-grants-by-tool-query](tent-grants-by-tool-query.md) — whether every tented agent can run on one fixed read of the system directories, writes in the worktree and tenter's private `/tmp` and home alone, and a read-only grant on each tool's package cache at the path the tool names: per language the cache command, its time on Neve and whether the tool reads a read-only cache and writes elsewhere; the home files a tool still reads; the shipped grants the design removes and keeps; what the read on `/etc` opens; what breaks; and a verdict with the open questions.
  Outcome: acted-on; lym moved to tenter v0.16.0 and took its lym-agent fixture whole, `session_bytes` 1048576 included, with the per-hub `${agent_cache}`, the tent blocks of the language rows, the toolchain exec grants, the resolved `PATH`, the npmrc probe, the `/etc` `except` list, the removed git config grants, `required: true` and the private places' sizes.
- [wait-process-live-after-figures.md](wait-process-live-after-figures.md) — the anonymous memory of live waiting lym processes on Neve after the step-loop fold and the object-cache bound, by process kind, build and age, against the table from before the bound.
  Outcome: an idle go-git object store now drops its pack index with its cached objects, `gate test` waiting on a detached run releases what its reads loaded before it waits, the dobby and the pusher release the same in their waits, and a waiting process writes its heap report on SIGUSR1; no live profile has been taken.

## quarry — code search

- [quarry-glyph-evaluation](quarry/quarry-glyph-evaluation.md) — whether quarry's glyphs are right in Go, C#, Python, TypeScript and Rust, what the plan checks catch, how agents use quarry, what it costs, and the faults found.
  Outcome: open; fault 3 is acted on: the plan check names the files quarry could not read whole when a member is not found, and tells of a `Create` it cannot verify; fault 6 is acted on: `lym quarry` takes an absolute path inside the worktree; fault 8 is acted on: the plan check lists the neighbours of a misspelled Python or C# name; the other faults stand.
- [tsa-quarry-2026-10-24](quarry/tsa-quarry-2026-10-24/report.md) — ideas from tree-sitter-analyzer for quarry.
  Outcome: declined; the plan check already finds missed callers, and a monthly job reads the docs against changed code; the list of changed symbols in review prompts, tested by `changed-symbols-review-check`, is declined too, so nothing of the report is left open.

## raddle — splitting a Sketch into tasks

- [raddle-split-quality.md](raddle/raddle-split-quality.md) — what operators, orchs and the split perch revised in raddle splits, and the stencil changes that follow.
  Outcome: the proposed stencil and rubric changes were taken in (`9acc400f8`), and the size and `solid` rules were later tightened toward fewer, larger parts (`8c2df4358`, `raddle-and-lens-cost`).
- [raddle-stencil-tune.md](raddle/raddle-stencil-tune.md) — every raddle split's faults before and after filing, the stencil passage behind each, what would stop each, what a second review seat must check, and two trial calls of the tuned stencil.
  Outcome: the six stencil changes were taken into `contracts/stencils/raddle/raddle-template-agent.md` (`raddle-stencil-tune`); the mechanical checks were built into `internal/raddleparser` and `lym board merge` (`raddle-proposal-checks`); the second review seat it specifies is not built.

## reed — panes and Claude Code hooks

- [kwinplace-no-use-followup-7ae50c](kwinplace-no-use-followup-7ae50c.md) — whether the real KWin's `callDBus` reaches kwinplace's session-bus report method.
  Outcome: open; nothing has yet acted on the study, and its retile trial on the domain-user machine is deferred to the user note `kwinplace-retile-trial`.
- [psmux-tui-behavior.md](reed/psmux-tui-behavior.md) — the claude TUI under psmux on Windows.
  Outcome: lym's Claude engine was built to pass the prompt as an argument read from a file and to take the `shortcuts` footer as a ready marker (`ecb89ed63`).
- [reed-exploration.md](reed/reed-exploration.md) — what tmux on Windows supports with Claude Code: layouts, attach, resume, hooks and control mode.
  Outcome: lym's tmux module was built on the findings (`361407b36`): it hosts each agent in a pane and starts its `claude` without the inherited Claude Code variables, while the worktree columns and the rendered `window_layout` string are not in the built module.
- [reed-hooks-exploration.md](reed/reed-hooks-exploration.md) — Claude Code hooks and `claude agents --json`.
  Outcome: lym runs each agent as its own `claude` in a pane with `--session-id` and a `Stop` hook, not under the native supervisor; it denied the Agent tool (`ecb89ed63`) until that deny was lifted (`1ceaa0275`).
- [tmux-control-mode-probe](reed/tmux-control-mode-probe/report.md) — which tmux reads lym makes on timers, what they cost a hub server against one tmux control-mode client, and how far psmux supports control mode.
  Outcome: open; nothing has yet acted on the study.
- [typing-lag](reed/typing-lag/report.md) — key-to-echo time through plain tmux 3.6 and a reed server, with reed's options taken away one at a time and with busy sibling panes, measured with [its test](reed/typing-lag/typinglag_linux_test.go), and what a live hub's tmux server spends its CPU on and waits for.
  Outcome: open; nothing has yet acted on the study.

## retro — audits of landed runs

- [review-catch-count](review-catch-count.md) — the review findings and gate failures fixed before landing on 40 landed runs, and the later bug fixes traced to their lines.
  Outcome: declined; it proposed nothing to build, and was made in answer to point 1 of [outside-review-2026-12-03](outside-review-2026-12-03.md); a review fixer's own gate call now lints comments (`345b070cf`).
- [retro-20261116-115411](retro/retro-20261116-115411/report.md) — ten runs landed up to 2026-11-16T11:54:11Z, audited from their transcripts, with four proposals to the agent environment, most severe first.
  Outcome: all four proposals were acted on: the reviewer's diff is staged in pieces (`0acf880f6`), refusals say nothing ran (`a3b16a709`), and a rubric line was added and the clause deleted (`7ecfcaeb3`).
- [retro-20261223-153109](retro/retro-20261223-153109/report.md) — 17 runs landed up to 2026-12-23T15:31:09Z, audited from their records and transcripts, with six proposals to the agent environment, most severe first.
  Outcome: open; proposal 1 is acted on (`retro-reads-every-account`), as `retro.sh` now reads every account's transcripts and fails when it finds none; proposal 2 is done: Code-Review no longer reviews the change description's text, and Describe is told the changed tests left unrun (`code-review-skips-description`); proposal 3 is done: `lym loom lint-limits` checks help text length and test counts before a commit; nothing has yet acted on the other three.
- [bug-hunt-runs](bug-hunt-runs.md) — a read-only hunt for faults that break a run or lose data in the run engine's packages, the most harmful filed as bug notes and the rest listed with why they were left.
  Outcome: open; arbiter-attempt-torn-record and decision-record-inplace-write are fixed, the arbiter records and the decision record now written through an atomic replace; for the decision record that first covered the replace verb alone, and added decisions and rulings followed with `decision-record-torn-write`.

## rewrite — clean-room rewrites

- [shrink-estimate-2026-11-18](rewrite/shrink-estimate-2026-11-18/report.md) — how much smaller a clean rewrite of the seven most patched modules would be, with a `landingshed` spec for a pilot.
  Outcome: a `landingshed` simplification pilot cut 278 production lines where the study put about 600 to 800 on those spots (`6f7c251a2`); no clean-room rewrite has been run.

## single-repo — a hub as one repository

- [sandbox-1-setup-2026-11-21](single-repo/sandbox-1-setup-2026-11-21/report.md) — the first sandbox trial of the one-repository hub layout: creating the repository, cloning the hub and checking origin's refs.
  Outcome: declined; every check passed and no bug was filed, so nothing was changed for it, and the refusal of a clone from a task session worked as designed.
- [sandbox-2-tasks-2026-11-21](single-repo/sandbox-2-tasks-2026-11-21/report.md) — five darn tasks run to landing or abandon in a one-repository sandbox hub, with origin's refs at each checkpoint.
  Outcome: the plan-gated 403 behind the Finalize halt now reads as no branch rules (`895eab670`); the gap, a code landing onto a parent another landing had just moved, stayed open through trial 3.
- [sandbox-3-reclone-2026-11-21](single-repo/sandbox-3-reclone-2026-11-21/report.md) — a second clone of the one-repository sandbox hub, and a hand check for origin ref names built outside the records namespace.
  Outcome: the checks passed; code archive tags, seen outside the check landing under plain `refs/tags/`, now go to `refs/lym/code-tags/` (`2722a66ef`).
- [single-repo-undriven-cases](single-repo-undriven-cases.md) — a live drive of three one-repository fabric failure cases that no hardener round had driven.
  Outcome: the fault was fixed: a cancel's pending record now names the cancel as its re-run (`cd8090733`), and `lym fabric remove --remote` settles a record whose pair is gone (`7cb004818`).
- [weft-main-push-race](weft-main-push-race.md) — why pushes of the weft repository's `main` race on one machine, and a fix for each push path.
  Outcome: the catch-up now leaves a busy records push lock to a background pusher (`3fb0787e3`); one Bolt push lock, a landed check after exhausted retries and their own failure class are still open.

## speed — test and start time

- [darn-slowdown-measure](darn-slowdown-measure.md) — where full darn runs lost time between 2026-11-16 and 2026-11-22, by row, gate step, load and sub-second gate failures.
  Outcome: a verify gate's reports now run beside its tests (`42be7bcf7`), the review minutes got their own study (`52951233c`), and run transitions no longer wait on a push (`b4236816a`).
- [dobby-pass-wave-followup-004f87](dobby-pass-wave-followup-004f87.md) — the prime dobby's process starts, CPU and memory per hour after in-process passes were deployed, against the 2026-12-18 figures.
  Outcome: the dobby runs its pushers in its own process (`dobby-pass-wave-c21aa2-decisions`); the dobby's remaining CPU is still open.
- [darn-slowdown-study](darn-slowdown-study.md) — why landed darn runs took longer week by week from 2026-W44 to W48: profile mix, gate waiting against running, review, load and landing waits.
  Outcome: Finalize now narrows its gate on an unmoved parent, and the gate slot count was measured (`d193c1ae0`, `darn-gate-time-cut`); the longer Code-Burler-Review on Opus is still open.
- [gate-cpu-study](gate-cpu-study.md) — what uses the CPU in gate runs, the W44 to W45 verify jump, and ranked ways to cut test time.
  Outcome: `-parallel=12` (`4c3419960`, `gate-test-parallel-12`), a tier0 result cache (`c8da29a65`, `tier-result-cache-back`), a narrower Finalize tier0 (`4dc99a25d`, `finalize-tier0-merged-scope`) and test and service cuts landed; one link per call is still open.
- [hub-services-cpu-profile](hub-services-cpu-profile.md) — what the hub's long-lived services and `loom step` spend CPU on, from `/proc` counters, and ranked fixes.
  Outcome: fixes 1 to 6 landed, among them the dropped-entry check through git (`73d4e0898`, `record-history-check-cpu`) and a dobby tick that reads only changed runs (`81ad917b3`, `dobby-tick-judges-all-runs`); the pprof hook is still open.
- [batten-start-2026-10-18](speed/batten-start-2026-10-18/report.md) — the time of a batten start before the fast-start plan.
  Outcome: declined; no further per-transition cut was made, since the drive found no overhead beyond the commit and the row's own action (`5775dbfd6`). The live start numbers are still open.
- [gate-fewer-launches-2026-10-31](speed/gate-fewer-launches-2026-10-31/report.md) — new test binaries and launches per gate tier.
  Outcome: cut 2, one test binary per package for all tiers, landed after a trial (`6c5727df0`), and a tier now starts only binaries that hold its tests (`3aca2e50c`); one binary for the whole module was not built.
- [gate-fewer-binaries-trial-2026-11-01](speed/gate-fewer-binaries-trial-2026-11-01/report.md) — trials of fewer new test binaries per gate run.
  Outcome: one test binary per package, with the tier chosen at run time, landed (`6c5727df0`); the `TestMain` import cut was not adopted, and merging leaf packages is still untried.
- [fabric-test-speed-survey-2026-11-03.md](speed/fabric-test-speed-survey-2026-11-03.md) — where `internal/fabricengine` test time goes, and how to cut it.
  Outcome: pair templates (`46eae0061`), an in-process worktree list (`98057675b`), test folds (`516b2871e`) and most smaller levers landed; the proposed `rev-parse` trace reading on OSL-1046 is still open.
- [task-runtime-before-after-2026-11-06](speed/task-runtime-before-after-2026-11-06/report.md) — whether darn and tapestry runs take less active time since turn-savings, and how much of it P1 can claim.
  Outcome: superseded; nothing to act on; the run-slowness study of the same day re-ran its extraction and traced the darn growth to gates, the Finalize queue and row hand-over (`51e9ce84b`).
- [run-slowness-causes-2026-11-06](speed/run-slowness-causes-2026-11-06/report.md) — where a run's wall time goes, what made darn runs slower, and the changes that would cut it, ranked.
  Outcome: tier-only test binaries (`3aca2e50c`), unlocked Finalize gates (`d87a9ce24`), push-free transitions (`b4236816a`) and no tier 2 in the darn gate keys landed; side-by-side tiers, fixer-pass reuse, one `solid` Plan round and Sonnet fixers are still open.
- [tier1-test-revision-2026-11-06](speed/tier1-test-revision-2026-11-06/report.md) — where a tier 1 pass goes, which levers of the fabricengine survey still stand, which tests can fold, and the changes that would cut a pass, ranked.
  Outcome: ranked tasks 1 to 9 landed, among them tier-only binaries (`3aca2e50c`), the in-process worktree list (`98057675b`) and registered hub templates (`46eae0061`); a pass then read 65.4 s, short of the modelled 47 s (`202f18ec6`).
- [fabric-test-speed-remeasure-2026-11-07.md](speed/fabric-test-speed-remeasure-2026-11-07.md) — a whole tier 1 pass and an `internal/fabricengine` pass re-measured after the fabric test speed tasks landed.
  Outcome: the hub's tier commands were switched to `{test_targets}` and benched (`fbe313b13`); that pass read 63.9 s, not the expected 48 s.
- [fabricengine-per-test-times-2026-11-07.md](speed/fabricengine-per-test-times-2026-11-07.md) — the time of every `internal/fabricengine` test run one by one on a quiet machine, and what the slowest fifteen spend it on.
  Outcome: declined; nothing proposed to build; later changes ran several of its slowest tests in parallel (`bf05b2efc`, `d05198211`) and replaced the narrow tests with broad flow tests (`42172d7c2`, `fabric-tests-flows`).
- [test-targets-bench-2026-11-07.md](speed/test-targets-bench-2026-11-07.md) — a whole tier 1 pass and an `internal/fabricengine` pass after the hub's tier commands began using `{test_targets}`.
  Outcome: declined; nothing proposed to build, and the 48 s expectation lost its subject once `internal/fabricengine`'s narrow tests were replaced with broad flow tests (`42172d7c2`, `fabric-tests-flows`); the count of an unnarrowed pass was never taken.
- [fabric-test-cuts-remeasure-2026-11-08.md](speed/fabric-test-cuts-remeasure-2026-11-08.md) — the `internal/fabricengine` tier 1 time with and without the two test cuts of 2026-11-08.
  Outcome: declined; nothing to act on; the measured cuts stayed, and later changes cut and reshaped the package's tests further (`836cd4121`, `fabric-rules-into-core`; `42172d7c2`, `fabric-tests-flows`).
- [fabric-test-redundancy-2026-11-08](speed/fabric-test-redundancy-2026-11-08/report.md) — which `internal/fabricengine` tier 1 tests cover no block that other tests do not, and which could drop or fold.
  Outcome: its folds landed (`f2ac2bf73`), then its removable set was cut, with 188 test functions removed and 64 kept under `//testtiming:keep` (`cbdfc33db`).
- [fabricengine-shards-2026-11-09](speed/fabricengine-shards-2026-11-09/report.md) — whether running `internal/fabricengine`'s tier 1 tests as two or four shards cuts its wall.
  Outcome: declined; sharding was not built (`5b5c297bc`). Fewer git spawns (`e19a2e86d`) and fewer serial tests (`bf05b2efc`) followed; a sharding run on a quiet machine is still open.
- [fabricengine-spawns-2026-11-09.md](speed/fabricengine-spawns-2026-11-09.md) — `internal/fabricengine`'s tier 1 wall and git processes before and after `e19a2e86`, and the call sites still starting the most.
  Outcome: fabric's snapshot reader later took ref, `HEAD`, upstream, branch and worktree list reads in process (`13a9cfabe`, `fabric-reader-first`; `aabc7b09d`, `fabric-reader-rest`); `status`, `diff --cached` and `ls-remote` still start git.
- [testmap-upkeep-2026-11-11](speed/testmap-upkeep-2026-11-11/report.md) — three independent proposals, two by Fable and one by Opus, for keeping the per-test coverage maps fresh, compared side by side.
  Outcome: an upkeep pass was built (`eb059dd46`, `35f5f8670`), then dropped as costing more than it saved (`72b26d1af`); the maps were later removed (`077e1f48a`).
- [coverage-map-pilot-2026-11-12](speed/coverage-map-pilot-2026-11-12/report.md) — a pilot of the coverage map on `internal/adoptcli`: what building it costs, and whether its redundancy candidates hold up as deletable tests.
  Outcome: `lym gate redundant` was added with this pilot (`79f0eb4ad`) and later made to confirm candidates by mutation (`e97e2474d`); the verb and the maps were then removed (`077e1f48a`).
- [testmap-miss-causes-2026-11-15.md](speed/testmap-miss-causes-2026-11-15.md) — what sends a coverage-map upkeep pass into whole-package rebuilds, and where its time goes.
  Outcome: the upkeep pass was removed and the per-round bookkeeping cut, without narrowing the selector's misses (`72b26d1af`); the maps were later removed (`077e1f48a`).
- [testmap-payoff-2026-11-15.md](speed/testmap-payoff-2026-11-15.md) — whether the coverage maps' upkeep time pays for the gate time they save, and how fast they go stale.
  Outcome: the upkeep pass and the gate's map-based test selection were removed, leaving maps built on command (`72b26d1af`); the maps were later removed altogether (`077e1f48a`).
- [testmap-smart-build-2026-11-15](speed/testmap-smart-build-2026-11-15/report.md) — five ways to build and keep the per-test coverage maps more cheaply, weighed by three probes on `internal/loomcli`, with one recommended design.
  Outcome: the lean measure loop and build-on-command were adopted, and the gate's selection was removed unmeasured (`72b26d1af`); the maps were later removed altogether (`077e1f48a`).
- [redundancy-candidates-survey-2026-11-16](speed/redundancy-candidates-survey-2026-11-16/report.md) — the redundancy candidates of every package after one timed coverage-map build, and whether cutting them is worth tasks.
  Outcome: `lym gate redundant` was made to confirm candidates by mutation, since equal coverage hid distinct checks (`e97e2474d`); no test was cut from this list, and the maps were removed (`077e1f48a`).
- [redundancy-confirmed-survey-2026-11-16](speed/redundancy-confirmed-survey-2026-11-16/report.md) — the mutation-confirmed redundancy candidates of every package, and a read of 30 of them.
  Outcome: declined; the planned sweep of existing tests was dropped unrun and no test was cut on this list, and `lym gate redundant` was later removed with the coverage maps (`077e1f48a`).
- [redundancy-mutation-check-2026-11-16](speed/redundancy-mutation-check-2026-11-16/report.md) — which mutator confirms a redundancy candidate by mutation, and its cost on five packages.
  Outcome: lym's own mutator went into `lym gate redundant` (`e97e2474d`) and gained more operators (`9ce7233be`); it was later removed with the coverage maps (`077e1f48a`).
- [map-tooling-trial-2026-11-17](speed/map-tooling-trial-2026-11-17/report.md) — `lym gate test --map` and `lym gate redundant` run on `internal/durfmt` and `internal/boardengine`: cost, map agreement with single-test runs, leftovers, and the defects found.
  Outcome: zero test seconds were fixed, and timed-out or memory-capped mutant runs stopped counting as kills (`b904a1f80`); the maps and `lym gate redundant` were later removed (`077e1f48a`).
- [redundant-candidates-check-2026-11-17](speed/redundant-candidates-check-2026-11-17/report.md) — `lym gate redundant internal/boardengine` after the kill-count fix: its lists against the trial's 14 candidates, and five candidates read by hand against their covering tests.
  Outcome: mutants were extended to data literals and to single operands of boolean chains (`9ce7233be`); `lym gate redundant` was later removed with the coverage maps (`077e1f48a`).
- [coverage-map-measurement-2026-11-18](speed/coverage-map-measurement-2026-11-18/report.md) — the cost of a full coverage-map build, whether `lym gate redundant` runs, and a hand crosscheck of map entries against single-test runs.
  Outcome: both defects, the mutant that failed to compile and the Windows-only tests listed as failed, were fixed (`cac2f1789`); the maps were later removed (`077e1f48a`).
- [testmap-use-cases-2026-11-18](speed/testmap-use-cases-2026-11-18/report.md) — what the per-test coverage maps can do for lym and its agents: every use found in research and practice, ranked, with the top three argued and the rest ruled out.
  Outcome: the top three uses were built (`49c494cb4`, `6dbc7a058`) and uses 4 and 5 were not; triage was dropped (`a53551665`), then the maps and every use of them (`077e1f48a`).
- [mutation-trial-2026-11-19](speed/mutation-trial-2026-11-19/report.md) — `lym gate mutate` replayed on 20 landed diffs: mutants run, killed, survived and unjudged, the survivors judged by hand, and the decision to build the `mutation` report step.
  Outcome: the `mutation` report step was built with the bound changes (`6dbc7a058`), then removed with the coverage maps as costing more than it gave (`077e1f48a`).
- [testmap-use-measure-2026-11-21](speed/testmap-use-measure-2026-11-21/report.md) — what the reach turn, the mutation step and the triage lines changed in ten landed darn runs.
  Outcome: the triage lines were removed (`a53551665`) and unresolved tier-1 tests were mapped for reach (`e13faedc2`); the reach and mutation steps were then removed with the coverage maps (`077e1f48a`).
- [testmap-worth-evaluation](testmap-worth-evaluation.md) — every user of the coverage maps, what each has given against its cost, and which to remove.
  Outcome: the maps and every user of them were removed, keeping `testtiming -redundancy` and the red-first gate (`077e1f48a`); the later comparison of review findings without the reports is still open.
- [test-time-measure-2026-11-27](speed/test-time-measure-2026-11-27/report.md) — test and wall time of every package's tier0 and tier1 tests, the packages worth a cut and where build dominates.
  Outcome: slow tests were parallelised, stripped of push sleeps or folded (`51fbb0224`; `878c01a7f`, `push-backoff-test-sleeps`; `42172d7c2`, `fabric-tests-flows`); splitting the `fabriccli` scenarios is still open.
- [gate-fixed-cost-2026-11-27](speed/gate-fixed-cost-2026-11-27/report.md) — what each fixed step of a tier1 gate call costs, and one recommended change per step.
  Outcome: `lym` is now prebuilt only when a test may use it (`5db4e5c43`), and the hub's tier1 command dropped `go build ./...`, keeping `go vet` on the targets, in a config edit outside this repository.
- [test-speed-effect-2026-11-28](speed/test-speed-effect-2026-11-28/report.md) — wall and test time of the packages the test-speed cuts changed, before and after under the same load.
  Outcome: declined; the measurement proposed no change and the cuts stayed. The effects of the conditional `lym` prebuild and the moved PR-Review tests are still unmeasured.
- [finalize-time-2026-12-01](speed/finalize-time-2026-12-01/report.md) — where Finalize time went for the runs that landed on 11-30 and 12-01: batch wait, gate run and wait, merge and push, and why the phase read about 45 minutes a run.
  Outcome: the batch wait was narrowed, landing waits recorded and the timing report fixed (`ae8ad9660`, `finalize-wait-and-timing`); guard kills are now recorded (`203a623c9`, `gate-record-guard-kill`); failing Finalize gate calls are still open.
- [gate-slot-count-2026-11-30](speed/gate-slot-count-2026-11-30/report.md) — the hub's gate slot count read from the gate run records: tier1 throughput by runs side by side, and wait and run time per slot period.
  Outcome: the hub's `gate.slots` was set to 2 the same day, in a config edit outside this repository; the report's landing left the setting unchanged (`d193c1ae0`, `darn-gate-time-cut`).
- [gate-test-parallel-2026-11-30](speed/gate-test-parallel-2026-11-30.md) — tier1 gate runs with `-parallel=12` and tier2 runs with and without it: walls, failures and the load beside each run.
  Outcome: both tiers took `-parallel=12` in the hub's gate config (`4c3419960`, `gate-test-parallel-12`); measuring total CPU per run and tier2's wall again is still open.
- [fabric-core-remeasure-2026-12-01](speed/fabric-core-remeasure-2026-12-01.md) — fabric's test time, fixtures, test lines and gate scope before and after its rules moved into `internal/fabriccore`.
  Outcome: the missed target led to further cuts of the engine's tests (`1031baff2`, `fabric-engine-tests-collapse`; `42172d7c2`, `fabric-tests-flows`), and the engine's time was measured again in [fabric-engine-redesign-2026-12](speed/fabric-engine-redesign-2026-12.md).
- [fabric-engine-redesign-2026-12](speed/fabric-engine-redesign-2026-12.md) — fabric's lines, the engine's tests and time, and the git processes of each verb call before and after the engine redesign, against their targets.
  Outcome: open; git processes were cut further (`01ccb3803`; `09fd48822`), short of a target of half, which was accepted; no decision keeps or drops the line targets, and the later code cuts set none (board project `code-cuts-on-main`).
- [test-time-remeasure-2026-12-06](speed/test-time-remeasure-2026-12-06/report.md) — test and wall time of every package's tier0, tier1 and tier2 tests with their test and builder counts, the gate's fixed cost by step, why folding gatecli's and loomcli's tests showed no gain, and the packages worth a rewrite.
  Outcome: open; of the gate's fixed cost, an unchanged tree now reuses the stored `lym` build and a call that runs on this machine reads `git status` once, while the repeated `go vet` stays, as its own cache keeps a repeat cheap; `internal/fabriccli`'s tier1 scenarios were cut (`ts-fabriccli`); `internal/hubreconcile`'s walk decisions moved to tier0 and its tier1 walks were cut from 36 to 23 (`ts-hubreconcile`); `internal/beamcli`'s tier1 serial phase was cut by running its slowest serial tests in parallel and folding tests that each built a hub into subtests over shared rigs, but its tier1 total moved within the spread of a shared host and the full rewrite the study proposes is not built; `internal/boardengine`'s tier1 hubs were cut and shared; `internal/configsync`'s tier0 time was cut: the run-profile key move reads the registry once and parses a block's keys only when it holds an old one, and its hub base file decisions are tested as rows over bytes (`ts-configsync`); the rewrite of `internal/reedengine` and `internal/reedcli` acted on its rank 7 and 8 rows (`ts-reed`); the single scenarios of `internal/pairteardown` and `internal/boardcli` it left to a split were split; `internal/gatecli`'s farm decisions moved to `internal/farmcore` and are tested at tier0, and its farm integration tests share one live farm; its non-farm decisions moved to `internal/gatecore` and are tested at tier0, and its non-farm integration tests run as flows over shared hubs (`ts-gatecli-nonfarm`), but its tier1 and tier2 package times stayed within the spread of a shared host and above their 20 s and 30 s targets, as its farm tests take most of them; its farm integration tests were then cut, with a farm attempt's end decided in `internal/farmcore` (`ts-gatecli-farm`), taking its tier1 wall from 43.5 and 41.1 s to 37.2 and 34.6 s and its tier2 wall from 56.5 and 50.7 s to 36.7 and 38.5 s, the 36.7 s a call whose .NET farm run crashed the CLR and ran again on this machine, both still above their targets; no other ranked package has been acted on yet.
- [test-speed-remeasure-2026-12-07](speed/test-speed-remeasure-2026-12-07/report.md) — the test-speed changes' packages measured again with before and after runs back to back under the same load: the change per package and tier against the spread within each side, and what the packages that still miss their target spend their time on.
  Outcome: open; `internal/gatecli`'s shared farm flows run on two farms side by side, and its bound on heavy process trees serves tests in order and weighs a tree by whether it builds (`gatecli-speed-rest`); `internal/loomcli`'s tier1 waits were cut and its longest flows split (`83b144d63`, `loomcli-tier1-speed`), still above its target, as measured in [loomcli-tier1-remeasure-2026-12-07](speed/loomcli-tier1-remeasure-2026-12-07/report.md).
- [loomcli-tier1-remeasure-2026-12-07](speed/loomcli-tier1-remeasure-2026-12-07/report.md) — `internal/loomcli`'s tier1 before and after its waits were cut and its longest flows split, interleaved under the load the machine had: package time, summed test time and the slowest tests.
  Outcome: open; nothing has yet cut the fixture work of `internal/loomcli`'s tier1 flows.
- [test-speed-deep-analysis-2026-12-10](speed/test-speed-deep-analysis-2026-12-10/report.md) — where the test time of `internal/gatecli`, `internal/loomcli` and `cmd/lym` goes as a task's gate runs them, why the earlier cuts gained little, and the redesigns ranked by time saved per task gate.
  Outcome: `internal/gatecli`'s four farm-rig tests run at landing only, and its detached-run join waits a cap computed from the lease (rank 1, and rank 4 in part, `ts-gatecli-task-gate`); `internal/loomcli`'s fixtures end the pusher, one parent push flow runs, and its single-seam tests share hubs (ranks 2 and 5, `ts-loomcli-pusher`); every `cmd/lym` guard shares one parse and the guards run in parallel, taking `cmd/lym`'s package time from about 20 s to 8 to 9 s, part of that fall from load, since the before runs ran beside other test runs and the after runs alone (rank 7, `ts-cmdlym-one-parse`); `internal/loomcli`'s fourteen queued-Finalize and index-row tests became four flows over registered templates, with two of their rules moved to pure functions in `internal/landingshed`, which took a traced tier1 call from 32,424 git processes to 16,063, each flow running 2.3 to 3.4 s alone (rank 3, `ts-loomcli-queue-flows`); the parent push flow became four parallel flows, with its owed-tip and failed-push record rules moved to `internal/runpusher` and four `lym loom` verb rules to `internal/loomcore`, which took a traced tier1 call from 16,063 git processes, measured at `314b09edf`, to 15,587, each flow reading 2.4 to 4.6 s in a 10.6 s package call (rank 3 and rank 5 in part, `ts-loomcli-parent-push`); the package's other tier1 tests became one broad test per family and hub shape over registered templates, under a cap of 324 builder call sites, for a median of 11.59 s at tier1 and 22.24 s at tier2 in three calls each, while a traced tier1 call started 16,334 git processes against 15,587, since a hub copy is cheap and the pairs moved into template builds (rank 3 and rank 5, `ts-loomcli-families`); a later change made `internal/loomcli`'s tests copy one registered template per hub shape through one copy helper that ends the processes a copy's verbs leave; the landing queue keeps four flows and parent push two, their dropped cases held by tier0 rows in `internal/landingshed` and `internal/runpusher` (ranks 3 and 5); the rules `wiring.go`, `landingdeps.go`, `aheadwiring.go` and `pawlwiring.go` decided between their reads are in `internal/loomcore` with tier0 rows; a tier1 run of the whole package started 15,788 git processes before the templates were cut to one per hub shape, the landing flows cut and the rules moved, and 8,878 after; `internal/gatecli`'s task-gate tier1 read 10.9 and 10.7 s at a load of 10 to 12, under its 20 s target, as measured in [gatecli-task-gate-remeasure-2026-12-10](speed/gatecli-task-gate-remeasure-2026-12-10.md); the rest of rank 4 and rank 6 are open.
- [gatecli-task-gate-remeasure-2026-12-10](speed/gatecli-task-gate-remeasure-2026-12-10.md) — `internal/gatecli`'s tier1 in a task's gate after its farm-rig tests moved to landing, two calls at a quieter load against the 20 s target.
  Outcome: open; nothing has yet acted on the study.
- [test-git-call-sources](test-git-call-sources.md) — how many of seven git-heavy test packages' git processes come from fixtures and how many from the code under test, the builders, code paths and tests behind each, and where to restructure.
  Outcome: open; the production git layer's lookups were cut by `git-lookups-in-process`, which reads repository config and remote URLs in process; the template recommendation was acted on in all seven packages, by `hubforge-onerepo-fabric-teardown` for `internal/fabricengine`, `internal/pairteardown` and `internal/landingshed`, over templates that can now be one-repository hubs, and by `hubforge-batten-beam-board-fab` for `internal/battencli`, `internal/beamcli`, `internal/boardengine` and `internal/fabriccli`, with second clones still built per test; `batten-fabric-test-restructure` made `internal/fabriccli`'s tests share hubs and dropped verb runs that only restored a shared hub, a tier2 fall from 5,041 git processes to 4,720, and moved two `internal/battencli` catch-up tests onto one shared one-repository template, a fall from 9,345 to 9,300, both after figures from a run on tree 9c7c8085e, not on the tree that lands; later commits restored the `remove` run in the hub-mutation scenario's push-and-unwire step, which the before run also counted, and moved the dobby readings test of a parked run's slot onto one copy of the one-pair template, and no run measured either, so `internal/fabriccli`'s fall on the tree that lands is somewhat below 321; `battencli-code-share-restructure` folded the repeated create runs of `internal/battencli`'s three heaviest flows, a fall in code git processes from 587 to 381 in `TestWorktreeCreate_ForksFromTheBeam`, from 553 to 242 in the rows' `SeedChild` group and from 480 to 245 in their `FourRowRun` group, with the package at 8,476 git processes against 9,300 on tree 9c7c8085e, a fall that also holds other changes since that tree; `fabriccli-broad-flow-tests` cut `internal/fabriccli`'s code-under-test share by folding its scenarios into flows, sharing hub copies and dropping CLI re-tests of rules that core rows and the engine and teardown tests hold, a tier1 fall from 4,997 git processes to 3,971; `battencli-broad-flow-tests` then rewrote `internal/battencli`'s tier1 tests as a few broad flows, each over one copy of a shared template, which folds most per-test hub copies, pair creations and teardowns, a fall from 8,476 git processes to 5,464 in the package's tier1 run; `boardengine-broad-flow-tests` made `internal/boardengine`'s hub-scope reconcile cases share one hub of eight pairs in place of two hubs of thirteen, merged the failed-push case into the Bolt replay case's hub, replaced the one-repository Bolt replay case's second wired hub with a plain clone, built the owner write's fixture once per binary for each test to copy, put the run-scope reconcile case on a registered two-pair hub, and had `gitkit.CommitOnBare` write its commit with one `git fast-import`, a tier1 fall from 5,382 git processes to 4,090, a fall that also holds a sync test folded into the sync scenario and a dropped success row of the status push test; `boardengine-git-calls-rest` had a template copy write its folded board commit into its records bare in process, so a copy runs one git process, its amend, in place of the amend, the push and the push's children; `loomcli-pair-beam-git-cut` made `internal/pairteardown` hand over from copies of one primed pair template and `internal/beamcli` read its dobby runs in one flow, a fall in integration-test git processes from 3,452 to 2,448 and from 2,598 to 1,855, the `internal/beamcli` after figure from before its owner archive test gained one `git tag -d` call; it also made the landing flows of `internal/loomcli`, outside this study, copy the queue hub template, a fall from 5,447 to 5,058; a later `tier1` test cut of `internal/fabriccli` deleted its scenarios over pairs, merges and a clean hub and folded its add, push and sync tests into one flow over one hub; a later test cut of `internal/landingshed` moved its tests of a deleted directory's leftovers, which built a hub each, into its one hub flow; the rest of `internal/fabriccli`'s code-under-test share stays open.
- [git-call-census](git-call-census.md) — which git commands six git-heavy test packages run at tier1, by subcommand, argv shape and calling function, split into fixture and code, and the changes that let fewer git processes answer, ranked by calls saved.
  Outcome: open; ranks 1 to 5 and 7 and part of rank 9 were built (`boardengine-git-calls-rest`); the push's tracking-ref write, left without a proposal, and a first push's upstream write run in process (`fixture-pair-add-followup-603b7a`); ranks 6, 8, 10, 11 and 12 are still open.
- [kernel-count-spread-2026-12-18](speed/kernel-count-spread-2026-12-18.md) — how far each kernel count of the cost line moves over ten tier2 runs of `internal/reedengine` on one machine, beside CPU time.
  Outcome: open; the kernel counts are recorded and reported, and no call is judged against them yet.
- [bench-tier-times-neve-septim](bench-tier-times-neve-septim.md) — whole-tree tier 0 and tier 1 times on Neve and on Septim's farm and a tier 2 time on Neve, and what `lym gate report` lacks for Septim's tier 2 and for a comparison with earlier runs.
  Outcome: open; finding 1 is acted on by gate-report-slowest-tests, after which `lym gate report` lists each tier run's tier, host, wall and CPU seconds; findings 2 to 4 are still open.
- [run-time-savings-study](run-time-savings-study.md) — where a week of landed darn runs and two weeks of arras runs still spend time they need not, read from reports, run records and code, with each place ranked by minutes saved per run.
  Outcome: open; rank 2 is declined, since a break the import graph cannot see must stop the landing rather than reach the main branch, so Finalize runs every tier over the whole tree at each landing; rank 3 is declined, since the Bouncer already verifies reported BLOCKING fixes before it escalates, 64 of the 67 round-1 continues, of every kind, answered a decision-class escalation while 3 were budget continues over open BLOCKING entries, and in 16 of the 31 runs whose round 2 raised a BLOCKING finding it was a defect the round-1 fix introduced or round 1 missed; ranks 1, 4 and 5 are still open.

## survey — ideas from outside projects

- [pocock-skills-2026-11-19](survey/pocock-skills-2026-11-19/report.md) — what LoomYard could take from Matt Pocock's skills repository: each candidate's landing place, gain, cost and verdict, with the three best written as board notes.
  Outcome: merge danger and the tautological-test finding (`6d3a916f4`) and the red-first bug gate (`d35c62607`) were built, and so was the three-part test, as the bar for a new PATTERN entry (`pattern-entry-earns-place`); the other three "Adapt" candidates are judged again in the survey below.
- [pocock-skills-2026-12-28](survey/pocock-skills-2026-12-28/report.md) — what changed in Matt Pocock's skills repository since the survey above, which of his choices he reversed, what became of that survey's open and unproven candidates, and three new ones written as board notes, two of them for the scribe plugin.
  Outcome: open; candidate 3, the bar for a new PATTERN entry, is built (`pattern-entry-earns-place`); the two for the scribe plugin are still open.
- [harness-gap-survey](harness-gap-survey.md) — what OpenHands, Aider, Codex cloud, Claude Code's multi-agent features and Vibe Kanban offer that lym lacks in ten areas, the gaps worth closing ranked with a size in code, those not worth it, and Rust as the first language to add.
  Outcome: open; a Rust row that runs on this machine landed (`lang-rust-row`), and gap 5 was acted on by `lym machine setup`, which reports what a machine lacks and installs it after the operator's yes at a terminal; Rust plans now cite code by glyph through quarry v0.8.0's rust alphabet, and a Rust `--card` scope follows them, narrowed to the crates a change reaches; the other ranked gaps and the Rust farm are still open.
- [cherny-workflow-study](cherny-workflow-study.md) — how Claude Code's creator Boris Cherny works with it today, set against lym's code: five habits worth taking over with gain, cost and place, what lym does already, and what was turned down.
  Outcome: the weekly flaky-test job and the monthly checks of docs and open studies are recurring board notes, the way to start and try a program is taken into `goal-driven-projects`, and the threat model is `docs/security.md`; of the shorter writer prompt only its first part is taken over (`darn-prompt-fitting-passages`), as the darn writer's prompt leaves out the .NET and test rules where they cannot apply and keeps the measurement rule, because labels cannot rule it out, and its bench is turned down for now.
- [energy-analyzer-study](energy-analyzer-study.md) — what lym and scribe could take from energy-state-analyzer, a code quality tool for coding agents: six ideas ranked with gain, cost and place, its use in C# runs, and what was turned down.
  Outcome: ideas 1, 2 and 3 are taken over (`swappable-params-lens-ca1502`): the C# `numerics` lens asks for neighbouring parameters a caller could swap, the skill lines of ideas 1 and 2 went to the scribe repository by mail, and `docs/languages/dotnet-hub.md` says how a repository's owner turns CA1502 on; ideas 4, 5 and 6 are turned down for now.

## testing — test practice

- [no-fake-other-modules](no-fake-other-modules.md) — the rule against faking another module in tests, and every stand-in found, with a verdict for each.
  Outcome: the rule became a PATTERN (`6cd2546f7`) and the sweep began with tmux and GitHub stand-ins (`c17e0a5f8`, `9cf62a05e`); the GitHub issue reads gained a test against real GitHub beside their hand-written servers; the webster engine's git and code-index fakes went, bar the standing fakes; the webster CLI's failing-git fake and hand-built hub and state fixtures went, bar the standing fakes; kits such as `shedfake` and `shuttlefake` are still open;
  the test cut of `internal/dobbyengine`, `internal/battencli` and `internal/battenshed`
  removed the fakes its deleted tests used,
  while their kept `tier0` flows still use standing fakes, so the sweep of these packages is not finished;
  the test cut of `internal/pairteardown` removed `recordingRemover` and `closeRecordingAPI`,
  while its kept `tier0` tables still use standing fakes;
  the `tier0` test cut of `internal/fabriccli`
  removed the hand-built removal results of its remove-fields test and the marshalled hibernate request,
  while `anchorFake` and the fake seams of `TestRemover` still stand;
  the `tier1` test cut of `internal/fabriccli`
  removed the hand-written webster state and the hand-written board and tapestry config seeds;
  the test cut of `internal/landingshed`'s Finalize tests removed `orderedResolver`
  and gave the hub flow a real gate command,
  while the scripted resolvers and parent pair of its kept `tier0` tests still stand;
  the test cut of that package's gate, queue and lock tests
  removed the hand-built run histories of its batch wait tests,
  while the fake verify tree and fixer seats of its kept `tier0` tests still stand;
  the test cut of that package's pull-request, description and config tests
  removed the hand-built beam commits and the describe stencil fixture,
  while the fake pull request API of its kept `tier0` tests still stands;
  `internal/reedcli`'s down test holds a real watchdog lock on a fake clock,
  so its lock-probe and sleep seams are gone (`cuts-process-and-locks`),
  while its strand fake still stands.
- [test-cut-fault-study](test-cut-fault-study.md) — how many of 60 small faults in the shed, webster and loom packages the tests catch before and after their test cuts.
  Outcome: the test cut of `internal/pairteardown` judged its tests by the keep rule with both additions,
  a fifth risk and refusals judged once per verb (`cut-teardown-tests`);
  the test cuts of `internal/landingshed`'s Finalize, gate, queue, lock, pull-request, description and config tests
  were made under the same rule;
  the `tier0` and `tier1` test cuts of `internal/fabriccli` were made under the keep rule with the study's two additions;
  the live flows of `internal/gatecli` were folded and their fixtures shared under the same rule;
  the two rows that close W10 in `internal/websterengine` are still to be added.

## tokens — token use, cost and models

- [token-audit-2026-10-22](tokens/token-audit-2026-10-22/report.md) — where Claude tokens went over two weeks of runs.
  Outcome: darn became the default recipe (`8876e319b`) and the orch role was halved (`b7be9cb03`); lower Plan and Discussion review caps, a smaller Plan writer context and Sonnet for those fixers are still open.
- [token-usage-by-role.md](tokens/token-usage-by-role.md) — token usage and time per role.
  Outcome: superseded; a measurement; the wider token audit of 2026-10-22 superseded it (`2a2570178`).
- [haiku-judge.md](tokens/haiku-judge.md) — Haiku as the Bouncer judge, per row.
  Outcome: declined; a Webster-Bouncer replay on Haiku agreed with Sonnet in 4 of 7 cases, and the operator kept the judge on Sonnet (`35f2bd46e`).
- [startup-context-2026-11-05](tokens/startup-context-2026-11-05/report.md) — what the orch and a spawned role load at start, by source, and how to leave out what they do not need.
  Outcome: plugins, skills, connectors and memory are now scoped per session (`2bd8137cd`) and the orch role is under half its size (`b7be9cb03`); the git status block lever is still open.
- [session-scope-launch-2026-11-06](tokens/session-scope-launch-2026-11-06/report.md) — which session-scope settings work in a real Claude Code launch, and the start load with and without them.
  Outcome: the `Workflow` tool was dropped from sessions and the ineffective plugin skill overrides removed (`c6b5ca661`).
- [session-scope-fix-launch-2026-11-06](tokens/session-scope-fix-launch-2026-11-06/report.md) — the session-scope fix in a real launch: first-request tokens of a spawned role and an orch, the `Workflow` tool gone, preloaded and plugin skills kept.
  Outcome: declined; no further change was needed, as the launch confirmed that the session-scope fix (`c6b5ca661`) holds.
- [role-tool-schemas-2026-11-07](tokens/role-tool-schemas-2026-11-07/report.md) — each tool's schema tokens in a role's and the orch's first request, the tools each role called, and `--disallowedTools` against `permissions.deny`.
  Outcome: every hub worktree now denies the tools lym never uses (`72390eb38`); per-role tool drops were not adopted, since every agent keeps the same tool set (`e25dcf344`).
- [usage-outside-runs-2026-11-18](tokens/usage-outside-runs-2026-11-18/report.md) — weekly Claude usage W45 to W47 of every session tokencount does not count, by kind and model, beside the run spend.
  Outcome: declined; `tools/tokencount` stays as it is, to be run from the prime, and a separate study is made when the whole spend matters.
- [spend-2026-12-02](tokens/spend-2026-12-02/report.md) — one week of Claude spend on every hub, by hub, row, role, model, effort and cache, the ten dearest sessions, fixed overhead, and the five largest savings.
  Outcome: open; nothing has yet acted on the study.
- [setup-context-2026-12-09](tokens/setup-context-2026-12-09/report.md) — each run role's setup context by source, what the role uses of each source, and the cuts ranked by tokens saved per run.
  Outcome: ranks 2, 4, 6 to 8, 10 and 12 were made (`setup-context-cuts`), then ranks 3 and 9 once a launch showed both mechanisms work; ranks 1, 5, 11 and 13 were left out.
- [fork-cache-miss-2026-12-09](tokens/fork-cache-miss-2026-12-09/report.md) — why the first fork of a fan writes its parent's whole context again: forks ask for a one-hour cache under a five-minute parent; the fix and its saving.
  Outcome: forks now ask for their role's own prompt-cache lifetime, and a role under one hour keeps its gate calls out of its subagents and forks.
- [orch-role-section-use-2026-12-10](tokens/orch-role-section-use-2026-12-10/report.md) — which sections of the orch role's main file the orch acted on in one week, and which serve only a rare event.
  Outcome: the role's main file moved its rare-event sections to on-demand files and cut its repeats of the board skills (`orch-role-trim`).
- [cache-ttl-2026-12-10](tokens/cache-ttl-2026-12-10/report.md) — which sessions and forks asked for a one-hour or switched prompt-cache lifetime in one week, what each cost, and the change that removes it: the user settings hold the orch at five minutes, where one hour would save money.
  Outcome: each launch's settings file sets the role's lifetime for the main conversation and subagents in its env block, over the user settings, so the orch and webster run on one hour and every other role stays on five minutes (`role-cache-ttl-at-launch`).
- [review-spend-2026-12-10](tokens/review-spend-2026-12-10/report.md) — Code-Review cost per run and role after the fork cache fix, the setup cut and the one-round cap, from a thin two-run sample against the week before; the bouncer's setup and a single bouncer session; a fixer session's context, findings and forks, with two ways to split it; and the next cuts ranked.
  Outcome: open; nothing has yet acted on the study.
- [review-spend-after-cuts](review-spend-after-cuts.md) — Code-Review cost per run and role over 35 runs after the same three cuts, per hub, against the week before: reviewer sessions per run, fork starts that miss the cache and the bouncer's setup share.
  Outcome: open; nothing has yet acted on the study.
- [model-bench-opus-5-6](model-bench-opus-5-6.md) — Opus 5.6 against Opus 5.5 at medium effort on one landed task, once as darn writer and once as Code-Review reviewer with a lens fan: speed, tokens, cost, blind-judged quality and how each ran the fan, with a model per role.
  Outcome: open; nothing has yet acted on the study.

### model-downgrade — cheaper models per role

- [model-downgrade.md](tokens/model-downgrade/model-downgrade.md) — the roles that could run on a cheaper model.
  Outcome: per-round review models and a Haiku driver became template defaults (`118da09e9`); Haiku for the Webster Master and the judge was declined (`35f2bd46e`); Sonnet Plan and Discussion fixers and a forked fixer are still open.
- [model-downgrade-results.md](tokens/model-downgrade/model-downgrade-results.md) — what was tried per role, and what was decided.
  Outcome: the per-round review lists are template defaults (`118da09e9`); the Plan and Discussion fixers were later benched on Sonnet (`5f9435cef`) but still default to Opus, and the forked fixer is open.

## turns — agent turns and tool calls

- [turn-audit-2026-10-28](turns/turn-audit-2026-10-28/report.md) — where the turns of an agent session go, and which a merge would remove.
  Outcome: batching sentences went into the stencils and prompts (`d3b47360b`), and a hook now nudges a session that stops batching (`eea96fe20`).
- [review-turn-audit-2026-11-01](turns/review-turn-audit-2026-11-01/report.md) — the turns, context and cost of the Discussion and Plan review segment.
  Outcome: the fanned reviewer gathers in parallel waves (`1993acaca`) and forking roles wake once (`76dd5fb72`); a bench backed a Sonnet plan fixer (`5f9435cef`), but both fixers still default to Opus.
- [batching-effect-audit-2026-11-01](turns/batching-effect-audit-2026-11-01/report.md) — the Plan and Discussion writers before and after the batching sentences.
  Outcome: lym's batching instruction moved into a shipped heddle layer (`a1715fa58`) and a nudge hook followed (`eea96fe20`); the Plan writer ideas it left standing are still open.
- [hook-first-effect.md](turns/hook-first-effect.md) — the effect of reading a session's state from hook lines before the pane.
  Outcome: pair teardown now archives the trace logs whose deletion limited this measurement (`ecdd5c872`).
- [turn-savings-measure-2026-11-04](turns/turn-savings-measure-2026-11-04/report.md) — turn savings measured on landed runs.
  Outcome: no threshold changed, as recommended; the batching hook now counts Bash lookups and reaches forks, closing both coverage gaps (`119c1c05f`).
- [writer-lookups-measure-2026-11-04](turns/writer-lookups-measure-2026-11-04/report.md) — how the Plan and Discussion writers explore the code and use lookup subagents.
  Outcome: Discussion writers now start their exploration with explore subagents (`3085f4517`), and the batching hook counts Bash lookups (`119c1c05f`).
- [batching-hook-remeasure-2026-11-05](turns/batching-hook-remeasure-2026-11-05/report.md) — the batching hook and the edit-round rule, re-measured once the hook reached forks.
  Outcome: declined; the hook was not removed: it now waits for the transcript, which its missed firings needed (`7c77e08d0`), and a re-measurement kept it (`b1f70926c`).
- [batching-hook-remeasure-wait-2026-11-08](turns/batching-hook-remeasure-wait-2026-11-08/report.md) — the batching hook's firings after it began waiting for the transcript, and whether to keep it.
  Outcome: the hook was kept (`b1f70926c`); a shorter wait for messages with several calls and a re-measurement on a larger sample are still open.

## twill — fork-based writers and fixers

- [discussion-bench.md](twill/discussion-bench.md) — a chair and advisors against the solo Discussion writer.
  Outcome: advisors adding little led to twill, a self-forking writer (`fa0726037`); the single producer was folded into seats with no advisors by default (`8f73221e4`), and the `loom step --help` contradiction was fixed (`f35a79638`).
- [twill-discussion-bench](twill/twill-discussion-bench/report.md) — twill on Discussion-Write, round 1.
  Outcome: twill with its Discussion lens fan became the Discussion-Write default (`118da09e9`); the advisor-plus-forks combination, the sharpened premises lens and `opus[high]` were not adopted.
- [twill-discussion-fork0-bench.md](twill/twill-discussion-fork0-bench.md) — Discussion-Write: today's twill, the critical fixer, and fork0 with the critical fixer.
  Outcome: declined; Discussion-Write got neither the writer fork nor the critical judge, which were built for Plan-Write only (`cbd6887d7`).
- [twill-fixer-bench.md](twill/twill-fixer-bench.md) — Plan-Write: after and fork0 against today's judge and a critical fixer.
  Outcome: after further benching, Plan-Write got fork0 with the critical fixer and a branch-coverage lens for a blind spot all lenses shared (`cbd6887d7`).
- [twill-fork0-bench.md](twill/twill-fork0-bench.md) — Plan-Write: fork0 against after, both with the critical fixer.
  Outcome: fork0 with the critical fixer became the Plan-Write lens-review design, with a branch-coverage lens added (`cbd6887d7`).
- [twill-rationale-bench.md](twill/twill-rationale-bench.md) — Plan-Write: fork0 with a rationale file against fork0.
  Outcome: declined; the rationale file was not adopted, and Plan-Write got fork0 without it (`cbd6887d7`).
- [twill-fork-timing-bench.md](twill/twill-fork-timing-bench.md) — spawning the forks before writing against after writing.
  Outcome: Discussion-Write and Plan-Write now spawn their lens forks after the files are written and checked, and the forks review them as inherited (`184b4e49a`).
- [twill-fork-timing-plan-bench.md](twill/twill-fork-timing-plan-bench.md) — Plan-Write: spawning after writing against a writer fork.
  Outcome: lens forks now spawn after writing (`184b4e49a`); fork0, not justified by this bench, was built after later benches (`cbd6887d7`), and the arm that keeps fork0 alive was not adopted.
- [burler-twill-fixer-bench-2026-10-16](twill/burler-twill-fixer-bench-2026-10-16/report.md) — today's fixer against a fixer that checks its own fix with forks.
  Outcome: the self-checking fixer was built into Burler fix rounds, with a `fix-proposal` lens that challenges the reviewer's proposed change (`005be19f8`).

### plan-bench — twill on Plan-Write

- [twill-plan-bench](twill/plan-bench/twill-plan-bench/report.md) — the first bench and its later rounds.
  Outcome: twill became a Plan-Write producer with the four tuned lenses, cited rejections and a plan check for the vocabulary miss (`46ea0e4f5`); whether Plan-Review can then run one round is open.
- [twill-plan-bench-sonnet](twill/plan-bench/twill-plan-bench-sonnet/report.md) — the Sonnet arm.
  Outcome: declined; `sonnet[high]` was not adopted for the twill Plan writer, whose template default is `opus[medium]`.
- [twill-plan-bench-sonnet-medium-fable](twill/plan-bench/twill-plan-bench-sonnet-medium-fable/report.md) — twill on Sonnet at medium effort, and a single Fable writer.
  Outcome: declined; neither `sonnet[medium]` twill nor a single Fable writer was adopted, and the Plan writer's template default is `opus[medium]`; the suggested Opus writer with Sonnet forks is open.

## weaver — the cold-start implementer

- [bench-2026-11-27](weaver/bench-2026-11-27/report.md) — Weaver against Webster on three landed plans: time, cost and quality, and what Weaver needs before it replaces Webster.
  Outcome: the attempt timeout, summary deviations, verify gate spans and tests of the unreached paths landed (`ef2a199ed`, `weaver-bench-fixes`); Webster remains the default implementer.
- [bench-2026-11-28](weaver/bench-2026-11-28/report.md) — the same comparison again on one of those plans, with Weaver's cache reads per batch against Webster's per fork.
  Outcome: Webster stayed the default, and each implementer got its own batch profile (`b4e6fbed0`, `weaver-batch-profile`); same-day pairs on the other two plans and Weaver's cache rewrites after long waits are still open.
- [weaver-bench-revised](weaver-bench-revised.md) — Weaver on one card per batch, led by `haiku[medium]`, `haiku[high]` or `sonnet[medium]`, against Webster on one landed plan.
  Outcome: Webster stayed the default, and Weaver dropped the Haiku-led one-card setup for a Sonnet ladder with multi-card `dag` batches and narrower batch tests (`3630becca`, `weaver-tuning`).
- [weaver-tuning-bench](weaver-tuning-bench.md) — start context, re-read tokens and test time per batch after Weaver's tuning change, against one-card batches.
  Outcome: the tuned defaults stayed, and the batches that peaked over budget led to a refit of the `dag` weights (`05c5135c2`, `webster-batch-budget-gate-record`);
  Weaver became the default implementer (`f93f5cfe8`, `weaver-default-implementer`).
- [dag-estimate-calibration-2026-11-30](weaver/dag-estimate-calibration-2026-11-30.md) — what the `dag` profile's batch estimate left out against that run's measured peaks, and the refitted coefficients.
  Outcome: the refitted `dag` weights shipped (`05c5135c2`, `webster-batch-budget-gate-record`); a later bench still had batches over budget (`710f6612d`, `weaver-bench-quality-review`), which is still open.
- [weaver-bench-quality-review](weaver-bench-quality-review.md) — batches, estimate against measured peak, cost and test time under the refitted `dag` coefficients, and a review of the result against the landed code.
  Outcome: the review findings that the landed code shared were fixed (`9442fd9d5`, `manifest-parity-review-leftovers`);
  Weaver became the default implementer (`f93f5cfe8`, `weaver-default-implementer`);
  the `dag` weights that let batches peak over budget are still unchanged.
- [weaver-parallel-study](weaver-parallel-study.md) — the wall time landed Weaver runs would have saved by running independent batches, or single cards, in parallel.
  Outcome: declined; parallel batches are not built, as the study advised; a way for a plan to say that a card runs after all others is still open.
- [implementer-time-breakdown](implementer-time-breakdown.md) — where the implementer phase of ten landed Weaver and Webster runs went, what stalled `kde-window-placement-build`, and where the time can be cut.
  Outcome: the timing report was split as proposed (`9eb2daaea`), an entry can wait on an operator step before its run starts (`029e760bb`), Webster with its tier1 batch gates is removed (`317a2bdcd`), and `farm-first` sends tier0 to the farm too (`2ac5ac4ff`).

## webster — implementation batches

- [parallel-batches-2026-10-17](webster/parallel-batches-2026-10-17/report.md) — how often cards and batches could have run in parallel worktrees.
  Outcome: the per-package test budget file, which serialized plans, was removed (`c2d06458e`); parallel batches have not been built.
- [webster-time-2026-11-08.md](webster/webster-time-2026-11-08.md) — where a serial Webster run spends its time, and the levers to shorten it.
  Outcome: main packages joined the last batch gate (`4d8aa9d58`), slot waits got priorities (`db892e0f9`, `lock-holder-gates-first`) and Webster batches by dependency (`4eb1faff4`, `webster-dag-style-batching`); shorter fork orientation is still open.
- [gate-time-2026-11-28](webster/gate-time-2026-11-28.md) — where Webster and Weaver rows spend their gate time before and after the card gate took in dependent packages, and the cuts ranked.
  Outcome: batch and card gates were narrowed and card fixers re-run only failed checks (`af3813927`, `batch-gate-tier1-own-packages`; `4e1ec297b`, `card-gate-own-packages`); a shorter Webster fork orientation is still open.

### batch-budget — the batcher's budget profiles

- [batch-budget-trial-2026-10-24](webster/batch-budget/batch-budget-trial-2026-10-24/report.md) — the cautious profile against the wide one.
  Outcome: the comparison was rerun on later runs (`af9f8030d`), and `wide` then became the default batch profile (`c7cde044a`).
- [batch-budget-trial-2026-11-01](webster/batch-budget/batch-budget-trial-2026-11-01/report.md) — a recheck on later runs.
  Outcome: `wide` became the template's default profile with its estimator unscaled (`c7cde044a`); the lone-card estimate correction and the recheck on more measured runs are still open.
