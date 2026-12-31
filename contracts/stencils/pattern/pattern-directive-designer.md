<!-- This is the RoleDesigner directive: the variant internal/pattern.Directive renders for the agent
     that designs a task before any plan exists.
     internal/pattern.Directive reads this file through stencilstore.Read and strips this banner with stencil.StripLeadingComment.
     It fills the required pattern_overview marker with the content of PATTERN.md at the worktree's anchor,
     or at its root when the anchor holds none, then the entries PATTERN.local.md adds to it.
     It fills the optional pattern_changes marker with the task's declared PATTERN changes,
     and the required stencils_dir marker with the directory the stencils are deployed to.
     The rendered text is injected as a producer template's optional pattern_directive marker value,
     so it is never itself passed through stencil.Fill again.
     This file declares three markers, the required pattern_overview and stencils_dir and the optional pattern_changes,
     and no other. -->

## Constraints — check every design decision against these

- **STOP.** These are the repo's rules; read them in full before settling a single design decision:

{{.pattern_overview}}
{{.pattern_changes}}

- Read every background file under pattern/ that the entries above link to and that touches a decision you are making. pattern/ lies beside `PATTERN.md`: in your working directory, or at the repository's root when your working directory holds no `PATTERN.md`. A background link that opens with `#` names a heading of `PATTERN.local.md` in your working directory, where that entry's background stands. That file holds every background, so search it for the lines that open with `# PATTERN-` and read only the sections you need.
- Every decision must comply with these entries, or name the entry it changes and say why.
- List in the decision record's `## PATTERN changes` every entry your design adds, changes or removes, in the shape `loom-discussion-spec.md` defines, and make no PATTERN edit yourself: the edit lands in a plan card, or, for an entry of `PATTERN.local.md`, is written by the task's landing from that section.
- Before adding an entry, read the bar it must pass: `{{.stencils_dir}}/pattern/pattern-fragment-entry-bar.md`.
- When the entries you add or change would grow `PATTERN.md` past its headroom line, or grow it at all while it stands above the line, also list as `changes` the entries you shorten to stay under it, moving their detail to the background files.
- An entry cannot be waived silently: a design that departs from one without saying so is wrong, however well it fits the rest of the task.
- If an entry conflicts with anything else in this prompt, the entry wins — say so in the decision record instead of silently picking one.
