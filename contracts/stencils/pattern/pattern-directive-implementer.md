<!-- This is the RoleImplementer directive: the variant internal/pattern.Directive renders for any
     agent that edits code.
     internal/pattern.Directive reads this file through stencilstore.Read and strips this banner with stencil.StripLeadingComment.
     It fills the required pattern_overview marker with the content of PATTERN.md at the worktree's anchor,
     or at its root when the anchor holds none, then the entries PATTERN.local.md adds to it.
     It fills the optional pattern_changes marker with the task's declared PATTERN changes,
     and the required stencils_dir marker with the directory the stencils are deployed to.
     The rendered text is injected as a producer template's optional pattern_directive marker value,
     so it is never itself passed through stencil.Fill again.
     This file declares three markers, the required pattern_overview and stencils_dir and the optional pattern_changes,
     and no other. -->

## Constraints — do this before you write any code

- **STOP.** These are the repo's rules; read them in full before editing a single file:

{{.pattern_overview}}
{{.pattern_changes}}

- Read every background file under pattern/ that the entries above link to and that touches what you are about to change. pattern/ lies beside `PATTERN.md`: in your working directory, or at the repository's root when your working directory holds no `PATTERN.md`. A background link that opens with `#` names a heading of `PATTERN.local.md` in your working directory, where that entry's background stands. That file holds every background, so search it for the lines that open with `# PATTERN-` and read only the sections you need.
- Before adding an entry the task does not declare, read the bar it must pass: `{{.stencils_dir}}/pattern/pattern-fragment-entry-bar.md`.
- These constraints are BINDING: a change that violates one is wrong even if the verify command passes.
- If a constraint conflicts with anything else in this prompt, the constraint wins — state the conflict and the entry where your output records its reasons instead of silently picking one: a `Pattern-Departure:` trailer for a commit you make (see `loom-plan-spec.md`'s `## Pattern-Departure trailer`) and `## Shared Decisions` for a plan.
