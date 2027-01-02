# Research

Studies of LoomYard's own runs and tools that still ask for something, or that say why something was not done.
A study is a single report file, or a folder that holds `report.md`.
Each report records its own runs at a point in time and is not rewritten when the code changes;
only its preamble follows what became of the study.
A study commits its report with the figures the report needs, and no raw data, extracted tables or one-off scripts.

A finished study is deleted, and git keeps it.
`git log --oneline -- <path>` lists the commits of a report that is gone, and `git show <commit>:<path>` reads it from one that held it.
Some reports name a deleted report, or the commit that last held their own data.

## When a study is finished

- **The landing that carries out the last thing a study asks for deletes the study and its index entry**,
  with the files that belong to it, and mends the links to it.
  A study that another one replaces is deleted by the landing that brings the new one.
- A landing that carries out a part updates the preamble and the index entry to say what is left,
  and leaves the rest of the report as it was.
- A `declined` study is kept, since it says why something was not done.
- The newest report under `retro/` is kept until a later retro lands, as `acted-on` once it is finished,
  since `lym retro` reads from its directory name where the next retro starts.
  The landing that brings the later retro deletes it if it is finished.
  A `retro-named-` report covers runs picked by name and is neither: the next retro does not start from it.
- An `acted-on` study is kept only when code, a test, a prompt or a rule relies on a fact it alone states,
  or when the operator asked to keep it.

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
- `status`: one of `open`, `acted-on` and `declined`.
- `outcome`: for `open`, what is left;
  for `declined`, why it was declined;
  for `acted-on`, what was done, with its landing commit or slug.

The preamble holds these fields and no others.
A field the sources do not give is written `unknown`; `status` and `outcome` always have a value.
A new study starts at `status: open`.
Each study's entry in this index ends with the study's outcome, which may be shorter than the preamble's.
For an `open` or `declined` study that outcome opens with the status;
for an `acted-on` study it opens with neither.
`cmd/lym/researchpreamble_test.go` holds every listed report to this.

## Settled, never propose again

A study or a bench names one of these only when it holds new facts that change the reason given.

- Haiku as implementer, as Code-Review fixer or as the Bouncer judge: turned down by the operator, 2027-01-02,
  after several tests, such as `46cdb7038`, where it took twice the time and gave more blocking findings,
  and [haiku-judge](tokens/haiku-judge.md).
- The hub orch on Sonnet: turned down by the operator, 2027-01-02;
  it can work, but the orch does much analysis to decide what the tasks need, so it stays on Opus.
- An Opus planner with a Sonnet writer in place of one darn writer: turned down by the operator, 2027-01-02,
  since two agents read nearly the same and it cost more than one writer with a warm cache.

## autonomy — runs without an operator

- [run-fault-trial](run-fault-trial.md) — eight faults made on purpose in runs of a sandbox hub, and which of them a run recovers from without a person.
  Outcome: all three faults that need a fix are fixed, the last by `sessions-old-faults`: a session that waits for its parent's answer reads as `asking`.
- [full-auto-stretch-2026-12-28](autonomy/full-auto-stretch-2026-12-28.md) — thirteen hours of runs on their own: the stops, the unused capacity, the orch's choices and what woke it, with five proposals.
  Outcome: open; a landing beam cannot take its parent's place in the landing queue (proposal 3),
  and the change description still lists changed tests as not run although the landing gate runs them (proposal 5).
- [hard-stuck-cases](hard-stuck-cases.md) — what stood still for long in December 2026, what hid it, what freed it, and what lym could have noticed by itself.
  Outcome: open; a hold now names what lifts it, and a lock held too long is told and shown;
  ending that lock's holder waits until the notices have proved right.
  Three other choices wait for the operator, first one line for a cause that stops several runs.

## bug-hunt — code read for faults no test caught

The hunts under `bug-hunt-languages-2026-12/` and `bug-hunt-2027-01/` still have filed faults open.
Every fault the other hunts filed is fixed, but for one remnant in `bug-hunt-fabric`;
what is left of those was found and not filed.

- [bug-hunt-gate](bug-hunt-gate.md) — the gate, gate slot, cold fixer, farm and drift packages.
  Outcome: every filed fault is fixed; `gate-old-faults` and `farm-old-faults` settled the unfiled ones, each fixed or left for a reason the report gives.
- [bug-hunt-fabric](bug-hunt-fabric.md) — the fabric, board, push and hub reconcile packages.
  Outcome: open; a raddle store write that fails after the board is saved still returns an error; the unfiled faults are settled, each fixed, gone or left for a reason the report gives.
- [bug-hunt-runs](bug-hunt-runs.md) — the run engine's packages.
  Outcome: open; the unfiled faults that were left stand, each with its reason, such as one misnamed file that fails the landing queue.
- [bug-hunt-sessions](bug-hunt-sessions.md) — the session, mail, orch, autonomy, dobby and beam packages.
  Outcome: every filed fault is fixed; `sessions-old-faults` settled the unfiled ones, each fixed, overtaken or left for a reason the report gives.
- [guards](bug-hunt-2026-12/guards.md) — rules and guards an agent passes by accident in ordinary work, and private content that can leave the machine.
  Outcome: every filed fault and every unfiled one shown is fixed; some rare shell spellings the report names still pass.
- [interrupted](bug-hunt-2026-12/interrupted.md) — what is lost or stuck when lym is stopped between two steps that belong together.
  Outcome: every weakness shown is fixed; the suspicions the report lists were never shown.
- [leftovers](bug-hunt-2026-12/leftovers.md) — what still relies on something the code cuts of 2026-12-28 removed or merged.
  Outcome: open; a hub made before the cuts may still hold the launcher `ide-menu.sh`, which calls a removed command.
- [data-races](bug-hunt-2027-01/data-races.md) — data races and tests that depend on order, from a run of every package under Go's race detector and two in shuffled order, with nine faults filed, two of them races in production code, and advice on a tier for race runs.
  Outcome: open; both races in production code and five faults in tests are fixed, both order faults among them; the other two filed faults are not yet acted on, and a tier for race runs is not decided.
- [no-way-forward](bug-hunt-2027-01/no-way-forward.md) — stopped states whose way forward is refused, changes nothing or reaches nobody, with twenty-one filed as bug notes, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [csharp-gate](bug-hunt-languages-2026-12/csharp-gate.md) — faults in how lym restores, builds and tests C# projects on this machine and on the farm, each shown by a run or a test and filed as a bug note, with what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [csharp-gate-2](bug-hunt-languages-2026-12/csharp-gate-2.md) — a second hunt over the same ground as `csharp-gate`, in layouts, frameworks and farm runs the first did not try, with eighteen faults filed as bug notes, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [csharp-code](bug-hunt-languages-2026-12/csharp-code.md) — faults in how lym looks up C# names, checks plans, moves code, picks and judges tests and is set up for C#, with the seventeen filed as bug notes, four in quarry, what was tried without a fault and what was not tried.
  Outcome: open; the operators that shared a glyph are fixed by quarry v0.8.2, and the other three faults in quarry stand.
- [csharp-code-2](bug-hunt-languages-2026-12/csharp-code-2.md) — a second hunt over the ground of `csharp-code`, after its faults were fixed, with thirteen more filed as bug notes, one in quarry, what was tried without a fault and what was not tried.
  Outcome: open; filed faults are left, such as `move-enum-member-comma`, and the one in quarry.
- [bug-hunt-languages-2026-12/rust](bug-hunt-languages-2026-12/rust.md) — faults in how lym handles Rust projects, from the preset to the landing gates, each shown by a test and filed as a bug note, with those left unfiled, the faults in quarry, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [python](bug-hunt-languages-2026-12/python.md) — faults in how lym handles ordinary Python projects, from setup to landing, with twenty-two filed as bug notes, two in quarry, those left unfiled and what was tried without a fault.
  Outcome: open; `farm-skip-reason-unread`, `python-fixture-named-test`, `red-first-other-project-tier`, `exit-zero-over-failed-test`, `python-star-import-unselected`, `python-lazy-import-unselected`, `doctest-removal-as-comment`, `move-python-method-nests`, `ruff-formats-excluded-files`, `move-carries-byte-order-mark`, `narrowed-run-past-all-targets`, `narrowed-command-too-long`, `unittest-class-red-first`, `pytest-module-skip-fails`, `python-property-rename-refused` and `python-branch-defs-ambiguous` are fixed; the other six filed faults and the two in quarry are not yet acted on.
- [typescript](bug-hunt-languages-2026-12/typescript.md) — faults in the support for TypeScript projects, from setup to landing, with the eighteen filed as bug notes, three in quarry, what was tried without a fault and what was not tried.
  Outcome: open; `ts-scope-misses-package-names`, `ts-scope-misses-vitest-loaders`, `ts-scope-byte-order-mark`, `red-first-base-snapshot`, `ts-scope-stops-at-js-and-vue`, `red-first-workspace-packages`, `red-first-unhandled-rejection`, `ts-build-skips-references`, `vitest-only-hides-failure`, `vitest-no-test-file-yet`, `junit-failing-todo`, `move-splits-const-statement`, `ts-create-without-glyph` and `rewrite-drops-jsx-pragma` are fixed; the other four filed faults and the three in quarry are not yet acted on.
- [grows-without-end](bug-hunt-2027-01/grows-without-end.md) — what in a hub grows or gets slower with its age, measured on a live one, with seven faults filed as bug notes, the bounds that hold and what was not tried.
  Outcome: open; `reports-reread-whole-history`, `view-decodes-all-gate-records`, `cleanup-lists-emptied-runs`, `launch-manifests-never-removed` and `helper-reports-never-removed` are fixed; the other two filed faults are not yet acted on.
- [mail-and-peers](bug-hunt-2027-01/mail-and-peers.md) — messages and work lost, doubled or late between agents, Slack, machines and the farm, with the twenty-seven faults filed as bug notes, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [farm](bug-hunt-2027-01/farm.md) — faults in sending gates to a farm, C# first, with four filed in two bug notes, those left unfiled, what was tried without a fault and what was not tried.
  Outcome: open; nothing has yet acted on the study.
- [tents](bug-hunt-2027-01/tents.md) — faults in running gates and agents in tents, before the first use in a hub, with three filed as bug notes, which kinds of agent to keep out for now, what was tried without a fault and what was not tried.
  Outcome: the three filed faults are fixed; a real Claude session in a tent and the other cases the report lists were not tried.
- [moves-and-actions](bug-hunt-2027-01/moves-and-actions.md) — faults in moving a hub, board actions and stopping a hub, with the four shown filed in three bug notes, what was only read in the code and what was not tried.
  Outcome: open; nothing has yet acted on the study.

## burler — review rounds, lenses and fixers

- [changed-symbols-review-check](changed-symbols-review-check.md) — whether a list of the symbols a diff changes, with where each is used, would have pointed reviewers at 18 defects they missed.
  Outcome: declined; the list is not built: it would have pointed clearly at none of the 18 and come near two, where the reviewers already had the place.
- [code-review-cost-per-input](code-review-cost-per-input.md) — what the Code-Burler-Review row's extra minutes went to between two sets of darn runs, mostly the wait for the assistant reviewer, with candidate cuts.
  Outcome: declined; the assistant reviewer whose wait it measures is off, and its three changes come first if that reviewer is ever turned on.
- [concrete-review-findings-2026-11-03](burler/concrete-review-findings-2026-11-03/report.md) — whether Plan and Discussion reviewers already write concrete findings.
  Outcome: declined; no stricter rule was added to the review stencils and the review bench was not run, since the findings already named their place and change (`524d7a931`).

## claude — Claude Code features

- [code-mode-bench-2026-11-16](claude/code-mode-bench-2026-11-16/report.md) — Code Mode and shell pipelines on the Plan writer, one sample per arm.
  Outcome: declined; Code Mode was not adopted for the Plan writer.
- [code-mode-darn-bench-2026-11-17](claude/code-mode-darn-bench-2026-11-17/report.md) — Code Mode on a darn writer repeating one edit across packages, one sample per arm, and a check that the shell guard holds in a script.
  Outcome: declined; Code Mode was not adopted for the darn writer, whose output quality under it is unmeasured.

## cleanup — what to cut

Seven studies of code that can go with the same behaviour left; the 31 cuts planned from them are made.

- [cuts-base](cleanup/code-cuts-2026-12/cuts-base.md) — shared base packages and test helpers.
  Outcome: open; `cmd/lym/destructiveguard_test.go` bans a raw reset only through two variable names, and still bans a method that is gone.
- [cuts-same-job-twice](cleanup/code-cuts-2026-12/cuts-same-job-twice.md) — the same job done in several places.
  Outcome: open; the rule that a branch requires a pull request is read in two places, and so is the retry of a start that hits EAGAIN.
- [cuts-sessions](cleanup/code-cuts-2026-12/cuts-sessions.md) — agent sessions and accounts.
  Outcome: open; branches for an engine without session signals or an interrupt guard stand, though neither engine can take them.
- [cuts-board-messages](cleanup/code-cuts-2026-12/cuts-board-messages.md) — board, messages, view and reports.
  Outcome: open; the readers of review records from before 2026-10-25 can go in mid-January 2027, when those runs leave the default report window.
- [cuts-loom-shed](cleanup/code-cuts-2026-12/cuts-loom-shed.md) — the task run, loom and shed.
  Outcome: open; an unused field stands in `internal/loomcli/landingdeps.go`, and `runLymChild` sets no limit on the wait for its child's output.
- [cuts-gate](cleanup/code-cuts-2026-12/cuts-gate.md) — the gate.
  Outcome: open; `runRequest` and `watchPhase` still each start their own watch over a signal and a passed lease.
- [cuts-landing-review](cleanup/code-cuts-2026-12/cuts-landing-review.md) — landing and review.
  Outcome: open; `internal/burlerengine`'s package doc names a function that is gone, and two checks of one review resolve paths from different roots, untested in a hub anchored below its root.

## codex — the Codex engine

- [codex-astra-solo-high-bench-2026-10-27](codex/astra/codex-astra-solo-high-bench-2026-10-27/report.md) — Astra at high effort against medium effort, solo, on one plan.
  Outcome: declined; high effort was not taken up for review, and the later assistant reviews on landed runs ran at `astra[medium]`.
- [codex-astra-fan-bench-2026-10-27](codex/astra/codex-astra-fan-bench-2026-10-27/report.md) — an Astra lens fan against the Claude fan on one plan.
  Outcome: declined; the cold-call lens fan was not adopted, and the Codex assistant reviewer's fan spawns forks that inherit its context instead (`935fb407d`).
- [codex-p2-gap-texts-bench-2026-10-27](codex/v2/codex-p2-gap-texts-bench-2026-10-27/report.md) — one plan with three added prompt texts: two medium runs.
  Outcome: declined; the three texts showed no measurable gain and are in neither the lenses nor the Codex reading block that shipped (`935fb407d`).
- [assist-verdict-2026-11-18](codex/review/assist-verdict-2026-11-18/report.md) — what Codex as the assistant Code-Review reviewer added and missed over the rounds of landed darn runs.
  Outcome: declined; the extra Codex reviewer stays off, since Codex is disabled.
- [codex-darn-writer-bench-neve-2026-11-17](codex/darn-writer/codex-darn-writer-bench-neve-2026-11-17/report.md) — a darn writer replay with `astra[high]`.
  Outcome: declined; Codex is not approved as a darn writer, since one small task is too little to judge by; the question lies with `codex-engine-parity`.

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

## docs — the project as a whole

- [outside-review-2026-12-27](outside-review-2026-12-27.md) — an independent agent's review of the whole project, with 23 ranked findings.
  Outcome: open; what stands is a spending limit, public CI and race-detector runs, a supported container setup,
  state files that are not forced to disk, and the copyright line of `LICENSE`.

## engines — candidate agent engines

- [gemini-antigravity-engine-study-2026-11-17](engines/gemini-antigravity-engine-study-2026-11-17.md) — the work to support Gemini CLI or Antigravity CLI as a third agent engine, measured against Codex.
  Outcome: declined; neither Gemini CLI nor Antigravity fits being driven by lym on a consumer plan.

## gate — where gate runs execute

- [dotnet-clr-crash-again](dotnet-clr-crash-again.md) — why `dotnet` still aborts with `Internal CLR error. (0x80131506)`: a race in Ubuntu's `libunwind8` 1.8.3, reproduced on the farm and on Neve, with how often it strikes and what a gate does with it.
  Outcome: open; the fixed `libunwind8` is not installed on Neve or Septim.
  A test host that crashes so is now rerun once (proposal 3).
- [lym-gate-cpu-on-caller](lym-gate-cpu-on-caller.md) — what a farm-bound gate call costs the machine that asks, per step, per call and per hour: decoding 14 days of run records is about 80 % of it.
  Outcome: open; a gate process now decodes one day of records and each file once,
  and for a slot holder's or waiter's tier that ran on neither host in that day the newest 200 runs to a verdict of that tier, once per call;
  a call's package graph and marker scans share one listing per module,
  and the scans and the search for the packages that hold a test of a tier each parse a test file once;
  the dobby no longer walks every run's history at each tick, its run relay no longer lists every run on each tick,
  and listing a run no longer lists every worktree, but the dobby's CPU on the new code is not measured.
- [farm-disk-measure-decisions](farm-disk-measure-decisions.md) — several whole gates at once on Septim with a run's temporary files in RAM: three pass, and four fail on tests with fixed time limits.
  Outcome: open; nothing limits Septim to three whole gates at once, and a run cannot be marked as a whole gate.
- [farm-new-cpu-gate-times](farm-new-cpu-gate-times.md) — a landing gate's `tier2` on Septim before and after its new CPU, and what `internal/gatecli`, the longest package, waits for.
  Outcome: open; the farm's policy reread of at least a second stands and slows `internal/gatecli`'s farm flow test.
- [finalize-webster-gate-time](finalize-webster-gate-time.md) — where landing gate time goes per host and package.
  Outcome: open; splitting one gate call's packages across two machines is neither built nor turned down, nor is running more than 4 packages at once on Neve.
- [farm-csharp-offline-proof](farm-csharp-offline-proof.md) — a .NET hub's tier2 on Septim's farm, after the hub began sending each NuGet range's lowest version.
  Outcome: declined; nothing proposed to build: it proves that `83c515604`, already landed, works, and found no further package to send.
- [farm-build-store-timing](farm-build-store-timing.md) — `internal/gatecli`'s tier2 on Septim's farm before and after its test farms began sharing caches.
  Outcome: declined; nothing proposed to build: the shared caches of `3bef79e21` stay, and the trim test landed with the study (`c8858dca6`).

## glyph — glyphs in plans

- [glyphs-against-paths](glyph/glyphs-against-paths.md) — ten landed Go tasks planned and built twice, with glyphs and with plain paths.
  Outcome: open; whether larger batches are what made the glyph build cheaper was never tried.

## hindsight — audits of a stretch of time in the hub

- [hindsight-20261228-210000](hindsight/hindsight-20261228-210000/report.md) — a day of code cuts, from 2026-12-28 08:00 to 21:00 UTC, with three proposals.
  Outcome: open; proposals 1 and 3 are built (`waits-nobody-needs`), and proposal 2 is left.
- [hindsight-20261229-062100](hindsight/hindsight-20261229-062100/report.md) — a night of fault fixes, from 2026-12-28 21:00 to 2026-12-29 06:21 UTC, with six proposals.
  Outcome: proposals 1, 2, 5 and 6 are built (`triage-waits-and-drafts`), and so is proposal 4 (`farm-old-faults`); proposal 3 is dropped.
- [hindsight-20261230-050000](hindsight/hindsight-20261230-050000/report.md) — a hunt for faults in the language support and its fixes, from 2026-12-29 17:00 to 2026-12-30 05:00 UTC, with seven proposals.
  Outcome: open; nothing has yet acted on the study.

## loom — planning and agent instructions

- [one-shot-comparison](one-shot-comparison.md) — a one-shot Opus agent against LoomYard's landed result on three tasks: tests, a blind review, size, time and spend.
  Outcome: declined; it proposed nothing to build.
- [advisor-model-bench-2026-11-12](loom/advisor-model-bench-2026-11-12/report.md) — a Sonnet darn writer with an Opus advisor on three landed darn tasks, against their recorded Opus runs.
  Outcome: declined for now; no advisor config key was added and the darn writer stays on Opus, as the bench showed no quality gain and a saving that shrinks with task size.
- [plan-writer-bench-2026-11-12](loom/plan-writer-bench-2026-11-12/report.md) — a twill plan against a solo Opus and a solo Fable plan on one task.
  Outcome: declined as a default change, so the twill plan stays; a run profile can now turn the plan writer's lens forks off and plan solo (`b9f1e399d`, `plan-lenses-profile-key`).
- [writer-explorers-bench-2026-11-18](loom/writer-explorers-bench-2026-11-18/report.md) — the Discussion and Plan writers benched with and without explorer subagents.
  Outcome: declined; nothing changed, and both writers keep their explorer subagents.

## platform — where lym runs

- [lym-in-tent-trial](lym-in-tent-trial.md) — a trial of lym inside a tent of tenter v1.1.0 on the sandbox hub `sand`: mail, commands, hooks, git, processes, links and start time.
  Outcome: open; nothing has yet acted on the study.
- [tent-files-lym-acts-on](tent-files-lym-acts-on.md) — the files an agent writes that lym acts on outside a tent, which tenter's policy lines close, and a proposed policy.
  Outcome: open; a config load no longer reads the `.env` of a hub's worktree, while the per-task beam lookup, whose keys name no program, still does;
  the orphan sweep no longer removes folders no run made (`run-dir-sweep-anywhere`),
  the hold on a landing now covers the `.claude` settings files, `.claude/hooks/` and `.mcp.json`,
  and the other proposed changes are left.
- [sandboxing-options-2026-10-30](platform/sandboxing-options-2026-10-30.md) — sandboxing options for a closed area for lym.
  Outcome: declined; no `bwrap` area was built, and the closed area later built on Landlock was removed from lym (`remove-closed-area`).
- [landlock-cost-2026-12](platform/landlock-cost-2026-12.md) — what the closed area's Landlock ruleset and seccomp filter cost per process start, file operation and git step on Neve.
  Outcome: declined; the restriction it measured was removed from lym with the closed area (`remove-closed-area`).
- [landlock-trials-2026-12](platform/landlock-trials-2026-12.md) — how Landlock behaves on Neve's ABI 11 kernel for each assumption the closed area rests on.
  Outcome: declined; the closed area whose assumptions it tried was removed (`3f489b06d`, `remove-closed-area`), and so was the confinement per session that replaced it (`60beb0e38`, `00123295c`).
- [account-dir-trial-2026-12](platform/account-dir-trial-2026-12.md) — whether a Landlock layout keeps an area agent from changing what its next Claude Code session loads.
  Outcome: declined; the design was for sessions inside the closed area, which was removed (`3f489b06d`, `remove-closed-area`), as was the confinement per session that replaced it (`60beb0e38`, `00123295c`).
- [area-outside-needs-survey](area-outside-needs-survey.md) — every denial and every need outside the area that a hub's life meets inside a closed area.
  Outcome: declined; the closed area it walked was removed from lym (`remove-closed-area`).

## quarry — code search

- [tsa-quarry-2026-10-24](quarry/tsa-quarry-2026-10-24/report.md) — ideas from tree-sitter-analyzer for quarry.
  Outcome: declined; the plan check already finds missed callers, and a list of changed symbols in review prompts, tested by `changed-symbols-review-check`, is declined too.

## reed — panes and Claude Code hooks

- [tmux-control-mode-probe](reed/tmux-control-mode-probe/report.md) — which tmux reads lym makes on timers, and what they cost a hub server against one tmux control-mode client.
  Outcome: open; the control-mode client was advised against, and its two cheaper cuts, a slower orch watcher poll and one tmux call fewer for the bindings stamp, are neither made nor turned down.
- [typing-lag](reed/typing-lag/report.md) — key-to-echo time through plain tmux 3.6 and a reed server, and what a live hub's tmux server waits for.
  Outcome: open; reed's tmux server still gets no systemd scope of its own with a raised CPU weight, and the fix's trial was never made.

## retro — audits of landed runs

- [retro-20261223-153109](retro/retro-20261223-153109/report.md) — 17 runs landed up to 2026-12-23T15:31:09Z, audited from their records and transcripts, with six proposals to the agent environment.
  Outcome: open; the change description's writer still reads a large diff whole (proposal 5),
  and the rule that a subagent never runs `cd` is neither dropped nor held by a guard (proposal 6).
- [review-catch-count](review-catch-count.md) — the review findings and gate failures fixed before landing on 40 landed runs, and the later bug fixes traced to their lines.
  Outcome: declined; it proposed nothing to build.

## single-repo — a hub as one repository

- [sandbox-1-setup-2026-11-21](single-repo/sandbox-1-setup-2026-11-21/report.md) — the first sandbox trial of the one-repository hub layout: creating the repository, cloning the hub and checking origin's refs.
  Outcome: declined; every check passed and no bug was filed, so nothing was changed for it, and the refusal of a clone from a task session worked as designed.

## speed — run, test and start time

- [run-time-savings-study](run-time-savings-study.md) — where a week of landed darn runs and two weeks of arras runs still spend time they need not, ranked by minutes saved per run.
  Outcome: open; the change description is still written before the landing starts rather than beside it, about a minute a run (rank 4).
- [git-call-census](git-call-census.md) — which git commands six git-heavy test packages run at tier1, and the changes that let fewer git processes answer, ranked by calls saved.
  Outcome: open; three savings are unbuilt: keeping a list of commits between two fixed commits, keeping the git version check across processes,
  and asking several `ls-remote` questions in one call.
- [bench-tier-times-neve-septim](bench-tier-times-neve-septim.md) — whole-tree tier times on Neve and on Septim's farm, and what `lym gate report` lacks.
  Outcome: open; neither the gate report nor the gate status shows how loaded the farm was during an ordinary run.
- [kernel-count-spread-2026-12-18](speed/kernel-count-spread-2026-12-18.md) — how far each kernel count of the cost line moves over ten tier2 runs of `internal/reedengine` on one machine, beside CPU time.
  Outcome: open; no call is judged against the kernel counts, which first need the same ten runs of a git-heavy package and on Septim.
- [batten-start-2026-10-18](speed/batten-start-2026-10-18/report.md) — the time of a batten start before the fast-start plan.
  Outcome: declined; no further per-transition cut was made, since the drive found no overhead beyond the commit and the row's own action (`5775dbfd6`).
- [fabricengine-per-test-times-2026-11-07](speed/fabricengine-per-test-times-2026-11-07.md) — the time of every `internal/fabricengine` test run one by one on a quiet machine, and what the slowest fifteen spend it on.
  Outcome: declined; nothing proposed to build; later changes ran several of its slowest tests in parallel (`bf05b2efc`, `d05198211`) and replaced the narrow tests with broad flow tests (`42172d7c2`, `fabric-tests-flows`).
- [test-targets-bench-2026-11-07](speed/test-targets-bench-2026-11-07.md) — a whole tier 1 pass and an `internal/fabricengine` pass after the hub's tier commands began using `{test_targets}`.
  Outcome: declined; nothing proposed to build, and the 48 s expectation lost its subject once `internal/fabricengine`'s narrow tests were replaced with broad flow tests (`42172d7c2`, `fabric-tests-flows`).
- [fabric-test-cuts-remeasure-2026-11-08](speed/fabric-test-cuts-remeasure-2026-11-08.md) — the `internal/fabricengine` tier 1 time with and without the two test cuts of 2026-11-08.
  Outcome: declined; nothing to act on; the measured cuts stayed, and later changes cut and reshaped the package's tests further (`836cd4121`, `fabric-rules-into-core`; `42172d7c2`, `fabric-tests-flows`).
- [fabricengine-shards-2026-11-09](speed/fabricengine-shards-2026-11-09/report.md) — whether running `internal/fabricengine`'s tier 1 tests as two or four shards cuts its wall.
  Outcome: declined; sharding was not built (`5b5c297bc`), and fewer git spawns (`e19a2e86d`) and fewer serial tests (`bf05b2efc`) followed.
- [redundancy-confirmed-survey-2026-11-16](speed/redundancy-confirmed-survey-2026-11-16/report.md) — the mutation-confirmed redundancy candidates of every package, and a read of 30 of them.
  Outcome: declined; the planned sweep of existing tests was dropped unrun and no test was cut on this list, and `lym gate redundant` was later removed with the coverage maps (`077e1f48a`).
- [test-speed-effect-2026-11-28](speed/test-speed-effect-2026-11-28/report.md) — wall and test time of the packages the test-speed cuts changed, before and after under the same load.
  Outcome: declined; the measurement proposed no change and the cuts stayed.

## survey — ideas from outside projects

- [pocock-skills-2026-12-28](survey/pocock-skills-2026-12-28/report.md) — what changed in Matt Pocock's skills repository since 2026-11-19, and three candidates.
  Outcome: open; two rules for the scribe plugin are not written: a fake behaves only as the real thing is known to behave,
  and a handoff says when it was written and has its reader check the branches and issues it names.
- [harness-needs-web](harness-needs-web.md) — what a harness for unattended coding agents must get right by papers, vendors and users, how well lym meets each need, and eight ranked choices.
  Outcome: open; a run's agents can now start in tents when tent.agents names their kind,
  usage records now name the Claude Code or Codex version and the lym build,
  the orch is told of a version change, and the cost and convergence reports group by it,
  while the update channel is still not set;
  a landing now also halts on the Claude Code settings, hook scripts and MCP server file,
  and on the Codex config, hook and rule files.

## testing — test practice

- [agent-code-checks-web](agent-code-checks-web.md) — which checks catch errors in code that agents write, by published studies, and which of them lym lacks, with the C# tool for each and seven ranked choices.
  Outcome: open; the fix cap's miss of Rust's inline tests is fixed by `fix-cap-misses-rust-tests`,
  the analyzer settings and Stryker.NET are in the .NET hub guide, choice 4 is the gate's `go` lint step,
  and the other choices are not yet acted on.
- [no-fake-other-modules](no-fake-other-modules.md) — the rule against faking another module in tests, and every stand-in found, with a verdict for each.
  Outcome: open; standing fakes remain, among them the kits `shedfake`, `shuttlefake` and `creelfake` and those of the kept `tier0` tests in `landingshed`, `fabriccli`, `pairteardown`, `battenshed` and `reedcli`.

## tokens — token use, cost and models

- [spend-2026-12-27](tokens/spend-2026-12-27/report.md) — a week of this hub's Claude spend by role, what the large roles read and do not use, what small changes and a second review round pay for, and ten ranked savings.
  Outcome: open; the savings of the fixer on Haiku and the orch on Sonnet are declined, and the others are not yet acted on.
- [review-spend-2026-12-10](tokens/review-spend-2026-12-10/report.md) — what Code-Review costs per run after the cache and lens cuts, where a fixer session spends, and three next cuts.
  Outcome: open; each check fork writing its own lens-report file instead of the fixer copying it (rank 2) is neither built nor turned down.
- [model-bench-sonnet-opus-5-6-review](model-bench-sonnet-opus-5-6-review.md) — whether Sonnet 5.6 is good enough as the Code-Review reviewer, on twelve landed changes Opus 5.6 reviewed.
  Outcome: open; the code reviewer of darn profile `light` is now Sonnet, and so is that of `lean`, where the study advised Opus; whether later bug fixes trace to such changes more often is not yet known.
- [haiku-judge](tokens/haiku-judge.md) — Haiku as the Bouncer judge, per row.
  Outcome: declined; a Webster-Bouncer replay on Haiku agreed with Sonnet in 4 of 7 cases, and the operator kept the judge on Sonnet (`35f2bd46e`).
- [session-scope-fix-launch-2026-11-06](tokens/session-scope-fix-launch-2026-11-06/report.md) — the session-scope fix in a real launch.
  Outcome: declined; no further change was needed, as the launch confirmed that the session-scope fix (`c6b5ca661`) holds.
- [model-bench-sonnet-opus-5-6-writer](model-bench-sonnet-opus-5-6-writer.md) — Sonnet 5.6 against Opus 5.6 as the darn writer on eight landed tasks: the gate, the defects, where each came from and the whole cost.
  Outcome: open; the darn profile `lean` now takes the tasks whose entry passes the four signs, which are not yet tried on other tasks.
- [usage-outside-runs-2026-11-18](tokens/usage-outside-runs-2026-11-18/report.md) — weekly Claude usage W45 to W47 of every session tokencount does not count, by kind and model, beside the run spend.
  Outcome: declined; `tools/tokencount` stays as it is, to be run from the prime, and a separate study is made when the whole spend matters.

## turns — agent turns and tool calls

- [batching-hook-remeasure-2026-11-05](turns/batching-hook-remeasure-2026-11-05/report.md) — the batching hook and the edit-round rule, re-measured once the hook reached forks.
  Outcome: declined; the hook was not removed: it now waits for the transcript, which its missed firings needed (`7c77e08d0`), and a re-measurement kept it (`b1f70926c`).
- [session-loop-count](session-loop-count.md) — how often agents go in circles inside a session, from the transcripts of 907 landed runs: three small loops, and what a loop detector would have fired on.
  Outcome: declined; no loop detector is built, since agents almost never went in circles, and the edit-loop watch was removed for the same reason.

## twill — fork-based writers and fixers

- [twill-discussion-fork0-bench](twill/twill-discussion-fork0-bench.md) — Discussion-Write: today's twill, the critical fixer, and fork0 with the critical fixer.
  Outcome: declined; Discussion-Write got neither the writer fork nor the critical judge, which were built for Plan-Write only (`cbd6887d7`).
- [twill-rationale-bench](twill/twill-rationale-bench.md) — Plan-Write: fork0 with a rationale file against fork0.
  Outcome: declined; the rationale file was not adopted, and Plan-Write got fork0 without it (`cbd6887d7`).
- [twill-plan-bench-sonnet](twill/plan-bench/twill-plan-bench-sonnet/report.md) — twill on Plan-Write with Sonnet at high effort.
  Outcome: declined; `sonnet[high]` was not adopted for the twill Plan writer, whose template default is `opus[medium]`.
- [twill-plan-bench-sonnet-medium-fable](twill/plan-bench/twill-plan-bench-sonnet-medium-fable/report.md) — twill on Sonnet at medium effort, and a single Fable writer.
  Outcome: declined; neither `sonnet[medium]` twill nor a single Fable writer was adopted, and the Plan writer's template default is `opus[medium]`.

## weaver — the cold-start implementer

- [weaver-parallel-study](weaver-parallel-study.md) — the wall time landed Weaver runs would have saved by running independent batches, or single cards, in parallel.
  Outcome: declined; parallel batches are not built, as the study advised.
