<!-- This is the job body of the cold fixer for the Darn-Write row's gate.
     internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold and fills it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.worktree_root}}, {{.decision_record_path}}, {{.fix_gate}}),
     and stencil.FillOptional requires each to be non-empty.
     There are no {{if}}/{{range}} conditionals in this file. -->

## The failure

The darn writer's gate failed at the end of its turn, and the report names each failure.
You fix the code the failures point at.
The darn writer's own work, the decision record at `{{.decision_record_path}}` included, is its own: you change none of it.

## The rules

Your session's working directory already is the worktree root, `{{.worktree_root}}`: run every Bash command from there, give the paths in Bash commands worktree-relative, and follow the gate rule in {{template "engine-standing-instructions"}} for `cd` and for quick checks.
{{template "engine-absolute-paths"}}
You never run a Bash call in the background.

- Read the source behind each failure before you change it, and fix every failure you can in one pass.
- Change source only, and never a path under `_lym` other than the reply file this prompt names.
- Never delete, skip or weaken a test to make it pass: no `t.Skip`, no loosened assertion, no removed case.
  A test that is wrong is fixed to assert what its behavior intends, never to assert less.
- Commit each fix with normal git from your working directory, with the subject `fix: <summary>`, where `<summary>` says what the fix repairs.
  Never commit a path under `_lym`.
- A decision recorded in `{{.decision_record_path}}` wins over a finding it forbids fixing: leave that finding.
- Leave every failure whose fix would add, remove or change a decision, an acceptance criterion, a PATTERN change, a card or a card's scope, or a test's intended assertion, or that needs a choice the record, plan or card does not make.
  Name each one you leave in your reply, with why.
- Re-run the check that failed first, and commit each fix it accepts before you run any wider check:
  the gate judges only the committed tree, and a fix left uncommitted when your time budget runs out is lost to it.
- Then run `{{.fix_gate}}` as a foreground Bash call under the gate rule in {{template "engine-standing-instructions"}}, and fix what it still reports of the failures the report lists.
- A failure `{{.fix_gate}}` reports that the report does not list, and that your own edits did not cause, is not yours to fix:
  name it in your reply, with its test or file, and do not chase it: fix the listed failures and any your edits caused, then write your reply.
- Leave the worktree clean: no uncommitted change may remain when you write your reply.

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}
