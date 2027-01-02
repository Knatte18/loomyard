# Discussion spec — the decision record, the support log and the relevant list

> **Status: Contract — pinned.** This doc pins the format of the files a design step writes: the decision record, the support log and the relevant list.
> Durable reference doc — kept, not deleted on landing.
> `internal/discussionparser` checks the format.

## The decision record

The decision record is the plan writer's design input, and `relevant.md` is its code head start;
the plan writer reads nothing else from the discussion directory.
It carries these H2 sections, in this exact order, and no others besides the optional ones:

1. `## Goal`
2. `## Checks` (a goal interview's record only — see [A goal interview's record](#a-goal-interviews-record))
3. `## Budget` (a goal interview's record only)
4. `## Level` (a goal interview's record only)
5. `## Scope`
6. `## Decisions`
7. `## Constraints`
8. `## Auto-mode assumptions`
9. `## Open risks`
10. `## Acceptance criteria`
11. `## PATTERN changes` (optional — the PATTERN entries the task adds, changes or removes;
    placed after `## Acceptance criteria` and before `## Notes for the plan writer`)
12. `## Notes for the plan writer` (optional — design hints for the plan writer, never a completeness requirement;
    a hint may name the symbol it is about)
13. `## Rulings` (optional — the calls made on the run once its task's scope closed; written only by Go, last in the record)

No frontmatter: no `format:` field, no `approved:` field.

### The PATTERN changes section

The designer lists here every PATTERN entry its design adds, changes or removes.
The PATTERN edit itself lands in a plan card, never in the discussion.
A local entry has no card: one `PATTERN.local.md` holds and `PATTERN.md` lacks, or any entry where only `PATTERN.local.md` exists.
Finalize writes its declared change into the hub's heddle store once the task's code has landed on its parent branch.
An entry listed as `changes` keeps its topic and background there, and an added one starts with neither.
An entry listed as `background` keeps its rule line and topic.
A revert of the landing commit leaves the store as it is, so the entry is set back with `lym heddle set`.
Each entry is one bullet, with `<id>` matching `[a-z0-9-]+`:

- `` - `PATTERN-<id>` — adds: <new entry text> ``
- `` - `PATTERN-<id>` — changes: <new entry text> ``
- `` - `PATTERN-<id>` — background: "<old text>" → "<new text>" ``
- `` - `PATTERN-<id>` — removes ``

An entry ID is listed at most once as `adds`, `changes` or `removes`.
`<new entry text>` is the whole new rule line, never a description of a change: it replaces the old line as it stands.

A `background` bullet replaces one place in the background of a local entry.
A committed entry's background is a file the task's own commits change, so no bullet declares that.
Both texts stand in double quotes, with a quote written `\"`, a backslash `\\` and a line break `\n`, and neither is blank.
The old text is copied word for word from the background and stands there exactly once:
`lym loom decision add` refuses any other, and the landing writes none of the record's changes and reports it.
At the landing, an edit whose new text, not a part of the old one, stands in the background
counts as made when that text keeps the old one or the old text is gone, so a repeated landing changes nothing.
An entry may have several such bullets, each with its own old text, beside a `changes` bullet but never beside `removes`.
An entry the task adds has no background to edit.
Each old text stands in the background as it is before any of the edits, and no edit brings an old text back, its own included, unless that text's own new text keeps it.
A new text that keeps its old text does not already stand in the background before the edit.

An `adds` or `changes` bullet prescribes the overview line `` - `PATTERN-<id>` — <new entry text> ``.
The discussion check refuses that line as a `pattern-change-over-cap` finding when its rule text is over the cap.
The rule text is the new entry text without a trailing `(test)` or background link, counted in characters.
The cap is the PATTERN rule-text cap the plan gate's `pattern-entry-line-cap` applies;
it is the same number whatever the entry's name, and `lym loom decision add --pattern-text` applies it when the decision is recorded.
Detail that does not fit belongs in the entry's background file.
When the declared entries would grow `PATTERN.md` past its headroom line, or grow it at all while it stands above the line,
the section also lists, as `changes` bullets, the entries the task shortens to stay under it.
`lym loom decision add` appends a bullet with the suffix ` — added after Discussion (<by>, <date>)`.
`lym loom decision add --pattern-action withdraws` takes an entry's declared changes back.
It strikes every bullet of the entry, the Discussion's and the appended ones.
It closes its `### Added after Discussion` entry with the line `` Withdraws: `PATTERN-<id>` ``, in the same commit.
It strikes the bullets alone, so the heading stays when the last bullet goes, and it never touches `PATTERN.md`.
A record without the section is valid.

### Decision ids and acceptance coverage

Each decision under `## Decisions` is one H3 headed `### D<n> — <title>`.
`n` is a positive integer, and ids are unique within the record.
An `### Added after Discussion` entry carries no id.
An entry that drops a plan card's Create target carries one line `` Drops Create: `<target>` `` per target, after its Rationale paragraph.
`<target>` is spelled as the card spells it, and `lym loom decision add --drops-create` writes the line;
Weaver's done-check skips a target some entry drops.
Any other H3 there is refused as a `decision-heading-malformed` finding.
A repeated id is a `decision-id-duplicate` finding.
Each id appears as a whole word in a bullet of `## Acceptance criteria`.
So `D1` is not met by `D10`, and a range such as "D1 to D4" covers only the ids it spells.
A bullet runs on through the lines after it up to a blank line, the next bullet or a fenced line,
and any other indented line continues it.
An unindented line continues it as markdown's lazy continuation does,
unless it is an ATX heading, a thematic break or a blockquote, or opens an HTML block that can interrupt a paragraph.
An id no bullet names is a `decision-not-in-acceptance` finding.
Both checks run for every loom record, in the discussion gates, Darn-Write's post-session guard and `lym loom validate-discussion`.
They do not run in `lym loom decision add`.
Lines inside fenced blocks are not read, and the section check counts a required heading only outside one.
A fenced block follows CommonMark's rule for a top-level fence:

- It opens on a line of at most three leading spaces and a run of at least three backticks or tildes;
  a backtick run whose info string holds a backtick opens none.
- It closes only on a line of at most three leading spaces, a run of the opening character at least as long as the opening run,
  and nothing after the run but spaces or tabs.
  Any other line inside it is body text: a shorter run, the other character, or a run followed by text such as ` ```js `.
- A line indented four or more spaces neither opens nor closes.
- An unclosed fence runs to the end of the document.
- A list item or blockquote is not read, so a fence nested in one is read as a top-level line.

### Citations in a loom record

The discussion check tests the paths and symbols a record cites in backticks only when the run's record row is Discussion-Write.
A Record-Write record's citations are not tested, and neither is its relevant list read.

- A token is a path when it holds a `/`, none of `#>*{}$:`, and no `...` segment, and its first segment is a root entry git tracks.
  A root entry staged and never committed counts as tracked.
  `_lym/` and `.lym/` paths are never tested.
  A path must exist in the worktree, and a token ending in `/` must be a directory; otherwise the check reports `citation-path-missing`.
- A token is a glyph when it parses as a member glyph `<unit>#<member>` whose unit holds a `/` or `.`
  and does not name an existing file other than a source file of a language row with a glyph alphabet.
  So `docs/architecture/overview.md#Modules`, `C#` and `## Decisions` are no glyph.
  A Go symbol is cited qualified with its package, `pkg.Member` or `pkg.Member.Sub`, or as a glyph.
  A trailing call parenthesis is ignored.
  A qualified symbol resolves as the glyph of the one package directory named `pkg`;
  two such directories are `citation-symbol-ambiguous`, and the way forward is to spell the symbol as a glyph.
  A glyph or symbol that does not resolve is `citation-symbol-missing`, and one declared in several places is `citation-symbol-ambiguous`;
  cite the declaring file by its path in place of the symbol.
  One whose name stands in a file that quarry could not read whole, and that may declare it, passes.
- A task that creates or removes the cited thing marks it with ` (new)` or ` (removed)` right after the closing backtick, and a marked citation is not tested.
- A token holding whitespace or `<` is not tested, so a name that must not exist is written as a `<placeholder>`.
- The parts no writer authors are not tested: fenced blocks, `### Added after Discussion` entries, appended and `background` bullets of `## PATTERN changes`, and carry-over blocks.

Bound: a marked token or one holding `<` is exempt.
A writer can excuse a wrong claim that way, and review still reads it.
A path outside backticks, a slash-free file name, a package pattern with `...`, a token under an untracked root entry,
and run-state paths under `_lym/` or `.lym/` are not tested.
Nor is a member after the first of `pkg.Member.Sub`.
The Discussion-Write and Discussion-Burler-Fix gates halt on a quarry outage as an infrastructure fault.

### Compaction rules

- **`## Decisions` carries Decision + Rationale only.**
  Never list a rejected alternative here — those go to the support log's `## Rejected alternatives` section instead.
  A decision record that re-litigates what was *not* chosen is not distilled.
- **Must-cover test scenarios go under `## Acceptance criteria`.**
  There is no separate `## Testing` section.
  A scenario names a behavior to cover, not a test to write, and an existing test or a new table row may meet it.
- **A criterion is behavior a test can check, or a review check.**
  A criterion that a stencil, spec, doc or other prose names, says or contains a wording opens its bullet with `Review:`.
  The code review checks it by reading the text the diff leaves, and no test asserts that prose.
- **`## Acceptance criteria` names what a reviewer of the landed change will check by hand.**
  It names each figure the change must measure and state, with the case it is measured on and where the figure is stated;
  each doc statement the change must make true, as a `Review:` bullet naming the doc;
  and the intent of each test the change adds: the behavior it pins and its tier.
  A criterion left for the reviewer to infer is checked only after the scope has closed, when no fix enters this task.
- **A Decision that adds an edge or weakens a guard states its bound.**
  A Decision that adds a verb, flag, escape hatch or routing edge states what it can skip or let through and what bounds it.
  The same holds for a Decision that removes, downgrades or makes bypassable a guard.
  The discussion review flags one left unbounded.
- **No italic prose-coaching.**
  Write terse, structured prose the plan writer can act on, not a template with meta-commentary about how to fill it in.

### A bug entry's record

The Discussion-Write lead's record for a `bug` entry states up front what the red-first gate later checks:

- `## Goal` names the observed fault and the steps that reproduce it.
- `## Constraints` states the root cause and the evidence it rests on, or names what is still unknown about it.
- An `## Acceptance criteria` bullet names the test that fails on the merge base and passes after the fix,
  states why no test seam exists, states that the entry fixes no bug, or states that the fix changes only prose.
  The test reaches the bug through code the merge base already has.

A record's statement that no test seam exists does not lift the red-first gate;
only an `### Added after Discussion` entry whose title opens `No test seam`, by the parent or the run relay's answerer, does.
A `bug` entry that fixes no bug, such as one that only adds tests pinning existing behaviour,
is lifted the same way by the parent's added entry whose title opens `No bug fixed`.
A fix whose diff from the merge base changes only prose, every changed path a `.md` file, passes the gate with no added entry:
lym judges the paths, so no one asks the parent.

### A goal interview's record

A run with `motif.discussion.goal_interview` holds the interview a goal project starts with.
Its record's `## Goal` is the goal of that project, `## Checks` and `## Budget` hold the goal's checks and limits,
and `## Level` holds the level the project is worked at, all four in the form `lym board policy goal` gives.
The discussion check of a Discussion-Write record reads them, and reports what does not fit that form as a `goal-form` finding.
The review approves no such record: it files what it leaves open under `## Open risks`,
and the Goal-Approval session settles that with the operator, who approves the record there.
The record reaches the board entry only on that approval.

### Parts no writer authors

- `### Added after Discussion (<by>, <date>): <title>` entries under `## Decisions` are appended only by `lym loom decision add`.
  A writer never edits or removes one, and a record that drops an entry its history held fails the format check.
- A `## PATTERN changes` bullet carrying the ` — added after Discussion (<by>, <date>)` suffix is appended only by `lym loom decision add`.
  A writer never edits or removes one,
  and a record that drops a bullet its history held fails the format check wherever the dropped-entry check runs.
  That check runs on every loom record, after the section check is clean:
  in the discussion gates, in Darn-Write's post-session guard and in `lym loom validate-discussion`, which commits nothing.
  An ID a `Withdraws:` line of an `### Added after Discussion` entry names is permanently exempt from it.
- `lym loom decision replace` may remove an `### Added after Discussion` entry, never edit or insert one, and may drop an appended bullet.
  The dropped-entry check reads the record's versions back to the newest replace only, so an entry or bullet a replace dropped is no finding.
  The parent replaces a record to change or withdraw an earlier decision, folding the added entries into the main decisions,
  and records a new call with `lym loom decision add`.
  The record stored on a discussed board entry holds added entries once a motif run has made it;
  that record is folded with `lym board upsert --record-file`.
- `<!-- lym:carry-over … -->` blocks under `## Open risks` are written only by Go.
  A writer never authors, edits or removes one.
- The `## Rulings` section and its `<!-- lym:ruling … -->` blocks are written only by Go:
  by the arbiter call for each ruling its resume carries, and by `lym loom decision rule` for the parent's own.
  A ruling is a call on how the run goes on once its task's scope closed, such as keeping a change or accepting a gap.
  It sets no scope and settles no point the record's decisions leave open;
  the run's agents and reviewers read it as how a review segment closed.
  Work a ruling leaves outside the run is a board note in the task's project, which the block names.
  A writer never authors, edits or removes a block, and the landing message lists every ruling.

## The support log

The support log is read only by the discussion review, never by the plan writer.
It carries these H2 sections, in this exact order:

1. `## Interview` — turn-by-turn, distilled, not a verbatim transcript.
2. `## Rejected alternatives` — what was considered and not chosen, and why.
3. `## Review rounds` — seeded with the header and a single line reading `_No rounds yet._`;
   the review appends round entries here later.
4. `## Question ledger` — every open and resolved question, including any self-picks made under autonomous mode.

## The relevant list

`relevant.md` is a file in `_lym/discussion/`, beside the decision record and the support log.
It lists the files, and the members in them, that the writer read and found relevant, each with one line of why.
The list of code the writer read belongs here, never in the decision record.

Loom's Discussion-Write lead alone writes the file; a darn writer does not.
The writer records only what it already read and never searches further to fill the list.
The list is a head start for the plan writer, never a completeness claim: the plan writer explores the codebase itself.

The format is a markdown bullet list, optionally under one H1 title:

- Each top-level bullet opens with one backticked worktree-relative file path.
- The path is followed by backticked member names in that file, wherever the writer read specific members.
  Each name is in plain Go spelling and unqualified (`PlanTable`, `Config.Validate`).
- Then comes ` — ` (space, em dash, space) and one line saying why the file is relevant.
- No glyphs, signatures, `file:line` citations or code excerpts.
- No nested bullets and no other non-blank line.

An example entry:

```markdown
- `internal/x/y.go` `PlanTable`, `Config.Validate` — builds the table the new column joins
```

`internal/discussionparser` checks a present list; a missing list is never a finding.
