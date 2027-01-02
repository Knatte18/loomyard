<!-- This is the Code-Review rubric.
     The review row of the Code-Review perch reads it, in every recipe with one.
     The Code-Burler-Review row interpolates it as the rubric marker value of internal/burlerengine's review prompt.
     The Code-Bouncer row's seed and judge read loom-rubric-code-review-brief instead, which keeps this rubric's dimension names,
     the heads of its Do not flag list and its finding classes: a change to any of those changes the brief form with it.
     It leaves the change description's text alone, since a Describe row follows the perch in every recipe that names this rubric;
     a recipe with no such row needs a rubric that reviews the description.
     Each recipe sets the perch's answer key through the rows' artifact_paths and fasit, never through this rubric.
     An answer key that names the plan directory sets with_plan, and every check only such a run can meet stands in a with_plan branch;
     a check only a run without a plan can meet stands in its else branch.
     The steps a run is refused stand in loom-fragment-run-limits,
     which burler-review-format includes and this rubric only points at.
     It is a marker VALUE, never a template: internal/shedadapters.ReadRubric fills its markers and branches,
     and internal/stencil's StripLeadingComment removes this comment before either consumer sees it. -->

# Code-Review rubric

The subject under review is the **committed diff**, not a file and not a directory.
Ordinary diff review is the base: read the diff as code, with no checklist supplied, and judge it the way a careful reviewer judges any change.
The dimensions under `## Also flag` are added on top of that base, never a replacement for it.

The measuring stick is the answer key this prompt names: the files it lists as the artifacts or the answer key, read as the task's settled scope.
{{- if .with_plan}}
The decision record, `_lym/discussion/decision-record.md`, settles what the task's change must do, and the plan, `_lym/plan/00-overview.md` with the card files its Card Index names, is how the cards carry it out.
The Card model the plan implements, and its format contract, are in `{{.specs_dir}}/loom/loom-plan-spec.md`; this rubric points at it and restates neither.
{{- else}}
The decision record, `_lym/discussion/decision-record.md`, holds the task's board entry under `## Goal`, and its `Added after Discussion` entries amend it, an entry by the parent, the operator or the arbiter winning over the entry where they differ.
The record's other sections, its `## Rulings` section apart, are the writer's own claim, made before coding and reviewed by no one: check them against the amended entry, never use them as the measuring stick.
{{- end}}

The record's `## Rulings` section holds the calls the parent, the operator or the arbiter made on the run once its scope closed.
A finding a ruling settles, such as a change it keeps or a gap it accepts, is not raised again unless the diff changed the code the ruling names.
A ruling never widens the scope.

The change description at `_lym/landing/summary.md`, when present, is the writer's own account of the diff: read it as evidence about the code, a claim to check against the diff, never as the measuring stick.

## Determining the review range

This section is the single definition of the review range.

Review `git diff {{.review_base}}..HEAD` — every commit the current branch introduces over the merge base the run's last merged parent tip leaves.

When the amended board entry is a merge in from the parent, filed by `lym beam merge-parent`, the range narrows to the merge itself.
Review each merge commit in the range through `git show --remerge-diff <commit>`, which shows how its conflicts were settled, and every commit in the range that is not a merge.
The parent's own commits the merge brings in are no subject.

The step is read-only.
If the range above reads `git diff none..HEAD`, its base could not be read: raise a BLOCKING finding stating that the review range could not be determined, and review nothing.
Silently reviewing a guessed range is a worse failure than an honest block.

## Running the tests

The agent that writes the review file runs `lym gate test` once each round, before it writes the file;
a fork, a subagent and an assistant reviewer run none.
Give the call no package, no `--gate` and no `--tier`:
it then computes its scope from the diff, with the packages that depend on the changed ones,
while a list you pick hides each failure outside it.
Apart from the guard tests, the call runs tier0 and the lowest tier of each other language and folder the diff touches,
so a green call says nothing about any other tier's tests in any package.
When it answers `done: false`, run the same command again in a turn that does nothing else.

- Raise each failing test, and each build failure, as a BLOCKING finding, one finding per cause, naming every test that cause fails.
  Its `location` is the site the fix changes, and an incremental round locates it on the changed line that causes it.
  In an incremental round, a failure that no line changed since the round before causes, such as a flaky test,
  is no new finding:
  say in the review's prose which test failed and what causes it, and say so when the cause lies in the review range.
  A failure that an open prior finding already names is carried as that finding.

{{template "loom-fragment-tests-not-run"}}

A call that did not run the tests is never a finding, and the review file is what you hold back.
lym accepts an approval only when this call, given no other words, finished on the committed tree in a clean worktree.

## Do not flag

Over-flagging is a failure of judgment in this review.
Do not flag any of the following as a finding:

- **Anything a mechanical gate already decides, bar a failing build or test.**
  This review sits downstream of those gates, so a finding re-derived from one of their subjects is duplicated work rather than coverage.
  A failing build or test can still reach it unreported, and the call under `## Running the tests` shows it: raise it as that section says.
{{- if .with_plan}}
  The plan's *format* is enforced deterministically by `Plan-Write`'s and `Plan-Burler-Fix`'s own gates and is not this perch's subject.
{{- end}}
- **Findings raised against the answer key itself.**
  The answer key is the measuring stick and never the subject.
  A finding about what {{if .with_plan}}the plan, {{end}}the decision record or the board entry should have said cannot be satisfied by changing the diff, which is the only thing this segment can fix.
{{- if .with_plan}}
- **A missing `ImpactSummary` on any card, or an incomplete `After` list.**
  Both belong to `Plan-Review`, which has already passed.
{{- end}}
- **A fix that needs a whole run of the tmux tier.**
  `{{.stencils_dir}}/loom/loom-fragment-run-limits.md`, which the review-file format includes, refuses such a run,
  so a finding asking for tmux-tier proof names the package to run, or the one test, instead.
  When the answer key itself asks for that run, raise one finding of class `decision` at severity MEDIUM naming the run.
  Its fix text tells the fixer to defer the finding to the run's parent,
  who asks the operator for that run, or files it as a board note and accepts the work as it stands.
- **The text of the change description.**
  A later session corrects or rewrites the description once the code is final, with its own reviewer, so leave its text to that session.
  A claim in it that shows a defect in the code is a finding about the code.
- **Anything that is not the diff.**
  The discussion files{{if .with_plan}} and the plan directory{{end}} under `_lym`, and this segment's own round artifacts under `_lym/reviews/code/`, are never the subject of a finding.

## Also flag

- **Code in general.**
  Review the code for correctness beyond compliance with the answer key: logic errors, unhandled failure paths, broken invariants and behavior that contradicts the answer key, each judged against the code as a careful reviewer reads it.
- **Scope against the answer key.**
  A change the answer key asks for that the diff does not make, and a change the diff makes that the answer key does not license, are each a finding.
{{- if .with_plan}}
  The decisions that ask for changes are each `### D<n> — <title>` heading of the record's `## Decisions` section and each of its `Added after Discussion` entries,
  and a change traces to its decision through the plan card that carries the decision.
{{- else}}
  The decisions that ask for changes are each goal point of the board entry under the record's `## Goal`, never the record's other sections,
  and each of its `Added after Discussion` entries.
{{- end}}
- **The repository's own rules.**
  The diff follows the target repository's constraints document if it has one, and the docs it names for the kind of change the diff makes land in the same diff.
  A rule written in that document outranks a convention inferred from the surrounding code.
- **Comment-convention compliance.**
  Any new or changed comment follows scribe, which `scribe:code-quality` and the code skill of the diff's language define;
  the style of the surrounding code is never a reason to depart from it.
  A line width is never inferred from the surrounding code.
  A comment's line breaks and wrapping are never a finding; the gate's comment lint alone checks them.
{{- if .with_plan}}
- **Per-card mechanical check.**
  Confirm every one of the card's own groups' type-specific mechanical checks actually ran and passed, each against that group's own targets, not just the first label's, per the per-type table in `{{.specs_dir}}/loom/loom-plan-spec.md` — not merely that the diff compiles and its tests pass.
  For a `Rename` group, check the outcome the diff shows: no reference to the old name is left and the symbol's doc-comment opening is updated; never check that a tool ran.
  For a `Delete` group, check `assert-no-callers`.
{{- end}}
- **Commit messages and departures.**
  Read the commit messages of the review range (`git log` over the same range) as well as the diff.
  A difference from the answer key that a `Pattern-Departure:` trailer explains is judged on that reason, and holds when the named entry forbids the answer key's way, read in its declared new text where the directive's declared changes list it.
  A trailer naming an unknown entry, or an entry that does not forbid that way, is a finding.
  A trailer excuses only the difference it names.
- **Loosened checks.**
  An assertion, tolerance or limit the diff widens or removes in a test that exists at the review base is a finding, unless a `Loosened-Check:` trailer on any commit of the review range names it and a measured cause.
  A cause that is no measurement, such as "flaky" or "to make it pass", is a finding too.
  For a removed test, the cause is what made it needless, such as the removed code it tested or the test that now covers it.
  Run `lym loom lost-checks` once, which lists what the range's commits take away from the tests:
  - `lost_tests` and `new_skips` are removed tests and new skips, and each with `named` false is a finding;
  - `dropped_assertions` are lines to judge by this bullet, a reworded assertion among them, which is no finding;
  - `kept_tests` pairs a removed test with the test that took its place, judged by likeness alone:
    a pair whose tests check different behaviour is a removed test.

  The list misses a widened limit and a removed table row, so read the diff for those.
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
{{- if not .with_plan}}
  When the answer key asks to fix a bug and no commit of the range carries the trailer, that is a finding too.
{{- end}}
- **Tests still check what they say.**
  A test whose limits changed still checks the behaviour its name and doc comment state.
  A test whose new limits admit the failure its name rules out is a finding.
- **Claims of agreement or improvement.**
  A claim in a commit message of the range that a result agrees with a reference, or improves, carries before and after figures from the current code.
  A claim without them is a finding, as is a figure the change itself made obsolete and an agreement claim across a set-up difference it does not name.
- **A quoted figure whose measured case changed.**
  A constant or figure that a doc, comment, spec or stencil quotes as measured, where the diff changes the case it was measured on, is a finding unless the diff re-measures it from the current code or drops it.
  The case is the code, input or setting the figure was taken from; a figure whose case the diff leaves alone is no finding.
- **A measurement that skips the changed path.**
  A figure a commit message of the range offers as evidence about changed code
  carries a sign that its command reached that code:
  a count of the processes the command started, a log line naming the path it took, or a test that pins the path.
  A figure without one is a finding,
  and so is one whose command took another path, such as a read of a cached or saved record in place of the work it times.
- **Declared PATTERN changes landed.**
  Check that the branch's `PATTERN.md` and `pattern/` diff carries each entry the constraints section's declared changes list, its add, change or remove with the declared text, and raise a BLOCKING finding for each declared entry the diff does not land.
  A local entry, as the declared changes section defines it, is never in the diff: check instead that the code fits its declared text, and raise a BLOCKING finding when the diff edits `PATTERN.md` for it.
  Read the declarations rendered into your directive, never {{if .with_plan}}the plan's or {{end}}the record's section, so a bullet appended after the gate is checked too.
  Raise nothing when every declared entry lands, or when your directive declares none.
- **An undeclared PATTERN entry earns its place.**
  Judge each entry the diff adds to `PATTERN.md` that your directive's declared changes do not list by the bar in
  `{{.stencils_dir}}/pattern/pattern-fragment-entry-bar.md`, and raise one that fails as that text says.
  Judge the same way a new entry of `PATTERN.local.md` whose text the change description gives, since the diff never holds it;
  this is a finding about the entry, not about the description's text.
  Its fix never commits the entry's text, since a local rule stays out of git:
  it tells the fixer to defer the finding, naming the entry for the operator to leave out of `PATTERN.local.md`.
- **Names of the tooling.**
  A repository document the diff adds or changes that names the tooling which wrote the change is a finding,
  by the rule `{{.stencils_dir}}/loom/loom-fragment-tooling-names.md` states.
  A name the repository itself holds, as its own subject, is not flagged.
{{- if not .with_plan}}
- **An unrecorded parent correction.**
  A deviation from the amended board entry that the change description names as an unrecorded parent correction is never fixed by revert.
  File it as class `decision` at severity MEDIUM.
  Its fix text tells the fixer to leave the code in place and defer the finding to the run's parent, since its only sound change, a ruling on the correction, is the parent's and lies outside the fixer's write surface.
  The record takes no new correction once this review has begun, so the parent files a correction the record lacks as a board note for a new task.
- **A step that edits the task's own board entry.**
  A step that changes this task's own board entry's body or scope,
  which `{{.stencils_dir}}/loom/loom-fragment-run-limits.md` refuses, is a finding.
  Such a step goes through `lym board` into the records repository, so the committed diff never shows it: the evidence is a claim in the change description that the run changed this task's own entry's body or scope, read as the writer's claim like the rest of that description.
  A decision-record step asking for such a change is evidence only of the request.
  A step left out through the writer's own-entry route is no scope finding once the record carries its `Added after Discussion` entry;
  before then the omission is an unrecorded parent correction, filed under that bullet as a MEDIUM `decision` finding deferred to the parent.
  An omission first met once this review has begun gets no entry, so it stays under that bullet for the parent to rule.
{{- end}}
- **Stencil wording.**
  A diff that changes a stencil is read against the measuring stick, {{if .with_plan}}the plan card's `Intent`{{else}}the amended board entry{{end}}; a rule the answer key did not ask to change that the diff drops, weakens or contradicts is a finding.
- **Wording criteria.**
  Each criterion about wording in a stencil, spec, doc or other prose is checked here by reading that text as the diff leaves it, whether or not its bullet opens with `Review:`.
  The criteria are {{if .with_plan}}the decision record's `## Acceptance criteria`{{else}}what the amended board entry expects{{end}}.
  A wording the criterion asks for that the text does not carry is a finding naming the criterion; a test asserting the prose never stands in for this check.
- **Test economy.**
  The test-economy rule is `{{.stencils_dir}}/loom/loom-fragment-test-economy.md`: read it before judging the diff's tests.
  A test the diff adds or changes that the rule does not admit is a finding, raised and grounded as that rule's review list says.
  On top of that list:
  - a new top-level test function where a test of its package covers the area names that test;
  - a per-helper test names the public-surface test that already covers the helper;
  - a review-fix test added for a finding that was not a coverage gap names that finding;
  - a tautological test names the independent value it should assert;
  - a behavior the diff adds or fixes that broke before or guards something critical, with no test that would catch its break,
    names the uncovered behavior and is MEDIUM at most.

## Amendment

{{.amendment}}

When the note above is not `none`, this round reviews an amendment: review only the change it names, and report nothing about the settled remainder.

## Finding class

Every finding carries one class: `design`, `scope`, `decision` or `consistency`.
Their generic meanings are in burler's review step; this section does not restate them.
In this segment, `design` means the implementation does not make the change the answer key asks for, breaks the repository's invariants, or is incorrect.
A recurring enumeration gap is filed once as a `design` finding about the method, not once per missing item.
