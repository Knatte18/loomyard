<!-- This is the Code-Review rubric.
     The review row of the Code-Review perch reads it, in every recipe with one.
     The Code-Burler-Review row interpolates it as the rubric marker value of internal/burlerengine's review prompt.
     The Code-Bouncer row's seed and judge read loom-rubric-code-review-brief instead, which keeps this rubric's dimension names,
     the heads of its Do not flag list and its finding classes: a change to any of those changes the brief form with it.
     Each recipe sets the perch's answer key through the rows' artifact_paths and fasit, never through this rubric.
     It is a marker VALUE, never a template: it carries no top-level stencil markers,
     and internal/stencil's StripLeadingComment removes this comment before either consumer sees it. -->

# Code-Review rubric

The subject under review is the **committed diff**, not a file and not a directory.
Ordinary diff review is the base: read the diff as code, with no checklist supplied, and judge it the way a careful reviewer judges any change.
The dimensions under `## Also flag` are added on top of that base, never a replacement for it.

The measuring stick is the answer key this prompt names: the files it lists as the artifacts or the answer key, read as the task's settled scope.
The answer key takes one of two forms, and the sections below that apply to only one of them say so:

- **A plan.**
  The decision record, `_lym/discussion/decision-record.md`, settles what the task's change must do, and the plan, `_lym/plan/00-overview.md` with the card files its Card Index names, is how the cards carry it out.
  The Card model the plan implements, and its format contract, are in `{{.specs_dir}}/loom/loom-plan-spec.md`; this rubric points at it and restates neither.
- **A decision record alone.**
  The decision record, `_lym/discussion/decision-record.md`, holds the task's board entry under `## Goal`, and its `Added after Discussion` entries amend it, an entry by the parent, the operator or the arbiter winning over the entry where they differ.
  The record's other sections, its `## Rulings` section apart, are the writer's own claim, made before coding and reviewed by no one: check them against the amended entry, never use them as the measuring stick.

In either form the record's `## Rulings` section holds the calls the parent, the operator or the arbiter made on the run once its scope closed.
A finding a ruling settles, such as a change it keeps or a gap it accepts, is not raised again unless the diff changed the code the ruling names.
A ruling never widens the scope.

The change description at `_lym/landing/summary.md`, when present, is the writer's own account of the diff: read it as a claim to check against the diff, never as the measuring stick.

`Code-Review` is the LLM producer, not the mechanical one — over-flagging is a judgment failure mode a mechanical producer, which has only checks and never judgment, cannot exhibit.
This perch sits downstream of mechanical gates, among them the verify gate that ran on this tree, so a finding re-derived from one of their subjects is duplicated work rather than coverage.

## Determining the review range

This section is the single definition of the review range;
nothing else states it.

Review `git diff {{.review_base}}..HEAD` — every commit the current branch introduces over the merge base the run's last merged parent tip leaves.
Nothing else widens the range.

When the amended board entry is a merge in from the parent, filed by `lym beam merge-parent`, the range narrows to the merge itself.
Review each merge commit in the range through `git show --remerge-diff <commit>`, which shows how its conflicts were settled, and every commit in the range that is not a merge.
The parent's own commits the merge brings in are no subject.

The step is read-only.
If the range above reads `git diff none..HEAD`, its base could not be read: raise a BLOCKING finding stating that the review range could not be determined, and review nothing.
Silently reviewing a guessed range is a worse failure than an honest block.

## Do not flag

Do not flag any of the following as a finding:

- **Anything a mechanical gate already decides.**
  A failing build or test is the verify gate's to report.
  With a plan, the plan's *format* is enforced deterministically by `Plan-Write`'s and `Plan-Burler-Fix`'s own gates and is not this perch's subject.
- **Findings raised against the answer key itself.**
  The answer key is the measuring stick and never the subject.
  A finding about what the plan, the decision record or the board entry should have said cannot be satisfied by changing the diff, which is the only thing this segment can fix.
- **A missing `ImpactSummary` on any card, or an incomplete `DependsOn`/`Produces` list.**
  Both belong to `Plan-Review`, which has already passed.
- **A fix that needs a whole run of the tmux tier.**
  On a hub under the `go` scoper, `lym gate test` refuses a run agent's `--tier` or `--upto` call of the tier that holds the tmux tests when it names no package, on the farm too.
  A finding asking for tmux-tier proof names the package to run, or the one test, instead.
  When the answer key itself asks for that run, raise one finding of class `decision` at severity MEDIUM naming the run.
  Its fix text tells the fixer to defer the finding to the run's parent,
  who asks the operator for that run, or files it as a board note and accepts the work as it stands.
- **Anything that is not the diff.**
  The discussion files and the plan directory under `_lym`, and this segment's own round artifacts under `_lym/reviews/code/`, are never the subject of a finding.

## Also flag

- **Code in general.**
  Review the code for correctness beyond compliance with the answer key: logic errors, unhandled failure paths, broken invariants and behavior that contradicts the answer key, each judged against the code as a careful reviewer reads it.
- **Scope against the answer key.**
  A change the answer key asks for that the diff does not make, and a change the diff makes that the answer key does not license, are each a finding.
- **The repository's own rules.**
  The diff follows the target repository's constraints document if it has one, and the docs it names for the kind of change the diff makes land in the same diff.
  A rule written in that document outranks a convention inferred from the surrounding code.
- **Comment-convention compliance.**
  Any new or changed doc comment follows the target repository's own conventions — its own constraints document if it has one, and the conventions the surrounding code already follows.
  A line width is never inferred from the surrounding code.
  A comment's line breaks and wrapping are never a finding; the gate's comment lint alone checks them.
  This rubric checks compliance with the target repository's own standard, not loomyard's.
- **Per-card mechanical check, with a plan.**
  Confirm every one of the card's own groups' type-specific mechanical checks actually ran and passed, each against that group's own targets, not just the first label's, per the per-type table in `{{.specs_dir}}/loom/loom-plan-spec.md` — not merely that the diff compiles and its tests pass.
  For a `Rename` group, check the outcome the diff shows: no reference to the old name is left and the symbol's doc-comment opening is updated; never check that a tool ran.
  For a `Delete` group, check `assert-no-callers`.
- **Commit messages and departures.**
  Read the commit messages of the review range (`git log` over the same range) as well as the diff.
  A difference from the answer key that a `Pattern-Departure:` trailer explains is judged on that reason, and holds when the named entry forbids the answer key's way, read in its declared new text where the directive's declared changes list it.
  A trailer naming an unknown entry, or an entry that does not forbid that way, is a finding.
  A trailer excuses only the difference it names.
- **Loosened checks.**
  An assertion, tolerance or limit the diff widens or removes in a test that exists at the review base is a finding, unless a `Loosened-Check:` trailer on any commit of the review range names it and a measured cause.
  A cause that is no measurement, such as "flaky" or "to make it pass", is a finding too.
  A removed assertion that another test still holds, on the same behaviour and no looser, is not removed:
  a test the diff renames or splits the old test into, in the same file, or a test in another file.
  The fix text of such a finding asks only for evidence the fixer can reach from the branch:
  a figure the range's commits, the change description or a repository file already holds,
  a measurement the fixer can take on the branch's own tree, a revert of the loosening,
  or the dropped check moved into a test.
  It never asks for a figure that only a run of the review base could give,
  such as the time of a test or case the diff removes.
  A gate log holds a test's time only from a run that ran that test, and the fixer runs no tree but the branch's.
  When the answer key asks for the removal and no reachable figure names its cause,
  file the finding as class `decision` at severity MEDIUM.
  Its fix text tells the fixer to leave the removal in place and defer the finding to the run's parent.
- **Root cause of a bug fix.**
  A `Root-Cause:` trailer on a commit of the review range names the defect the diff's fix removes.
  A trailer that names a symptom, or a defect the diff does not touch, is a finding.
  When the answer key is a decision record alone, asks to fix a bug, and no commit of the range carries the trailer, that is a finding too.
- **Tests still check what they say.**
  A test whose limits changed still checks the behaviour its name and doc comment state.
  A test whose new limits admit the failure its name rules out is a finding.
- **Claims of agreement or improvement.**
  A claim in the change description or in a commit message of the range that a result agrees with a reference, or improves, carries before and after figures from the current code.
  A claim without them is a finding, as is a figure the change itself made obsolete and an agreement claim across a set-up difference it does not name.
- **A quoted figure whose measured case changed.**
  A constant or figure that a doc, comment, spec or stencil quotes as measured, where the diff changes the case it was measured on, is a finding unless the diff re-measures it from the current code or drops it.
  The case is the code, input or setting the figure was taken from; a figure whose case the diff leaves alone is no finding.
- **A measurement that skips the changed path.**
  A figure the change description or a commit message of the range offers as evidence about changed code
  carries a sign that its command reached that code:
  a count of the processes the command started, a log line naming the path it took, or a test that pins the path.
  A figure without one is a finding,
  and so is one whose command took another path, such as a read of a cached or saved record in place of the work it times.
- **Declared PATTERN changes landed.**
  Check that the branch's `PATTERN.md` and `pattern/` diff carries each entry the constraints section's declared changes list, its add, change or remove with the declared text, and raise a BLOCKING finding for each declared entry the diff does not land.
  Read the declarations rendered into your directive, never the plan's or the record's section, so a bullet appended after the gate is checked too.
  Raise nothing when every declared entry lands, or when your directive declares none.
- **The change description.**
  A claim in `_lym/landing/summary.md` that the diff does not bear out is a finding.
  A `fix` key that edits the change description proposes text in the format `{{.specs_dir}}/loom/loom-final-summary-spec.md` defines, which `lym loom validate-description` checks:
  in its `## Merge danger` section, the `**Door:**` line holds `one-way` or `two-way` alone and the `**Blast radius:**` line one word alone, never prose or a list.
- **Names of the tooling.**
  A repository document the diff adds or changes, or the change description, that names the tooling which wrote the change is a finding: LoomYard or lym, the board or a board entry, the Sketch or the decision record, another task, a gate or a tier of that tooling, or what the parent recorded.
  A name the repository itself holds, as its own subject, is not flagged.
- **Merge danger.**
  Check the door the change description's `## Merge danger` section calls against the diff;
  a `two-way` call earns the most suspicion.
  A `two-way` call is a finding when the diff changes a record or board format another binary reads,
  changes what a config setting means, deletes data, or pushes anything outward; the finding names that change.
  A blast radius that names less than the diff can break is a finding too;
  its `fix` key proposes the one word that covers what the diff can break, since the line holds one word only.
- **An unrecorded parent correction, with a decision record alone.**
  A deviation from the amended board entry that the change description names as an unrecorded parent correction is never fixed by revert.
  File it as class `decision` at severity MEDIUM.
  Its fix text tells the fixer to leave the code in place and defer the finding to the run's parent, since its only sound change, a ruling on the correction, is the parent's and lies outside the fixer's write surface.
  The record takes no new correction once this review has begun, so the parent files a correction the record lacks as a board note for a new task.
- **A step that edits the task's own board entry, with a decision record alone.**
  A step that changes this task's own board entry's body or scope is a finding, because the run's board lock refuses such a change.
  A step writing another entry, the entry's status or its `run_settings`, or changing board-module code is not flagged by this bullet.
  Such a step goes through `lym board` into the records repository, so the committed diff never shows it: the evidence is a claim in the change description that the run changed this task's own entry's body or scope, read as the writer's claim like the rest of that description.
  A decision-record step asking for such a change is evidence only of the request.
  A step left out through the writer's own-entry route is no scope finding once the record carries its `Added after Discussion` entry;
  before then the omission is an unrecorded parent correction, filed under that bullet as a MEDIUM `decision` finding deferred to the parent.
  An omission first met once this review has begun gets no entry, so it stays under that bullet for the parent to rule.
- **Stencil wording.**
  A diff that changes a stencil is read against the measuring stick, the plan card's `Intent` with a plan and the amended board entry with a decision record alone; a rule the answer key did not ask to change that the diff drops, weakens or contradicts is a finding.
- **Wording criteria.**
  Each criterion about wording in a stencil, spec, doc or other prose is checked here by reading that text as the diff leaves it, whether or not its bullet opens with `Review:`.
  With a plan, the criteria are the decision record's `## Acceptance criteria`; with a decision record alone, they are what the amended board entry expects.
  A wording the criterion asks for that the text does not carry is a finding naming the criterion; a test asserting the prose never stands in for this check.
- **Test economy.**
  The repository keeps few broad tests, never one test per case.
  A case gets a test of its own only when it broke before or guards something critical:
  a break that lands wrong code, loses data, or corrupts a record or run state.
  Each of these is a finding, and each names what grounds it:
  - a new test that duplicates an existing test's coverage, naming the covering test;
  - a per-helper test the public surface's test already covers, naming that public-surface test;
  - a review-fix test added for a finding that was not a coverage gap, naming that finding;
  - a new assertion on the static prose of a stencil, spec, doc or other text, naming the assertion;
  - a tautological test, whose expected value is computed the way the code computes it,
    by calling the code under test, a helper it shares or the same formula,
    naming the test and the independent value it should assert, from a literal, a worked example or the spec;
  - narrow tests the diff adds or changes that one broad test could hold,
    naming the tests and the broad test to merge them into, or the test that already catches what one to drop pins;
  - a behavior the diff adds or fixes that broke before or guards something critical, with no test that would catch its break,
    naming the uncovered behavior; the static prose of a stencil, spec, doc or other text is exempt;
    such a finding is MEDIUM at most, never BLOCKING.

  A missing test for any other single case, branch, refusal or key is no finding, so it is never BLOCKING.
  A redundancy finding is raised only by naming the existing test that covers the behavior, so it cannot block on a vague suspicion.

## Amendment

{{.amendment}}

When the note above is not `none`, this round reviews an amendment: review only the change it names, and report nothing about the settled remainder.

## Review input

{{.review_input}}

When the note above is not `none`, this generation reviews the whole range, and each file it lists is a review input written after this perch last settled.
Read each such file as an input besides the diff.
When the amendment note names a review input, that file is a report written after this perch last settled: the merge fixer's report of the latest Parent-Align.
Read it as an input besides the diff: judge from it whether the alignment it reports, and the parent changes it names, keep the code consistent with the answer key.
A finding about an input file itself is never raised; each finding is about the code.

## Finding class

Every finding carries one class: `design`, `scope`, `decision` or `consistency`.
Their generic meanings are in burler's review step; this section does not restate them.
In this segment, `design` means the implementation does not make the change the answer key asks for, breaks the repository's invariants, or is incorrect.
A recurring enumeration gap is filed once as a `design` finding about the method, not once per missing item.
Class never changes whether a finding is fixed.
