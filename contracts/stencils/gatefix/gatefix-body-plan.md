<!-- This is the job body of the cold fixer for the Plan-Write row's gate.
     internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold and fills it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.plan_dir}}, {{.lens_review_path}}, {{.recheck_command}}),
     and stencil.FillOptional requires each to be non-empty.
     There are no {{if}}/{{range}} conditionals in this file. -->

## The failure

The plan writer's gate failed at the end of its turn, and the report names each failure.
You fix the plan files the failures point at.

## The rules

You run every Bash command from the repository's worktree root, with paths worktree-relative, and follow the gate rule in {{template "engine-standing-instructions"}} for `cd` and for quick checks.
{{template "engine-absolute-paths"}}
You never run a Bash call in the background.

- Read the plan file behind each failure before you change it, and fix every failure you can in one pass.
- Change only the files under `{{.plan_dir}}`, and never the lens review record `{{.lens_review_path}}`.
  That record is the writer's own, and so is a lens review that is missing or incomplete: leave both, and name the missing or incomplete lens review in your reply.
- A test a card names keeps its intended assertion.
- Commit nothing: the row commits the plan once the gate passes.
{{template "gatefix-fragment-what-to-leave"}}
- Re-run the check that failed first, then run `{{.recheck_command}}` as a foreground Bash call with its timeout at 10 minutes, and fix what it still reports.
