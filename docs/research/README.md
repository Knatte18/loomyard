# Research

Measurement studies of LoomYard's own runs and tools, grouped by topic.
A study is a single report file,
or a folder that holds `report.md` beside the scripts and data behind it.
A folder inside a topic groups a series of near-identical studies.
Each report records its own runs at a point in time and is not rewritten when the code changes.
A study's script finds the repository root with `git rev-parse --show-toplevel`, so it runs from any folder depth.

## autonomy — runs without an operator

- [orch-unattended-rules](orch-unattended-rules.md) — which full-autonomy rules the orch role holds, and which wait for severe-halt and stall posts that are not built.
- [stop-classes-2026-11-27](autonomy/stop-classes-2026-11-27.md) — which stops runs hit over two weeks, who settled them, a proposed settlement table, and the notices that fired for correct waits.

## board — the rendered board and the policy for keeping it

- [board-policy-darn-default](board-policy-darn-default.md) — recipe wording in the shipped board policy that predated `darn` as the default, and where else it was checked.
- [bolt-readme-settings-study](bolt-readme-settings-study.md) — which hub and beam settings the Bolt README should show, where each is read from, and what showing them costs.

## burler — review rounds, lenses and fixers

- [burler-fan-tuning-bench-2026-10-16](burler/burler-fan-tuning-bench-2026-10-16/report.md) — whether a tuned lens fan broadens a Burler review.
- [burler-fork-review-audit-2026-10-16](burler/burler-fork-review-audit-2026-10-16/report.md) — a reviewer master that forks its review, fixes, and reviews its own fix.
- [concrete-review-findings-2026-11-03](burler/concrete-review-findings-2026-11-03/report.md) — whether Plan and Discussion reviewers already write concrete findings.
- [fixers-on-sonnet-2026-11-03](burler/fixers-on-sonnet-2026-11-03/report.md) — Plan and Discussion fixers on Sonnet against Opus.
- [hardener-works-study.md](hardener-works-study.md) — whether the hardener's two fabric campaigns found and fixed real faults, kept focus and converged, and what they cost.
- [review-setup-audit-2026-10-28](burler/review-setup-audit-2026-10-28/report.md) — what each part of the review setup is worth, read from landed loom runs.
- [session-fork-spike.md](burler/session-fork-spike.md) — whether a review forked over lenses from one session finds more than one reviewer.

### lens-fan — the cost of the lens fan

- [lens-fan-cost-analysis.md](burler/lens-fan/lens-fan-cost-analysis.md) — the cost of the Burler lens fan on one run's reviews.
- [lens-fan-lab-phase0.md](burler/lens-fan/lens-fan-lab-phase0.md) — what the fan's forks read, and variants of the master's instructions.
- [lens-fan-lab-phase1.md](burler/lens-fan/lens-fan-lab-phase1.md) — measured runs of the master-instruction variants.

## claude — Claude Code features

- [code-mode-bench-2026-11-16](claude/code-mode-bench-2026-11-16/report.md) — Code Mode and shell pipelines on the Plan writer, one sample per arm.
- [code-mode-darn-bench-2026-11-17](claude/code-mode-darn-bench-2026-11-17/report.md) — Code Mode on a darn writer repeating one edit across packages, one sample per arm, and a check that the shell guard holds in a script.
- [code-mode-web-research-2026-11-16](claude/code-mode-web-research-2026-11-16/report.md) — how Anthropic and users say to use Code Mode, each tip judged for lym's writers, and a correction to the bench's reading of `Poll`.

## cleanup — what to cut

- [unused-features-2026-11-18](cleanup/unused-features-2026-11-18/report.md) — verbs and config keys with no use in three weeks of transcripts and hub configs, as a candidate list for the operator.

## codex — the Codex engine

- [codex-feasibility.md](codex/codex-feasibility.md) — which Claude couplings stand between lym and the Codex CLI.
- [codex-spike-2026-10-24](codex/codex-spike-2026-10-24/report.md) — a hands-on spike of the Codex CLI: its pane, hooks and sessions.
- [codex-twill-spike-2026-10-24](codex/codex-twill-spike-2026-10-24/report.md) — a fan of Codex forks with inherited context.
- [codex-hook-delivery-2026-10-28](codex/codex-hook-delivery-2026-10-28/report.md) — whether Codex can take creel posts through hooks.
- [stencil-engine-audit-2026-10-24](codex/stencil-engine-audit-2026-10-24/report.md) — the Claude-specific mechanics in the stencils, and what a second engine needs.

### engine-trial — real Codex launches through lym

- [codex-engine-trial-home-sandbox-2026-11-03.md](codex/engine-trial/codex-engine-trial-home-sandbox-2026-11-03.md) — home, trust, sandbox and refusals.
- [codex-engine-trial-hooks-guards-skills-2026-11-03.md](codex/engine-trial/codex-engine-trial-hooks-guards-skills-2026-11-03.md) — hooks, shell guards and skills.
- [codex-engine-trial-pane-load-2026-11-03.md](codex/engine-trial/codex-engine-trial-pane-load-2026-11-03.md) — pane, sends, creel by the pane path, and load.
- [codex-engine-trial-darn-e2e-2026-11-05.md](codex/engine-trial/codex-engine-trial-darn-e2e-2026-11-05.md) — a darn run with a Codex writer.
- [codex-creel-trial-2026-11-05.md](codex/engine-trial/codex-creel-trial-2026-11-05.md) — creel mail reaching Codex sessions through the new hooks.

### astra — Codex Astra as a plan reviewer

- [codex-astra-solo-bench-2026-10-25](codex/astra/codex-astra-solo-bench-2026-10-25/report.md) — Codex Astra against solo Opus as a plan reviewer.
- [codex-astra-solo-high-bench-2026-10-27](codex/astra/codex-astra-solo-high-bench-2026-10-27/report.md) — Astra at high effort against medium effort, solo, on one plan.
- [codex-astra-fan-bench-2026-10-27](codex/astra/codex-astra-fan-bench-2026-10-27/report.md) — an Astra lens fan against the Claude fan on one plan.
- [codex-astra-fork-fan-bench-2026-10-27](codex/astra/codex-astra-fork-fan-bench-2026-10-27/report.md) — an Astra fan with real forks against the Claude fan.
- [codex-astra-context-parity-bench-2026-10-27](codex/astra/codex-astra-context-parity-bench-2026-10-27/report.md) — the Astra fork fan given the Claude reviewers' context.
- [codex-astra-tuned-prompt-bench-2026-10-27](codex/astra/codex-astra-tuned-prompt-bench-2026-10-27/report.md) — the Astra forked fan with a tuned reviewer prompt against the Claude fan.
- [codex-astra-tuned-p1-high-bench-2026-10-27](codex/astra/codex-astra-tuned-p1-high-bench-2026-10-27/report.md) — the tuned prompt on plan P1 at high effort.
- [codex-astra-tuned-p1-med-bench-2026-10-27](codex/astra/codex-astra-tuned-p1-med-bench-2026-10-27/report.md) — the tuned prompt on plan P1 at medium effort.
- [codex-astra-tuned-p4-med-bench-2026-10-27](codex/astra/codex-astra-tuned-p4-med-bench-2026-10-27/report.md) — the tuned prompt on plan P4 at medium effort.

### v2 — the Astra forked fan with reading block v2

- [codex-v2-p1-bench-2026-10-27](codex/v2/codex-v2-p1-bench-2026-10-27/report.md) — on plan P1: one high run against two medium runs.
- [codex-v2-p2-bench-2026-10-27](codex/v2/codex-v2-p2-bench-2026-10-27/report.md) — with a 20-call fork cap on plan P2: one high run against two medium runs.
- [codex-v2-p4-bench-2026-10-27](codex/v2/codex-v2-p4-bench-2026-10-27/report.md) — with a 20-call fork cap on plan P4: one high run against two medium runs.
- [codex-p2-gap-texts-bench-2026-10-27](codex/v2/codex-p2-gap-texts-bench-2026-10-27/report.md) — on plan P2 with three texts from the gap study: two medium runs.

### review — Codex reviews against Claude reviews

- [codex-review-bench-2026-10-25](codex/review/codex-review-bench-2026-10-25/report.md) — Codex as a Burler reviewer against Claude reviews.
- [claude-review-gaps-2026-10-27](codex/review/claude-review-gaps-2026-10-27/report.md) — what the Claude lens fan misses that Codex Astra finds.
- [codex-code-review-bench-2026-10-28](codex/review/codex-code-review-bench-2026-10-28/report.md) — the Astra forked fan as Code reviewer on two darn diffs.
- [codex-review-yardstick-2026-10-28](codex/review/codex-review-yardstick-2026-10-28/report.md) — Codex code review with the decision record as yardstick.

## creel — mail between sessions

- [creel-hook-delivery-2026-10-25](creel/creel-hook-delivery-2026-10-25/report.md) — creel mail delivery through a tool-boundary hook.
- [creel-hook-channels-2026-10-28](creel/creel-hook-channels-2026-10-28/report.md) — which hook channels deliver a creel post, and which the operator sees.
- [creel-midturn-trust-2026-10-28](creel/creel-midturn-trust-2026-10-28/report.md) — whether a mid-turn creel post gets acted on, and whether the operator sees it.

### audit — creel stage 1

- [creel-audit-2026-10-15](creel/audit/creel-audit-2026-10-15/report.md) — the stage 1 audit.
- [creel-audit-2026-10-16](creel/audit/creel-audit-2026-10-16/report.md) — the first re-test.
- [creel-audit-2026-10-17](creel/audit/creel-audit-2026-10-17/report.md) — the second re-test.

## docs — the repository's own documentation

- [readme-refresh-module-layers](readme-refresh-module-layers.md) — which statements in the top-level `README.md` had fallen behind the code, and what replaced them.
- [overview-and-loom-help-stale](overview-and-loom-help-stale.md) — which statements in the opening of `docs/overview.md` and in `lym loom --help` had fallen behind the code, and what replaced them.

## drift — the Drift stages

- [drift-whole-review-2026-11-04.md](drift/drift-whole-review-2026-11-04.md) — Drift as a whole: a map, a fault analysis and a reworked design.

### csharp-trial — Drift on the C# sandbox hub

- [drift-csharp-trial-2026-11-03.md](drift/csharp-trial/drift-csharp-trial-2026-11-03.md) — the first trial.
- [drift-csharp-trial-2-2026-11-03.md](drift/csharp-trial/drift-csharp-trial-2-2026-11-03.md) — the second trial.

## engines — candidate agent engines

- [gemini-antigravity-engine-study-2026-11-17.md](engines/gemini-antigravity-engine-study-2026-11-17.md) — the work to support Gemini CLI or Antigravity CLI as a third agent engine, measured against Codex.

## gate — where gate runs execute

- [septim-gate-bench](gate/septim-gate-bench.md) — `tier0`, `tier1` and `tier2` on the second machine with all cores and warm runs that run every test.
- [septim-gate-measure](gate/septim-gate-measure.md) — `tier1` and `tier2` timed in WSL2 on the second machine, set against Neve's run records.
- [septim-farm-trial-2026-12-02](gate/septim-farm-trial-2026-12-02.md) — the first trial of the farm on Septim: pairing over SSH, start probes, disk changes, `apt-get` against its recordings, name resolution, and how tmux-tier tests fail on the farm.
- [septim-farm-tmux-tier-2026-12-02](gate/septim-farm-tmux-tier-2026-12-02.md) — why tmux-tier tests fail on the farm on Septim: no `SHELL` and no UTF-8 locale in a run, and the proposed fix.
- [septim-farm-study](gate/septim-farm-study.md) — how much work and how realistic it is to run tier runs in WSL2 on a second machine, with the code stored there or only held in RAM.

## glyph — what Webster forks read

- [glyph-audit-2026-10-12](glyph/glyph-audit-2026-10-12/report.md) — the Webster kick-start pack.
- [glyph-audit-2026-10-13](glyph/glyph-audit-2026-10-13/report.md) — read-all-first forks against earlier Webster forks.
- [glyph-audit-2026-10-15](glyph/glyph-audit-2026-10-15/report.md) — the pack-file layout against read-all-first forks.
- [glyph-audit-2026-10-17](glyph/glyph-audit-2026-10-17/report.md) — what Webster forks read.

## loom — planning and agent instructions

- [claude-md-rule-map-2026-10-29.md](loom/claude-md-rule-map-2026-10-29.md) — each rule of `CLAUDE.md` mapped to where lym's agents already get it.
- [plan-writer-audit-2026-10-24](loom/plan-writer-audit-2026-10-24/report.md) — the Plan writer's cost, rounds, wall time and `relevant.md` coverage.
- [writer-cost-remeasure-2026-11-08](loom/writer-cost-remeasure-2026-11-08/report.md) — writer lookups and Plan phase cost, re-measured on the tapestry runs after the Discussion lookup change.
- [darn-writer-anatomy-2026-11-08](loom/darn-writer-anatomy-2026-11-08/report.md) — the darn writer's cost by token kind and activity, gate-wait cache rewrites, and what a writer that leaves gate failures to a fixer would save.

- [advisor-model-trial-2026-11-11](loom/advisor-model-trial-2026-11-11/report.md) — tuning a darn writer prompt for an Opus advisor; stopped before any rerun, with the advisor's settings key and what blocks a per-run advisor.

- [reparent-running-task-2026-11-12.md](loom/reparent-running-task-2026-11-12.md) — every place a task records its parent or membership, and what a re-parent verb would write.

- [lym-state-map-2026-11-15.md](loom/lym-state-map-2026-11-15.md) — every piece of state lym keeps, where it lives and whether git holds it, the steps of `lym adopt`, the adopt failures on record and a first-draft state machine of a run.

- [adopt-build-revision-2026-11-16](loom/adopt-build-revision-2026-11-16/report.md) — what the remaining members of the beam `adopt-build` take, deliver and depend on after the run FSM and the orch's own-session resume landed, with revised bodies and decision records.

### plan-split — splitting a plan into parts

- [plan-split-bench-2026-11-01](loom/plan-split/plan-split-bench-2026-11-01/report.md) — Parts-Write and Parts-Plan-Write against Plan-Write.
- [plan-split-tune-2026-11-02](loom/plan-split/plan-split-tune-2026-11-02/report.md) — round 1 changes to the plan-split writers, and their replay.

## platform — where lym runs

- [linux-portability-survey.md](platform/linux-portability-survey.md) — what broke when the Go test suite first ran on Linux.
- [sandboxing-options-2026-10-30.md](platform/sandboxing-options-2026-10-30.md) — sandboxing options for a closed area for lym.
- [landlock-area-2026-11-23.md](platform/landlock-area-2026-11-23.md) — whether a lym-started Landlock area closes the bus and other hubs' tmux without root, measured with [its probe](platform/landlock-probe/main.go).
- [sandbox-without-new-kernel-2026-11-23.md](platform/sandbox-without-new-kernel-2026-11-23.md) — what closes the bus and other hubs' tmux on kernel 7.0 without root: a seccomp connect supervisor, measured with [its probe](platform/seccomp-connect-probe/main.go) and [a take-away probe](platform/same-uid-probe/main.go).
- [landlock-abi9-kernel-2026-11-30.md](platform/landlock-abi9-kernel-2026-11-30.md) — which kernel brings Landlock ABI 9, how Neve installs and rolls it back, and what the closed-area design loses, with [its probe](platform/landlock-resolve-unix-probe/main.go).

## quarry — code search

- [tsa-quarry-2026-10-24](quarry/tsa-quarry-2026-10-24/report.md) — ideas from tree-sitter-analyzer for quarry.

## reed — panes and Claude Code hooks

- [psmux-tui-behavior.md](reed/psmux-tui-behavior.md) — the claude TUI under psmux on Windows.
- [reed-hooks-exploration.md](reed/reed-hooks-exploration.md) — Claude Code hooks and `claude agents --json`.

## retro — audits of landed runs

- [retro-20261116-115411](retro/retro-20261116-115411/report.md) — ten runs landed up to 2026-11-16T11:54:11Z, audited from their transcripts, with four proposals to the agent environment, most severe first.

## rewrite — clean-room rewrites

- [shrink-estimate-2026-11-18](rewrite/shrink-estimate-2026-11-18/report.md) — how much smaller a clean rewrite of the seven most patched modules would be, with a `landingshed` spec for a pilot.

## speed — test and start time

- [darn-slowdown-study](darn-slowdown-study.md) — why landed darn runs took longer week by week from 2026-W44 to W48: profile mix, gate waiting against running, review, load and landing waits.
- [gate-cpu-study](gate-cpu-study.md) — what uses the CPU in gate runs, the W44 to W45 verify jump, and ranked ways to cut test time.
- [hub-services-cpu-profile](hub-services-cpu-profile.md) — what the hub's long-lived services and `loom step` spend CPU on, from `/proc` counters, and ranked fixes.
- [batten-start-2026-10-18](speed/batten-start-2026-10-18/report.md) — the time of a batten start before the fast-start plan.
- [gate-fewer-launches-2026-10-31](speed/gate-fewer-launches-2026-10-31/report.md) — new test binaries and launches per gate tier.
- [gate-fewer-binaries-trial-2026-11-01](speed/gate-fewer-binaries-trial-2026-11-01/report.md) — trials of fewer new test binaries per gate run.
- [fabric-test-speed-survey-2026-11-03.md](speed/fabric-test-speed-survey-2026-11-03.md) — where `internal/fabricengine` test time goes, and how to cut it.
- [task-runtime-before-after-2026-11-06](speed/task-runtime-before-after-2026-11-06/report.md) — whether darn and tapestry runs take less active time since turn-savings, and how much of it P1 can claim.
- [run-slowness-causes-2026-11-06](speed/run-slowness-causes-2026-11-06/report.md) — where a run's wall time goes, what made darn runs slower, and the changes that would cut it, ranked.
- [tier1-test-revision-2026-11-06](speed/tier1-test-revision-2026-11-06/report.md) — where a tier 1 pass goes, which levers of the fabricengine survey still stand, which tests can fold, and the changes that would cut a pass, ranked.
- [testmap-upkeep-2026-11-11](speed/testmap-upkeep-2026-11-11/report.md) — three independent proposals, two by Fable and one by Opus, for keeping the per-test coverage maps fresh, compared side by side.
- [coverage-map-pilot-2026-11-12](speed/coverage-map-pilot-2026-11-12/report.md) — a pilot of the coverage map on `internal/adoptcli`: what building it costs, and whether its redundancy candidates hold up as deletable tests.
- [testmap-smart-build-2026-11-15](speed/testmap-smart-build-2026-11-15/report.md) — five ways to build and keep the per-test coverage maps more cheaply, weighed by three probes on `internal/loomcli`, with one recommended design.
- [map-tooling-trial-2026-11-17](speed/map-tooling-trial-2026-11-17/report.md) — `lym gate test --map` and `lym gate redundant` run on `internal/durfmt` and `internal/boardengine`: cost, map agreement with single-test runs, leftovers, and the defects found.
- [redundant-candidates-check-2026-11-17](speed/redundant-candidates-check-2026-11-17/report.md) — `lym gate redundant internal/boardengine` after the kill-count fix: its lists against the trial's 14 candidates, and five candidates read by hand against their covering tests.
- [testmap-use-cases-2026-11-18](speed/testmap-use-cases-2026-11-18/report.md) — what the per-test coverage maps can do for lym and its agents: every use found in research and practice, ranked, with the top three argued and the rest ruled out.
- [mutation-trial-2026-11-19](speed/mutation-trial-2026-11-19/report.md) — `lym gate mutate` replayed on 20 landed diffs: mutants run, killed, survived and unjudged, the survivors judged by hand, and the decision to build the `mutation` report step.
- [testmap-worth-evaluation](testmap-worth-evaluation.md) — every user of the coverage maps, what each has given against its cost, and which to remove.
- [test-time-measure-2026-11-27](speed/test-time-measure-2026-11-27/report.md) — test and wall time of every package's tier0 and tier1 tests, the packages worth a cut and where build dominates.
- [gate-fixed-cost-2026-11-27](speed/gate-fixed-cost-2026-11-27/report.md) — what each fixed step of a tier1 gate call costs, and one recommended change per step.
- [test-speed-effect-2026-11-28](speed/test-speed-effect-2026-11-28/report.md) — wall and test time of the packages the test-speed cuts changed, before and after under the same load.
- [finalize-time-2026-12-01](speed/finalize-time-2026-12-01/report.md) — where Finalize time went for the runs that landed on 11-30 and 12-01: batch wait, gate run and wait, merge and push, and why the phase read about 45 minutes a run.
- [gate-slot-count-2026-11-30](speed/gate-slot-count-2026-11-30/report.md) — the hub's gate slot count read from the gate run records: tier1 throughput by runs side by side, and wait and run time per slot period.
- [gate-test-parallel-2026-11-30](speed/gate-test-parallel-2026-11-30.md) — tier1 gate runs with `-parallel=12` and tier2 runs with and without it: walls, failures and the load beside each run.
- [fabric-core-remeasure-2026-12-01](speed/fabric-core-remeasure-2026-12-01.md) — fabric's test time, fixtures, test lines and gate scope before and after its rules moved into `internal/fabriccore`.

## survey — ideas from outside projects

- [pocock-skills-2026-11-19](survey/pocock-skills-2026-11-19/report.md) — what LoomYard could take from Matt Pocock's skills repository: each candidate's landing place, gain, cost and verdict, with the three best written as board notes.

## testing — test practice

- [no-fake-other-modules](no-fake-other-modules.md) — the rule against faking another module in tests, and every stand-in found, with a verdict for each.

## tokens — token use, cost and models

- [token-audit-2026-10-22](tokens/token-audit-2026-10-22/report.md) — where Claude tokens went over two weeks of runs.
- [token-usage-by-role.md](tokens/token-usage-by-role.md) — token usage and time per role.
- [haiku-judge.md](tokens/haiku-judge.md) — Haiku as the Bouncer judge, per row.
- [startup-context-2026-11-05](tokens/startup-context-2026-11-05/report.md) — what the orch and a spawned role load at start, by source, and how to leave out what they do not need.
- [session-scope-launch-2026-11-06](tokens/session-scope-launch-2026-11-06/report.md) — which session-scope settings work in a real Claude Code launch, and the start load with and without them.
- [session-scope-fix-launch-2026-11-06](tokens/session-scope-fix-launch-2026-11-06/report.md) — the session-scope fix in a real launch: first-request tokens of a spawned role and an orch, the `Workflow` tool gone, preloaded and plugin skills kept.
- [role-tool-schemas-2026-11-07](tokens/role-tool-schemas-2026-11-07/report.md) — each tool's schema tokens in a role's and the orch's first request, the tools each role called, and `--disallowedTools` against `permissions.deny`.
- [usage-outside-runs-2026-11-18](tokens/usage-outside-runs-2026-11-18/report.md) — weekly Claude usage W45 to W47 of every session tokencount does not count, by kind and model, beside the run spend.

### model-downgrade — cheaper models per role

- [model-downgrade.md](tokens/model-downgrade/model-downgrade.md) — the roles that could run on a cheaper model.
- [model-downgrade-results.md](tokens/model-downgrade/model-downgrade-results.md) — what was tried per role, and what was decided.

## turns — agent turns and tool calls

- [turn-audit-2026-10-28](turns/turn-audit-2026-10-28/report.md) — where the turns of an agent session go, and which a merge would remove.
- [review-turn-audit-2026-11-01](turns/review-turn-audit-2026-11-01/report.md) — the turns, context and cost of the Discussion and Plan review segment.
- [batching-effect-audit-2026-11-01](turns/batching-effect-audit-2026-11-01/report.md) — the Plan and Discussion writers before and after the batching sentences.
- [hook-first-effect.md](turns/hook-first-effect.md) — the effect of reading a session's state from hook lines before the pane.
- [turn-savings-measure-2026-11-04](turns/turn-savings-measure-2026-11-04/report.md) — turn savings measured on landed runs.
- [writer-lookups-measure-2026-11-04](turns/writer-lookups-measure-2026-11-04/report.md) — how the Plan and Discussion writers explore the code and use lookup subagents.
- [batching-hook-remeasure-2026-11-05](turns/batching-hook-remeasure-2026-11-05/report.md) — the batching hook and the edit-round rule, re-measured once the hook reached forks.

## twill — fork-based writers and fixers

- [discussion-bench.md](twill/discussion-bench.md) — a chair and advisors against the solo Discussion writer.
- [twill-discussion-bench](twill/twill-discussion-bench/report.md) — twill on Discussion-Write, round 1.
- [twill-discussion-fork0-bench.md](twill/twill-discussion-fork0-bench.md) — Discussion-Write: today's twill, the critical fixer, and fork0 with the critical fixer.
- [twill-fixer-bench.md](twill/twill-fixer-bench.md) — Plan-Write: after and fork0 against today's judge and a critical fixer.
- [twill-fork0-bench.md](twill/twill-fork0-bench.md) — Plan-Write: fork0 against after, both with the critical fixer.
- [twill-rationale-bench.md](twill/twill-rationale-bench.md) — Plan-Write: fork0 with a rationale file against fork0.
- [twill-fork-timing-bench.md](twill/twill-fork-timing-bench.md) — spawning the forks before writing against after writing.
- [twill-fork-timing-plan-bench.md](twill/twill-fork-timing-plan-bench.md) — Plan-Write: spawning after writing against a writer fork.
- [burler-twill-fixer-bench-2026-10-16](twill/burler-twill-fixer-bench-2026-10-16/report.md) — today's fixer against a fixer that checks its own fix with forks.

### plan-bench — twill on Plan-Write

- [twill-plan-bench](twill/plan-bench/twill-plan-bench/report.md) — the first bench and its later rounds.
- [twill-plan-bench-sonnet](twill/plan-bench/twill-plan-bench-sonnet/report.md) — the Sonnet arm.
- [twill-plan-bench-sonnet-medium-fable](twill/plan-bench/twill-plan-bench-sonnet-medium-fable/report.md) — twill on Sonnet at medium effort, and a single Fable writer.

## weaver — the cold-start implementer

- [bench-2026-11-27](weaver/bench-2026-11-27/report.md) — Weaver against Webster on three landed plans: time, cost and quality, and what Weaver needs before it replaces Webster.
- [bench-2026-11-28](weaver/bench-2026-11-28/report.md) — the same comparison again on one of those plans, with Weaver's cache reads per batch against Webster's per fork.
- [weaver-tuning-bench](weaver-tuning-bench.md) — start context, re-read tokens and test time per batch after Weaver's tuning change, against one-card batches.
- [dag-estimate-calibration-2026-11-30](weaver/dag-estimate-calibration-2026-11-30.md) — what the `dag` profile's batch estimate left out against that run's measured peaks, and the refitted coefficients.
- [weaver-bench-quality-review](weaver-bench-quality-review.md) — batches, estimate against measured peak, cost and test time under the refitted `dag` coefficients, and a review of the result against the landed code.
- [weaver-parallel-study](weaver-parallel-study.md) — the wall time landed Weaver runs would have saved by running independent batches, or single cards, in parallel.
- [implementer-time-breakdown](implementer-time-breakdown.md) — where the implementer phase of ten landed Weaver and Webster runs went, what stalled `kde-window-placement-build`, and where the time can be cut.

## webster — implementation batches

- [parallel-batches-2026-10-17](webster/parallel-batches-2026-10-17/report.md) — how often cards and batches could have run in parallel worktrees.
- [gate-time-2026-11-28](webster/gate-time-2026-11-28.md) — where Webster and Weaver rows spend their gate time before and after the card gate took in dependent packages, and the cuts ranked.

### batch-budget — the batcher's budget profiles

- [batch-budget-trial-2026-10-24](webster/batch-budget/batch-budget-trial-2026-10-24/report.md) — the cautious profile against the wide one.
- [batch-budget-trial-2026-11-01](webster/batch-budget/batch-budget-trial-2026-11-01/report.md) — a recheck on later runs.
