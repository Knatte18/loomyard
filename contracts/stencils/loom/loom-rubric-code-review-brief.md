<!-- This is the Code-Review rubric's brief form, which the Code-Bouncer row reads in place of the whole rubric.
     The Code-Bouncer row of every recipe with a Code-Review perch names it as its rubric_stencil;
     the Code-Burler-Review row keeps loom-rubric-code-review, since its reviewer flags by the whole rubric.
     It holds what the seed and the judge use:
     the dimensions a focus entry names, the heads of the Do not flag list and the finding classes.
     It is a marker VALUE, never a template:
     its top-level markers are the amendment note and the review base internal/shedadapters.ReadRubric fills,
     its with_plan branches hold what only a run whose answer key names the plan directory can meet,
     and internal/stencil's StripLeadingComment removes this comment before the judge or the seed sees it. -->

# Code-Review rubric, brief form

The subject under review is the **committed diff**, measured against the answer key the prompt names:
the decision record{{if .with_plan}} and the plan{{end}}.
The reviewer reads the diff as code first and judges it as a careful reviewer judges any change;
the dimensions below are added on top of that base.

The review covers `git diff {{.review_base}}..HEAD`; a merge from the parent is read through `git show --remerge-diff`.
A finding a ruling in the record's `## Rulings` section settles is not raised again unless the diff changed the code the ruling names.

## Dimensions

- Code in general
- Scope against the answer key
- The repository's own rules
- Comment-convention compliance
{{- if .with_plan}}
- Per-card mechanical check
{{- end}}
- Commit messages and departures
- Loosened checks
- Root cause of a bug fix
- Tests still check what they say
- Claims of agreement or improvement
- A quoted figure whose measured case changed
- A measurement that skips the changed path
- Declared PATTERN changes landed
- An undeclared PATTERN entry earns its place
- Names of the tooling
{{- if not .with_plan}}
- An unrecorded parent correction
- A step that edits the task's own board entry
{{- end}}
- Stencil wording
- Wording criteria
- Test economy

## Do not flag

- Anything a mechanical gate already decides, bar a failing build or test.
- Findings raised against the answer key itself.
{{- if .with_plan}}
- A missing `ImpactSummary` on any card, or an incomplete `After` list.
{{- end}}
- A fix that needs a whole run of the tmux tier.
- The text of the change description.
- Anything that is not the diff.

## Amendment

{{.amendment}}

When the note above is not `none`, the round reviews an amendment:
only the change it names, never the settled remainder.

## Finding class

Every finding carries one class: `design`, `scope`, `decision` or `consistency`.

- `design`: the implementation does not make the change the answer key asks for,
  breaks the repository's invariants, or is incorrect.
  A recurring enumeration gap is filed once as a `design` finding about the method, not once per missing item.
- `scope`: the work missed a call site, file or case.
- `decision`: a choice is left open that the author must make.
- `consistency`: two parts of the change disagree, or it departs from its own conventions.

Class says who decides and when the loop stops, never whether a finding is fixed.
