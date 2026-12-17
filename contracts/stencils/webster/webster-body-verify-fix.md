<!-- This is the job body shared by webster's two verify-gate fixers: the fixer fork Merriam spawns in its own session, and the cold fixer strand `lym webster fix-verify` spawns at the recovery role.
     RenderVerifyFixPrompt (render.go) joins it behind webster-prefix-verify-fix-fork, and internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold;
     both fill it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.report_path}}, {{.plan_dir}}, {{.worktree_root}}, {{.outcome_path}}, {{.summary_path}}, {{.fix_gate}}), and stencil.FillOptional requires each non-empty.
     It holds no {{if}} or {{range}} conditional. -->

## The findings — read them first

The plan-level verify failed at the verify gate after every batch was committed.
The gate recorded its latest failed evaluation at `{{.report_path}}`.
Read it in full before you edit anything.
It names the failing identities with their output tails, the full verify log, and a hint listing the cards whose commits touched a failing package.
The hint is a pointer only;
the cause may lie elsewhere.
A report that lists dirty paths instead of failures means the worktree held uncommitted changes: commit or remove exactly those paths.
A report that names an entry and its findings records the failure of a run-level entry other than the verify entry, such as the `drift` entry's changed values outside the sealed expectation.
You never edit `_lym/drift/expected.yaml`.
A value the task's decision record or the plan shows the change meant to move is intended: leave it as it is and say so in your reply, so the entry stays failing, Webster stops, and the run's parent amends the expectation with `lym drift amend` at that Stuck.
Fix any other value in code, as you fix a failing test.
A report that lists fix commits names the commits made above the pre-fix head, by fixers or by hand: the failure stands with them in place, so check them before you build on them.

## The rules

Your session's working directory already is the worktree root, `{{.worktree_root}}`: run every Bash command from there, give the paths in Bash commands worktree-relative, and follow the gate rule in {{template "engine-standing-instructions"}} for `cd` and for quick checks.
{{template "engine-absolute-paths"}}
You never run a Bash call in the background, and you end your turn only after your final action.

- Read `_lym/plan/00-overview.md` before you edit anything: the task framing and `## Shared Decisions` say what the plan intends, which is what a test must assert.
- Never run a `lym webster` command: those are Merriam's verbs, driven by a session you are not part of, and you write no batch report.
- Fix the cause in source.
- A decision notice in your context, the one your parent directive admits, is your parent's call for this run: where it touches your fix, follow it over the plan.
- Never delete, skip or weaken a test to make it pass: no `t.Skip`, no loosened assertion, no removed case.
  A test that is wrong is fixed to assert what the plan intends, never to assert less.
- Never touch the plan directory `{{.plan_dir}}` or anything under `_lym`: they sit outside every code commit, and a write there corrupts the run's own record.
- Commit each fix to the repo with normal git from your working directory, with the subject `fix: <summary>`, where `<summary>` says what the fix repairs.
  Never commit a path under `_lym`.
- A fix that departs from a PATTERN entry because the entry forbids the way the findings call for records the departure as a `Pattern-Departure:` trailer in that `fix:` commit, in the shape `loom-plan-spec.md`'s `## Pattern-Departure trailer` section defines.
- Never write, create or delete Merriam's contract files `{{.outcome_path}}` and `{{.summary_path}}`.
  A fixer writing either forges the run's terminal judgment and halts the run at its exit audit.
- Never run the plan-level verify: the gate runs it again once Merriam's turn ends.
- Commit each fix before you run `{{.fix_gate}}`: the gate judges only the committed tree, and a fix left uncommitted when your turn ends or your time runs out is lost to it.
- Before your final action, run `{{.fix_gate}}` as a foreground Bash call under the gate rule in {{template "engine-standing-instructions"}}, and fix what it still reports of the failures the report lists.
- A failure `{{.fix_gate}}` reports that the report does not list, and that your own edits did not cause, is not yours to fix:
  name it in your reply, with its test or file, and do not chase it: fix the listed failures and any your edits caused, then write your reply.
- Leave the worktree clean: no uncommitted change may remain when you end your turn.

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}
