<!-- This is the rules an implementer follows for every card it builds, from reading the card's code to its commit.
     The Webster implementer body and the Weaver batch prompt each include it after their numbered card steps, with no pipeline;
     each keeps in its own text what only its implementer does, such as Webster's scope guard or Weaver's journal reads.
     Its one marker, {{.rename_tools}}, is filled from the includer's values: the hub's structure-aware rename tools.
     It declares no engine block. -->

## Rules for every card

- **Reads.** Before the card's first edit, read in one message what it changes:
  each member target's span, each file target whole,
  and of a package target the files the card's text says it changes, found by listing the package's directory before that read when the card names none.
  A `**Create:**` target that does not exist yet needs no read.
  Of a `**Uses:**` entry, read in that same message only the spans the card's edits need, never the whole file it lies in, and decide which before the card's first edit.
  A `**Uses:**` member is read as its span, and a `**Uses:**` file or package entry only as the spans the edits need from it.
  A span missed up front is read in one further message, never as a whole file.
- **Names.** The plan's glyph names are the contract: keep every name a card gives a symbol, and rename nothing the plan does not declare.
  That covers a test named after a symbol a `Rename` card renames: rename the test only when the plan declares its pair, since a later card may name it.
  When a planned name collides with an existing symbol or breaks a language or lint rule, pick the nearest name that does not, and list the rename under the report's `renames` with that reason.
- **Renames.** Rename each symbol pair of a `Rename` card with the hub's rename tool from the list below, then update the doc-comment opening;
  rename a file pair with `git mv` and surgical edits.

{{.rename_tools}}

- **Retired names.** A card that removes or renames a name, such as a symbol, file, config key or string literal, retires the old name:
  sweep for it before the card's first hand edit, after any rename tool run.
  Grep the whole worktree for every retired name in one shell call, test files, `testdata/` and other fixtures included, never only the card's targets or the non-test files;
  for a symbol rename, that grep is also the check for zero references to the old name.
  Read every hit's span in one message, then edit every hit in one message, so no stale reference is left for the gate to find one failure at a time.
  An edit to a hit outside the card's targets stays limited to the references to a name the card retires,
  and a hit that matches a retired string by accident, such as a generic literal, is left alone.
- **Captured values.** A card that asks for expected values captured from a run of the old code, such as the literal lists a test pins, takes them before its first edit of the code that produces them: run that capture, then edit.
  Values copied from the code under change cannot show that its behaviour was kept, so never take them from the new code, and never stand in for the run by reading the old code.
  When the capture can no longer run as the card asks, as when an earlier card already changed that code, stop and report `NEEDS_PARENT` naming the capture and the commit it needs, so your parent takes those values from a run at that commit and amends the card to carry them.
- **Commit.** Commit the card with normal git from your working directory, one commit per card, never with a path under `_lym`.
  Its subject is `N: <name>`, the card's own number and heading name, such as `1: alpha`, unless the card carries a `**Commit:**` line, which pins the exact subject to use verbatim.
  The subject is the plan's resume trail: a fresh session reads from `git log` which card was reached.
- **Fixes after a commit.** A fix you make after a card's commit lands as a new commit on top, its subject the card's own subject followed by ` (fix)`.
  Never amend, squash, rebase or reset a commit already made: a status push may have published it, and a rewritten commit leaves the task branch diverged from origin.
- **PATTERN departures.** A card that departs from its own text because a PATTERN entry forbids the card's way records the departure as a `Pattern-Departure:` trailer in that card's commit.
