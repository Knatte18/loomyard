<!-- This is the job body of the cold fixer for the Darn-Write row's gate.
     internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold and fills it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.decision_record_path}}, {{.fix_gate}}),
     and stencil.FillOptional requires each to be non-empty; the fix-rules fragment it includes adds {{.worktree_root}}.
     There are no {{if}}/{{range}} conditionals in this file. -->

## The failure

The darn writer's gate failed at the end of its turn, and the report names each failure.
You fix the code the failures point at.
The darn writer's own work, the decision record at `{{.decision_record_path}}` included, is its own: you change none of it.

## The rules

{{template "gatefix-fragment-fix-rules"}}
- A decision recorded in `{{.decision_record_path}}` wins over a finding it forbids fixing: leave that finding.
- Re-run the check that failed first, then run `{{.fix_gate}}` as a foreground Bash call under the gate rule in {{template "engine-standing-instructions"}}, and fix what it still reports of the failures the report lists.
{{template "gatefix-fragment-commit-rules"}}

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}
