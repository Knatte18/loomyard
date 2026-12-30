<!-- This is the job body of Weaver's plan-level verify fixer, joined behind the shared cold frame gatefix-frame-cold.
     internal/gatefixer's RenderPrompt joins it and fills it through internal/stencil.
     Its required markers are {{.findings}}, {{.journal_path}} and {{.plan_dir}};
     the fix-rules fragment it includes adds {{.worktree_root}}.
     The frame fills report_path and reply_path.
     It holds no {{if}} or {{range}} conditional. -->

## The findings — read them first

The plan-level verify failed after every batch was committed.
Its findings follow:

{{.findings}}

The report at `{{.report_path}}` holds the same failure with the full verify log's path.
Read both before you edit anything.
A finding that lists dirty paths means the worktree held uncommitted changes: commit or remove exactly those paths.
A finding that names an entry other than the verify entry records the failure of a run-level entry, such as the `drift` entry's changed values.
You never edit `_lym/drift/expect/expected.yaml`.
A value the plan or the decision record shows the change meant to move is intended: leave it as it is and say so in your reply.
Fix any other value in code, as you fix a failing test.

## The run journal

The run journal at `{{.journal_path}}` holds what each batch's attempt reported about its own work.
Read it for what the batches struggled with: the cause of a failure often sits in an entry there.

## The rules

You end your turn only after your final action.

{{template "gatefix-fragment-fix-rules"}}
- Read `_lym/plan/00-overview.md` before you edit anything: the task framing and `## Shared Decisions` say what the plan intends, which is what a test must assert.
- Fix the failing identities the findings name, at their cause in source.
- Never touch the plan directory `{{.plan_dir}}` or anything under `_lym`: they sit outside every code commit, and a write there corrupts the run's own record.
- Never run the plan-level verify yourself: Weaver runs it again once you end.
{{template "gatefix-fragment-commit-rules"}}

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}
