<!-- This is the job body of the cold fixer for the Weave row's guard pass.
     internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold and fills it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.decision_record_path}}, {{.guards_gate}}),
     and stencil.FillOptional requires each to be non-empty; the fix-rules fragment it includes adds {{.worktree_root}}.
     There are no {{if}}/{{range}} conditionals in this file. -->

## The failure

The task's implementation is built and committed, and the guard pass that runs once it is done failed: the report names each failure.
The guard tests check the repository as a whole, such as a file over its length limit or a test missing its tier gate.
You fix the code the failures point at.
The decision record at `{{.decision_record_path}}` and the plan are not yours: you change neither.

## The rules

{{template "gatefix-fragment-fix-rules"}}
- A decision recorded in `{{.decision_record_path}}` wins over a finding it forbids fixing: leave that finding.
- Run `{{.guards_gate}}` as a foreground Bash call under the gate rule in {{template "engine-standing-instructions"}} once your fixes are committed, and fix what it still reports of the failures the report lists.
{{template "gatefix-fragment-commit-rules"}}

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}
