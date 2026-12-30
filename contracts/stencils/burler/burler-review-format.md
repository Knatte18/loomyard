<!-- This is the burler review-file format, the one format both halves of a round point at.
     It ships as an embedded default in contracts/stencils/stencils.go.
     It is seeded to the Bolt checkout's `_lym/stencils/burler/`.
     `composeReviewPrompt` and `composeFixPrompt` (internal/burlerengine/prompt.go) read it from there at call time.
     They render it unchanged into each half's instruction directory.
     The reviewer step names its path as the format it writes; the fixer seat names its path as the format it reads.
     It carries no marker, so it names no path of either half.
     It includes loom-fragment-run-limits, the steps a run is refused, which a fix never asks for.
     It includes loom-fragment-external-tools, the fixer's rule for learning how an external tool behaves.
     A `fix` rule points at the `## Editing files` section of `engine/<engine>/edit-directive`,
     which the reviewer and fixer seat templates render. -->

## Review-file format

Write the review file as `---`-delimited YAML frontmatter over unconstrained prose:

```
---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    location: path/to/file.go:42
    summary: one-line description of the defect
    fix: the exact change to make, and where
---
```

Frontmatter rules, all strict:

- The frontmatter's top-level keys are `verdict`, `findings` and `prior` only.
- `verdict` is exactly `APPROVED` or `BLOCKING` — no other spelling.
- `findings` is a list;
  every entry has a non-empty `id`, `severity`, `class`, `location`, `summary`, and `fix`.
- `fix` is the exact change to make and where, written so a fixer that has not seen your work can apply it from the review alone.
- Before you write a `fix`, read in the code each fact it rests on:
  - for an identifier the fix reuses, the package clause of the file the fix edits, and whether the identifier is exported or otherwise visible from that package;
  - for a claim that code only reads, every function on the call chain that code runs, since a write deep in a callee disproves the claim;
  - for test infrastructure the fix names, such as a kit, a recording, a stand-in or a test tier, that it exists in the repository and can run the tests the fix moves onto it;
  - for a fix that narrows when code acts on a state, such as a hook keyed on a field of a record, every writer of that state,
    since a narrowing that rests on a state no writer produces removes behaviour that is reachable,
    and a test row the fix proposes builds only a state such a writer produces;
  - for a fix that puts a file or directory in a new place, every check that refuses a place for it and the `PATTERN` entry that places it,
    since a place such a check refuses fails only once the code runs;
  - for a fix that adds a test, or a call or import to a test or to production code,
    every guard of the repository that limits which package or test tier may hold it, such as a test that scans the source or its imports,
    with that guard's list of allowed places and the `PATTERN` entry behind it,
    since the fixer otherwise meets the refusal only once the test is written and run.
    Place the test or call in a package and tier the guard allows, and name both in the `fix`.
- Never write a `fix` that rests on a fact the code disproves.
  Propose a fix that holds without that fact, and name what is missing in the `fix`;
  when no such fix exists, raise the finding as class `decision`, with a `fix` that offers the two choices: accept the gap, or build what is missing.
  A carried finding keeps its class, and its `fix` names both choices instead.
- A fact the fix rests on that you could not establish is named in the `fix` as unverified, with what you could not read.
- The one exception is a `fix` that carries another reviewer's change you may not reject, such as a kept parent finding's:
  it keeps that change and the finding's class,
  and appends the fact the code disproves, or the fact left unverified, naming the code read.
- A `fix` that moves, widens or drops a test's assertion names as unverified that the test still fails once the code it covers is broken.
- A `fix` names a change to the target and never asks the fixer to message any session or to have one record anything:
  the fixer sends no such message.
  A finding that needs a record the run's parent makes, such as a `No test seam` or `No bug fixed` entry, is raised as class `decision`,
  with a `fix` that names the record and why the target needs it, so the finding reaches the parent.
  A change to the target that the same defect also needs is a separate finding of its own class.
- A `fix` never asks for a figure that only a build of another commit gives, such as a measurement at the merge base:
  the fixer makes no second checkout, and an installed binary is no build of a known commit.
  A finding that needs such a figure is raised as class `decision`,
  with a `fix` that names the figure, the commit it is taken at and why the target needs it, so the finding reaches the run's parent.
- A `fix` never asks for a step `## What a run is refused` below refuses.
  A finding that needs a refused config write is raised as class `decision`,
  with a `fix` that names the setting and its value for the hub orch or the operator to apply from the prime worktree.
- A `fix` never asks for a step that `## Editing files` in your own prompt forbids: the fixer works under the same rules.
  Before you ask for data recorded from a command, find out whether that command, or one it runs, starts a daemon or a server.
  When one does, or when the rule under `## External tools` below covers the data, the `fix` has a test in the repository record it,
  and names that test's package and tier.
  When no test the fixer may run can record it, raise the finding as class `decision`,
  with a `fix` that names the data, the command and why the target needs it, so the finding reaches the run's parent.
- A finding on an aggregate, such as a net count of lines, names in its `fix` the measurable bar that closes it, the count it starts from and the target,
  and the candidates you read and verified to reach it, each by location.
  When the candidates you verified do not reach the bar, the finding is class `decision`,
  with a `fix` that names the reachable figure and offers the two choices: accept it, or keep the bar with what the target must give up to reach it.
- `severity` is exactly one of `BLOCKING`, `MEDIUM`, `LOW`, `NIT`.
- `class` is exactly one of `design`, `scope`, `decision`, `consistency`, lowercase.
  - `design`: the design itself is wrong, or a decision is missing or rests on a false premise.
    The rubric says what `design` means for this target.
  - `scope`: the work missed a call site, file or case.
    A `scope` gap that recurs across rounds is raised once as a `design` finding about the method that keeps missing it, never as one finding per missed item.
  - `decision`: a choice is left open that the author must make.
  - `consistency`: two parts of the artifact disagree, or it departs from its own conventions.
  Class says who decides and when the loop stops, never whether a finding is fixed: every finding of every class is fixed.
- Every `id` is unique within the file.
- A `BLOCKING` verdict requires at least one `BLOCKING`-severity finding.
- Never write `APPROVED` while any finding is `BLOCKING` — a self-contradictory review file must never happen and must never look approved.
- Every value must be valid YAML.
  A value that holds `: ` (a colon followed by a space) must be ONE double-quoted string covering the whole value;
  so must a value that opens with `"`, `'`, a backtick, `[`, `{`, `*`, `&`, `!`, `|`, `>`, `%`, `@` or `#`.
  Inside it, escape each `"` and `\` with a backslash: `fix: "Print the \"creel: warning:\" line"`.
  An unquoted `summary: the refusal prints a creel: warning: line` is INVALID YAML, and the round cannot read the review.
- Never write a quoted fragment followed by unquoted trailing prose.
  `summary: "capital" is misspelled as "captial"` is INVALID YAML (the value ends at the first closing quote, and everything after it breaks the parse).
  Either quote the whole value (`summary: "\"capital\" is misspelled as \"captial\""`) or leave the quote characters out (`summary: capital is misspelled as captial`).
- Omit `findings` entirely when you found nothing.
  Never invent a finding to pad the list.
- In a cluster round, each finding also carries an `origin:` key — `lens:<name>` for a finding kept from a named fork, or `handler` for one you found yourself.
- A finding kept from the parent orch's report carries `origin: parent` and an optional `parent_ids` list naming the report ids it covers, such as `parent_ids: [P1, P3]`.
  No other finding carries `parent_ids`.
- A finding that records a focus entry the round left undriven or marked WARN carries `origin: focus` and the class `decision`.
  The rubric says when a round raises one, and a cluster round's consolidation keeps that origin.
- A finding's `location` opens with the file's path, followed by `:<line>` or `#<symbol>`.
  It names the site the fix changes, which may lie apart from where the defect shows:
  a wrong value that one file prints and another sets is located where it is set.
  When you did not find that site, `location` names where the defect shows,
  and the `fix` key opens with `site not found —` and names what the fixer must find.
  A carried finding keeps the location path the carry rules allow and names a fix site outside it in its `summary` and `fix`.
- `prior` is a list, written only when the review step's prior-rounds section lists prior findings.
  It holds one entry per listed finding, each with its `id`, a `status` and an optional `answer`.
  `status` is exactly one of `resolved`, `open`, `outdated`, `withdrawn`.
  `withdrawn` is for a finding the fixer disputed and you accept.
  An `open` entry for a disputed finding carries an `answer` to the rebuttal.
  A held `decision`-class finding takes `resolved` or `open` only, and `resolved` needs an `answer` quoting the title of a listed added entry.
- `carries` is an optional key of a finding: the `id` of the `open` prior finding it carries forward.
  Every `open` entry is carried by exactly one finding, and a finding with no `carries` is new.
  A carried finding keeps its `class`, keeps or lowers its `severity`, and keeps its location path or moves to a file the changes file lists.
- In an incremental round a new finding is `BLOCKING` and sits on a changed hunk, in a file the changes file lists.
  A card a listed added entry marked as amending the plan names is exempt from the file rule.
- A hardener round's findings are exempt from the incremental round's rule above and from a carried finding's file rule:
  a new finding takes the severity it has and sits where the fault lives, and a carried finding may move to any file.

Below the closing `---`, write prose: exactly one `### [SEVERITY] <title>` block per finding, each carrying `**Location:**` and `**Issue:**` lines.
The change lives in the finding's `fix` key; no prose `**Fix:**` line restates it.
No other heading opens with a severity: the gate refuses forms such as `## [BLOCKING]`, `### BLOCKING:` and `### [HIGH]`.
A `## Rejected` section, if you write one, lists its items as bullets and never as `### [SEVERITY]` headings.

When you departed from a focus directive this round, add a `## Focus departures` section below the frontmatter, after the finding blocks.
Write one entry per departed directive, quoting the directive and giving your reason for departing.
Omit the section when you departed from none.
The section is prose and never a frontmatter key — the frontmatter schema above is unchanged.

## External tools

The fixer works under this rule; a reviewer carries out no step of it.

{{template "loom-fragment-external-tools"}}

{{template "loom-fragment-run-limits"}}
