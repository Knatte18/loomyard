# Final-summary spec — the producer-agnostic final-summary artifact

> **Status: Contract — pinned.** This doc pins the final-summary artifact's read contract: what any last-content-producing step writes, and what any consumer may rely on.
> Durable reference doc — kept, not deleted on landing.

## What it is

The final-summary artifact is the prose final-summary a run's last content-producing step writes: a first non-blank line `# <title>`, then free-form prose describing the change.
That step is the `Describe` row of the tapestry, darn and sampler recipes, or the darn writer when the darn review is off.
It writes `_lym/landing/summary.md`.
Its body is a change description, what the change does and why for a PR reviewer, rather than a run narrative.
The contract names no producer, so any last-content-producing step can satisfy it.
`lym loom description-rules` prints this spec, the one text of the format and content rules every writer and reviewer of a change description follows.

## Format and validation

The format is fail-loud and minimally validated.
Each of the following is checked, and each violation is its own distinct error:

- the file must be readable;
- its content must not be whitespace-only;
- its first non-blank line must be a `# ` heading;
- the title after that `# ` prefix must be non-empty.

`lym loom validate-description` and every gate that checks a change description also require a title of at most 72 characters
and a non-empty body, and refuse a `Co-Authored-By` line.
`PR-Review` and `Finalize` do not check these three.

Everything after the heading line is the body, carried verbatim.

## Content

Every writer of a change description follows these rules, and its reviewers check the text against them.

- **The reader** knows the codebase but has not seen the work that produced the change.
  The description describes the diff as it stands now.
- **The title** is the pull request's title.
- **The body** covers what changes for the user or the code, and why;
  one `Closes #N` line per issue the change resolves;
  the design decisions a reviewer needs to know;
  anything to check or run by hand that was not run;
  and last, the `## Merge danger` section below, its door and blast radius called from the diff as it stands now.
- **The way there** is never described: no batches, cards, forks, verify gates, glyph deviations or review rounds.
  Naming a module the change touches is fine.
- **The tooling's names.**
  The reader knows nothing of the tooling that wrote the change.
  The description names nothing of it that the repository itself does not hold:
  not LoomYard or lym, the board or a board entry, the task, the Sketch or the decision record, the parent or an orch, the scoper, a gate, a tier or a perch.
  It never points at the scope by its numbering, as "item 3 of the task" does, and never reports what the parent recorded or ruled:
  it states the requirement or the decision itself.
  `## Forbidden terms` below names the check that refuses a line holding such a term.
- **Figures.**
  A claim that a result agrees with a reference, or that the change improves one,
  carries before and after figures from the current code, taken from the change's commits or its regression check.
  A claim with none is left out.
- **Credits.** No `Co-Authored-By` line and no credit lines: the landing appends the credit block.

### A beam's description

A beam's description is the title and body of the beam's pull request, rewritten as its members land.
It follows the rules above, with these in place of the body's list:

- It states the end result, what the beam ended up with, never the way there,
  and never lists the decisions made along the way, from the project record or elsewhere.
- It lists every member pull request by its number, so a reader can follow each step to the result on its own.
- Its `## Merge danger` section is called for the beam's whole landing.

## Merge danger

A change description's body holds a `## Merge danger` section.
It tells the reviewer, before the merge, what a mistake would cost:

```markdown
## Merge danger

**Door:** two-way
**Blast radius:** stencils
```

- **Door** is `one-way` when a revert of the landing commit does not undo the change's effect, and `two-way` otherwise.
  The door is one-way for a record or board format another binary reads,
  a config reinterpretation `hubreconcile` applies, data the change deletes,
  and anything pushed outward, such as a release, a message or a remote branch.
- **Blast radius** is one word naming what breaks if the change is wrong, such as a module, a role or `board`.

The section runs to the next heading of level one or two.
Either line may stand as a list item, and its value may be in backticks.
Lines inside a fenced code block are not read: a fenced example is neither the section nor a heading that ends it.
`lym loom validate-description` and every gate that checks a change description refuse one without the section,
a door other than those two words, and a blast radius other than one word.
`PR-Review` and `Finalize` do not check it: they carry the body as it stands.

## Forbidden terms

The same checks refuse each line of the artifact that a `landing.describe_forbidden_terms` pattern matches, naming the line's number and the matched text.
The patterns name the tooling that wrote the change, which a reader of the repository never sees.
The credit block, the regression check and the rulings are appended after the artifact, so the check never reads them.
A hub whose repository owns those names sets the key to `[]`.
Neither `PR-Review` nor `Finalize` runs this check.

## Sole declarer, sole parser

`internal/summaryparser` is the sole declarer of the artifact's filename and the sole parser of its format.
It takes a told path, which a caller resolves from the containing directory and hands in, or content the caller read elsewhere, such as from an archived revision.
It declares no location of its own.

The contract names no location:
the artifact's directory belongs to whichever producer writes it, and the consumer is handed the path, never a directory it derives itself.

## Consumers

The artifact's consumers are both in `internal/landingshed`:

- **`PR-Review`** uses the parsed title and body as the title and body of the pull request it opens and keeps in step.
- **`Finalize`** uses `LandingMessage` as the landing merge commit's message.
  It opens the pull request itself, from the same title and body, when the landing merges one at once with no review.
  `LandingMessage` is the title, a blank line, the body with its leading whitespace trimmed, then, after a blank line, the credit block.
  Go composes the credit block from the `landing.credit_*` keys and the engines that ran a session in the task.
  The pull request's body carries the same body and credit block.

Both consumers append the task's regression check, when the task has one, after the body and before the credit block.
It is a `## Regression check` section that `internal/driftengine` renders from the task's Drift records.
The artifact never holds that section itself,
so it reaches the pull request and the landing commit whichever producer wrote the artifact last.
After the regression check both consumers append the run's rulings, when it received any:
a `## Rulings` section listing each ruling block of the decision record's `## Rulings` section, which `internal/loomcli` renders.
The landing so keeps every ruling the run received.
`Finalize` also appends, after those sections, two of its own to its landing commit and its GitHub merge.
`## Fixes made while landing` lists what its merge fixer changed and why, from the fixer's reports,
since the fixer runs after the artifact is written; it is absent when the reports name no fix.
`## Flaky test failures` lists each failure of its landing gate that passed when run once more on the same head, and it is absent when there was none.

A title or body that holds a secret of a known form is never sent to GitHub,
so `PR-Review` and `Finalize` halt on it, and a waiting `PR-Review` holds the text back until it is gone.

`Finalize`'s read is unconditional: a missing or malformed artifact there is a hard error.
`PR-Review`'s read is reached only when the landing waits on a reviewed pull request,
which `beam.pull_request` and GitHub's rules for the parent branch decide.
It opens one from the artifact, or refreshes an open one's title and body,
so a re-run `PR-Review` carries a rewritten description onto the pull request.
While the review runs, `PR-Review` reads the artifact at each status poll of an open pull request.
It sets the title and body again when GitHub holds other text than the artifact yields, up to line endings and trailing whitespace,
so a rewrite of the artifact, or an edit of the body on GitHub, is set right at the next poll.
`Finalize` does the same before it merges a recorded pull request that is not a beam's.
A read that fails there is logged and retried at the next poll, never an error.

## Producer-appended sections

A producer may append its own sections to the body after writing it, and any such section rides into both consumers unchanged.
The contract makes no distinction between the heading-adjacent prose and anything appended after it.
