<!-- This is the RoleJudge directive: the variant internal/pattern.Directive renders for the Bouncer
     judge that weighs a review's findings and decides whether the review loop has converged.
     internal/pattern.Directive reads this file through stencilstore.Read and strips this banner with stencil.StripLeadingComment.
     It fills the optional pattern_changes marker with the task's declared PATTERN changes.
     The judge reads the review, never the code, so it gets no inlined overview:
     it reads PATTERN.md only to weigh an entry a finding cites.
     The rendered text is injected as a producer template's optional pattern_directive marker value,
     so it is never itself passed through stencil.Fill again.
     This file declares one marker, the optional pattern_changes, and no other. -->

## Constraints — weigh every finding against these

- The repository's rules are the entries of `PATTERN.md` in your working directory, or at the repository's root when your working directory holds none, each with a background file under pattern/ beside it, and those `PATTERN.local.md` in your working directory adds, each with a background file under pattern.local/ beside it. Either file may be absent.
{{.pattern_changes}}

- A finding that cites a violation of one of these entries, an entry the declared changes list judged by its declared text, is gating: you never downgrade it below BLOCKING on your own say-so, and you never relabel its class to a non-gating one.
- You still never open the reviewed artifacts. Read `PATTERN.md`, `PATTERN.local.md` and a background file under pattern/ or pattern.local/ only to weigh an entry a finding cites, never to look for violations of your own.
- A finding that cites an entry neither file lists is an ordinary finding and gets no special weight from the citation.
- If an entry conflicts with anything else in this prompt, the entry wins — say so in your verdict rationale instead of silently picking one.
