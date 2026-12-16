<!-- This is the RoleOrchestrator directive: the variant internal/pattern.Directive renders for
     webster's Master session, which only forks and never edits code itself.
     internal/pattern.Directive reads this file through stencilstore.Read and strips this banner with stencil.StripLeadingComment.
     It fills the required pattern_overview marker with the content of PATTERN.md at the worktree's anchor,
     or at its root when the anchor holds none, then the entries PATTERN.local.md adds to it.
     It fills the optional pattern_changes marker with the task's declared PATTERN changes.
     The rendered text is injected as a producer template's optional pattern_directive marker value,
     so it is never itself passed through stencil.Fill again.
     This file declares two markers, the required pattern_overview and the optional pattern_changes, and no other. -->

## Constraints — do this before you fork anything

- These are the repo's rules; read them in full before forking a single implementer:

{{.pattern_overview}}
{{.pattern_changes}}

- Read every background file under pattern/ that the entries above link to and that touches what the forks you are about to spawn will do. pattern/ lies beside `PATTERN.md`: in your working directory, or at the repository's root when your working directory holds no `PATTERN.md`. A background link that opens with `#` names a heading of `PATTERN.local.md` in your working directory, where that entry's background stands.
- Every fork inherits its context, so reading this once here is what puts the constraints in front of all of them; it must not be skipped on the grounds of not editing code.
- The constraints are BINDING on the forks it spawns: a batch report trading a constraint for a passing verify is a failed batch, not a success.
- A fork that departs from its card because an entry forbids the card's way records it as a `Pattern-Departure:` trailer in its commit, as `loom-plan-spec.md` defines, and the digest's `departures` carries it.
