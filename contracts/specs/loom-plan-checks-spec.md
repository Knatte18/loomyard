# Loom plan-checks spec — the plan gate's validation checks

> **Status: Contract — pinned.** This doc pins the machine checks over **plan-format**, whose card format `loom-plan-spec.md` defines. `lym loom validate-plan` prints each finding with its check ID, its card and its way forward; an entry here says what raises the check, for a finding the printed way forward does not settle.

## Where the checks run

- **`internal/planparser`** checks plan text.
  `ValidateFormat` runs every planparser check but `plan-unapproved`, and `Validate` runs them all.
  Both plan gates, `Plan-Write`'s and `Plan-Burler-Fix`'s, run the format set.
  They skip `plan-unapproved` because the plan's approval is recorded after them.
  `lym loom validate-plan --require-approved` runs `Validate`.
  The order of the findings is the order `internal/planparser/validate.go`'s file comment lists.
- **`internal/planglyph`**'s resolve pass adds the findings that read the tree on top of both entry points;
  its package doc lists every one.
  Entries below mark them *planglyph*.
- **The plan index** appends these to its format validation:
  `card-fabric-reference`, `fabric-vocabulary-name` and `edit-test-file`.
  It appends `fabric-vocabulary-name` to dispatch too.
- **`loomshed`** appends the context checks, marked *loomshed*.
  It does so in every `lym loom validate-plan` mode but `--require-approved`:
  the default, `--lens-review`, `--overlay` and `--part`;
  the plan gates and a part writer's Accept.
  `--part` runs them without the decision record, which leaves the record's checks to the joined plan's gate.
- **Dispatch** (`ValidateDispatch`, when Weaver begins a batch) runs the format set without a type load.
  It drops findings against completed cards.
  An entry says when a check skips it.
- A done card is frozen, so the context checks skip it.

Under `language: none` the glyph checks are skipped:
`bare-symbol-target`, `directory-target`, `glyph-malformed`, `resign-not-member`;
`redundant-package-target`, `redundant-file-target`, `resign-head-mismatch`, `delete-before-reference`;
`caller-uncovered`, `edit-test-file` and the resolve findings.
So are these checks of Go code, also when the plan names Go files:
`doc-go-unlisted`, `seam-test-unlisted`, `test-tier-unstated`, `rename-leaves-test`;
`verify-package-missing` and `verify-nested-module`.
`loom-plan-csharp-spec.md` lists what changes under `language: csharp`.

A plan may change code of several languages, and each ref is judged by its own.
An entry below that holds for Go code runs in every plan that names some, whatever its `language:` except `none`,
and leaves the refs of the other languages alone.

## Frontmatter, index and numbering

- `format-unrecognized` — `format:` is not `5`.
- `plan-language-unrecognized` — `language:` names no language row, by a row's name or its glyph alphabet's name.
- `plan-language-mismatch` — `language:` does not fit the files the cards target:
  the file targets are source files of another row with a glyph alphabet and none are of the plan's own row,
  or *(planglyph)*, under `go`, the targets resolve into such another row's files only.
  A member glyph, a `plan:` handle or an extensionless self glyph silences the plan-text half.
  The resolve half runs only while no card is done.
  It is silent when a card creates a declaration whose head opens with a Go keyword.
  Way forward: set `language:` to the files' language.
- `plan-unapproved` — no approval record approves the plan as it now stands:
  the plan was never approved, or its overview or a card changed after the approval.
  Only `Validate` runs it, and Plan-Bouncer's approved settle writes the record.
- `index-file-mismatch` — the Card Index and the card files disagree:
  numbering from `first_card` upward, slugs, a gap, or a card file the index does not list.
  A `first_card:` that is no positive integer is a finding of its own, and numbering is then checked from `1`.
- `card-numbering` — a card's heading number differs from its Card Index number.
- `commit-subject-mismatch` — a `Commit:` value does not start with the card's `N: `.

## Card fields

- `card-type-missing` — a card carries no type label.
- `card-custom-not-alone` — a card carries a `Custom` group beside a group of another type; one finding per card.
- `card-retired-label` — a format-3 label, one finding per occurrence.
  Format-3 labels are `**What:**`, `**Context:**`, `**Edits:**`, `**Creates:**` and `**Deletes:**`.
  The rest are `**Moves:**`, `**Depends-on:**` and the lowercase `**verify:**`.
  `**Depends-on:**` became `**After:**`.
- `card-missing-field` — a card lacks `Intent:`.
  It also fires on a card that lacks `ImpactSummary:` while a group is `Edit`, `Extends` or `Delete`.
- `card-field-empty` — a label with nothing under it:
  an empty target group, an empty `Uses:` or `After:`, a blank `Intent:` or `ImpactSummary:`.
- `card-field-overlap` — one entry in both a card's targets and its `Uses:`.
- `after-card-unknown` — an `After:` entry that spells no card id of the Card Index.
  Way forward: the id as the Card Index gives it, `<number>-<slug>`, or drop the entry when that card was removed.
- `after-card-not-earlier` — an `After:` entry naming the card itself or a later card.
  Way forward: move the work the card needs into a card before it, or drop the entry.
- `dependency-undeclared` *(loomshed)* — a pending card's `Intent:` names an earlier pending card that its `After:` does not list.
  The Intent names a card by its id or by a bare reference such as `card 3`, `cards 2 and 4`, `cards 2–4` or `cards 2 to 4`;
  a reference glued to a preceding hyphen, as in `insert-card 3`, names none.
  `to`, `through` or `thru` after the singular `card` opens no range, so `card 1 to 3 files` names card 1 alone.
  A line in a fenced code block that is closed names no card.
  Way forward: add the card's id under `**After:**`, or reword the Intent so it names no card it does not wait on.
  Not run at dispatch.
- `impact-summary-multiline` — lines that are not a label follow `ImpactSummary:`.
- `extends-overlap` — a ref under `Extends` and under another type label of the same card.
  Way forward: keep it under one label, `**Edit:**` when the card changes what is there.
- `extends-resign` — an arrow bullet under `Extends`.
  Way forward: move the ref under `**Edit:**`.

## Ref shapes and paths

- `card-path-malformed` — a path or self glyph in a card's targets or `Uses` whose disk path is malformed:
  after `root:` and `//` resolution it is empty, absolute, unclean or holds `..`.
- `bare-symbol-target` — a bare symbol (shape rule 5 of `loom-plan-spec.md`).
  Way forward: spell it as a glyph copied from a quarry answer.
- `directory-target` — a slashed path with no extension.
  Way forward: a package's unit glyph (`internal/foo#`) or a non-code directory's files.
  For an extensionless file under a `root:` other than `.`, use its file self glyph.
  Spell it repository-root-relative, as in `internal/foo/Makefile#`.
- `glyph-malformed` — a ref holding `#` that `glyph.Parse` rejects in every language of the plan:
  a doubled `#`, an empty unit, a member carrying a paren, a keyword.
  Way forward for a member of a language the plan names no file of:
  name the source file that holds it on the card, under `Uses` when the card does not change it.
- `prosa-symbol-target` — a `Prosa` group target that is no self glyph; under `none`, a symbol-shaped one.
- `path-missing` — a path or self glyph absent from disk and not created by a card:
  a card creates one through a `Create` target or a `Rename` `New` side.
  While the run's plan-ahead record exists and is not marked merged,
  a path a dependency's snapshot plan creates is present too.
  It reads every `Uses:` entry and a `Rename` pair's `Old` side.
  It reads the targets of `Edit`, `Extends`, `Delete`, `Move` and `Prosa` groups.
  `Custom` targets and member glyphs are exempt.
  So is a self glyph that names no source file and is read as a namespace or module,
  per `loom-plan-spec.md`'s shape classifier.
  A later card naming a file at the destination an earlier `Move` gave it is a false finding:
  reorder the cards, or name the pre-move path.
  A self glyph relative to a `root:` other than `.` can name a `root:`-joined path on disk or created by a card.
  Its way forward is the worktree-relative self glyph, or the plain path `root:` joins.
- `glyph-not-found`, `glyph-ambiguous`, `glyph-rejected` *(planglyph)* — a glyph target that fails to resolve:
  it matches nothing, matches several declarations, or is rejected by quarry's grammar.
  A `Create` target and a `Rename` `New` side are not resolved.
  Under that unmerged plan-ahead record, neither is a glyph a dependency's snapshot plan creates,
  nor a self glyph of a path it creates.
  A target spelling the member a `Create` handle names passes on the creating card and every card after it;
  on an earlier card its finding names the creating card.
  A missing member of a unit that exists says no card creates it and lists the members declared beside it.
  For a member of a C# type, those are the members of the types of that name at every arity.
  A C# or Rust member of the same name that the type declares for an interface or a trait is listed too.
  A member declared once per mutually exclusive build-constraint set or branch resolves as one member:
  Go files no build environment selects together, clauses of one Python `if` or `try` that exclude each other,
  branches of one C# `#if`, or Rust items that each carry a `cfg` attribute.
  Way forward for any other member with several declarations: name the file by its path in place of the member.
- `glyph-unverified` *(planglyph)* — informational: a glyph target was not found, but it may exist.
  Quarry could not read a file that may declare it whole, and the text of that file holds the name.
  It comes in place of `glyph-not-found`, also when the unit was not found.
  Way forward: look in the named file.
  Correct the target when the member is not declared there, and keep it or name the file in its place when it is.
  A `_test.go` file the card changes goes under `Custom` on a card of its own, since `edit-test-file` refuses it under `Edit`;
  `Uses` still takes it when the card only reads it.
- `glyph-respelled` *(planglyph)* — a target written as an earlier quarry release spelled a C# member that is declared.
  Way forward: write the spelling the finding gives, or drop the target when it means a member that is gone.
- `create-already-exists` *(planglyph)* — a `Create` target whose name a declaration already holds.
  A C# namespace or Python module names no project, so the declaration may be another project's.
  Way forward then: name the file the new one goes into by its path, under `Create` or `Edit`, in place of the handle.
  `create-new-unit` is its informational partner for a target in a unit that does not exist yet.
- `create-unverified` *(planglyph)* — a `Create` target not found while quarry could not read a file that may declare it whole.
  It blocks when the text of that file holds the name, since the name may be taken, and is informational when it does not.
  Way forward: drop the `Create` when the name is declared there.
  Otherwise name the file the new one goes into by its path, under `Create` or `Edit`, in place of the handle.
- `create-member-without-glyph` *(planglyph)* — a TypeScript `Create` target whose owner gives its members no glyph,
  such as a type alias, a variable holding an object, or a type in a `declare global` block.
  An owner that is neither in the tree nor created by a card counts as one.
  Way forward: name the owner, or the file, in place of the member.
- `redundant-package-target` — a package self glyph beside another ref of that package in one card's targets:
  a member glyph, a file self glyph or a `plan:` handle.
  A handle a `Rename` pair claims as its `New` side belongs to the `Old` glyph's unit.
  Way forward: keep the member glyphs and drop the package, or keep the package when the card changes all of it.
- `redundant-file-target` *(planglyph)* — a file self glyph beside a member glyph that resolves into that file.
  Way forward: keep the member glyphs and drop the file, or keep the file when the card changes all of it;
  for a `_test.go` file, keep the member glyphs.
  Not run at dispatch.

## Handles and renames

- `rename-format` — a `Rename:` bullet not in the `` `old` -> `new` `` form.
- `handle-dangling` — a handle in some card's targets or `Uses` that nothing declares:
  no `Create` bullet and no `Rename` `New` side declares it.
- `handle-collision` — a handle declared twice:
  by two `Create` bullets, two `Rename` `New` sides, or one of each; one finding per handle.
- `handle-malformed` — a handle that breaks its form:
  a `Create` arrow bullet outside the `` `plan:<handle>` -> `<declaration head>` `` form;
  a handle with no `#`;
  under a glyph language, a `Create`-declared handle whose unit is a `.go` file instead of the package directory.
- `handle-name-failed` *(planglyph)* — a bad declaration head:
  one that does not parse as source or declares more than one symbol.
- `rename-to-not-handle` — a symbol pair's `New` side is no `plan:` handle; a file pair is exempt.
- `rename-from-not-glyph` — a symbol pair's `Old` side is no glyph, or is a self glyph beside a handle `New` side;
  a file pair is exempt.
- `rename-old-unresolved` *(planglyph)* — a pair's `Old` side does not resolve in the tree.
  One symbol declared in several parts resolves:
  a Python property and its accessors, a C# partial type, or merged TypeScript declarations such as overloads.
  A member declared once per build-constraint set or branch is refused as an `Old` side,
  although it resolves elsewhere.
  Way forward: delete the old member and create the new member's handle once,
  on a card that edits each of the old member's files, or edit each file's body instead.
  A symbol the same plan creates does not resolve either.
  Way forward: give the `Create` target its final name.
  Under an unmerged plan-ahead record, an `Old` side a dependency's snapshot plan creates through a `Create` declaration
  takes its declaration head from that plan.
  One the snapshot plan creates with no declaration head, as a glyph `Create` target or a `Rename` `New` side, stays unresolved:
  a card renames it only after that dependency merges.
- `rename-not-a-rename` *(planglyph)* — a symbol pair that changes something other than the name:
  its `New` side stands for the `Old` symbol itself, or in another unit or under another owner,
  or, in C#, has other type parameters, its owner's included, or writes another parameter list.
  An owner is no other one when a pair of the same or an earlier card renames the old owner to it.
  When that pair is on the same card, a `New` side still under the old owner is refused too.
  A type the same card renames may also stand by its new name in a parameter list,
  and in a type argument of an owner that another unit may declare.
  Way forward: change the name alone, add a pair that renames the owner,
  put that pair on this card or an earlier one, or delete the old symbol and create the new one.
- `rename-mechanic-missing` — a `Rename` group, but no `## Rename mechanic` section.
- `rename-leaves-test` — for Go code, a pair renames `unit#Name` or the method `unit#T.M` and leaves its test:
  a card lists a test named after it under `Edit` in the same unit, and no pair renames that test.
  A test is named after it when it is `Test<base>` or `Test<base>_<case>`, with base `Name`, or `T_M` for a method.
  Way forward: add the test's rename as a pair on the renaming card.
- `rename-tool-missing` *(loomshed)* — a symbol pair of a pending card while `language.rename_tools` is empty.
  Way forward: set `language.rename_tools` with `lym config language` from the prime, or recast the card.

## Re-signs, deletes and callers

- `resign-not-member` — an `Edit` arrow on a ref that is no member glyph.
  Way forward: put the arrow on the member glyph whose signature changes.
- `resign-head-mismatch` *(planglyph)* — a re-sign head that `quarry.Name` cannot name, or names as another member.
  A changed receiver type names another member; a value-to-pointer change does not.
  Way forward: write the member's new declaration head, receiver included for a method.
- `resign-interface-method` *(planglyph)* — an arrow on an interface method, which has no declaration to re-sign.
  Way forward: drop the arrow and state the change in the card's `Intent`.
  Not run at dispatch.
- `caller-uncovered` *(planglyph)* — Go code still references a member a card deletes or re-signs,
  and no admissible card covers the reference.
  A reference is covered by one of these, on the re-signing card, or on the deleting card or an earlier one:
  the file's self glyph, the package self glyph of its directory, or a member glyph whose body holds the line.
  References resolve by type where the Go type load answers.
  Elsewhere they resolve by an import-path token scan.
  Comments, strings and the directories the go tool ignores never match.
  A method matched by name alone, its receiver unresolved, is one informational finding.
  Way forward: list the file, or the member glyph whose body holds the reference, on that card.
  A delete may list it on an earlier card instead.
  In a `_test.go` file, list only the member glyph.
  Not run at dispatch or under a part scope.
  It does not see a caller in a file an earlier card creates.
  It does not see an interface break at an assignment site when a re-signed method stops satisfying it.
- `reference-scan-only` *(planglyph)* — informational:
  the Go type load failed, as when its gate tent does not start, or returned no type information,
  or no gate slot freed within its wait,
  so the import-path scan alone judged `caller-uncovered` and `delete-before-reference`.
  A plan that passes with it passed the weaker check.
  Way forward: run `lym loom validate-plan` again; `lym gate status` shows whether a slot is free.
- `delete-before-reference` *(planglyph)* — a delete that comes too early:
  a deleted member glyph or package self glyph that a later card's `Edit` or `Extends` code still references.
  It blocks per line, and is informational for a method matched by name alone.
  Way forward: move the delete after the editing card.
  A plan gate reads the tree as it stands, so it cannot see these references:
  one an earlier card writes during the run, and one inside an Edit target that is still a handle.
  Dispatch reports each first, when the first batch after it lands begins.
- `delete-target-gone` *(planglyph)* — informational, at dispatch only once a batch has begun:
  a pending card's `Delete` target is already gone, in place of its `path-missing` or `glyph-not-found`.
- `uses-later-target` — a card's `Uses:` entry that a later card targets, matched as exact trimmed strings;
  one finding per consumer, producer and entry, on the consumer.

## Verify lines

Each reads a card's `**Verify:**` value and never the overview's `## verify:`.
The value is split at `&&`, `||`, `;`, `|` and newlines, after joining line continuations.
None sees a command behind a variable or `bash -c`.

- `verify-nested-module` — a `go` command that points into the wrong nested module:
  its relative package argument lies in a nested module other than the one the command runs in.
  Way forward: run it as `go -C <module>` with module-relative package paths.
- `verify-module-wide` — a raw Go test, build or vet command whose package argument holds `...` or is `all`.
  A raw Go test whose `-tags` names `tier2` or `tier3` also raises it.
  An agent's settings deny these commands.
  It runs under `language: none` too.
  Way forward: `lym gate test --wait --tier <n> --card <id>`.
- `verify-package-missing` — a relative package argument naming no directory on disk.
  A directory created by this or an earlier card counts as on disk.
  A card at or after a `Move` is skipped.
  Way forward: correct the line; a `_test`-suffixed argument names its directory's spelling.
- `verify-raw-command` *(loomshed)* — a command the hub's `gate.refuse_raw` list names.
  A leading `env`, `exec`, `xargs`, `sudo` or `time` is looked past.
  The check matches an entry's words as they stand, unlike the shell guard:
  it steps over no launcher of a language row, such as `uv run`,
  and over no option or `+toolchain` word between an entry's words,
  it matches an interpreter only under the name the entry gives,
  and it refuses an entry's command also with an option such as `--help` or `--doc` after it.
  Way forward: one `lym gate test --wait` call with a tier list and a scope form.
- `verify-gate-no-wait` *(loomshed)* — a `lym gate test` call without `--wait`.
  Way forward: add `--wait`.
- `plan-verify-retired` *(loomshed)* — informational: the overview carries a `## verify:` section, which no gate runs.
- `card-fabric-reference` — a command that reaches the fabric repo:
  a sibling worktree path ending in the fabric suffix, or a spelling that drives the fabric repo.
  It scans `**Verify:**` values, the overview's `## verify:` and fenced blocks of every plan file for both.
  A block whose fence is indented four or more spaces, or by a tab, is not read as a fenced block.
  It scans inline code spans and card ids for the path.
  Way forward: take the data from committed test data an earlier card creates, or drop the command;
  for a card id, rename the card in the Card Index and its file name.

## PATTERN

`pattern-entry-line-cap` runs everywhere.
The other PATTERN checks are *loomshed*'s.
They run only in a worktree with a `PATTERN.md` and a base overview.
The overview is read at the task branch's merge base with its parent, or at `HEAD` with no parent.

- `pattern-entry-line-cap` — a fenced PATTERN entry line that is too long:
  a fenced line opening ``- `PATTERN-`` whose rule text exceeds `pattern.MaxEntryTextChars` runes.
  Way forward: shorten the line or move detail to the entry's background file.
- `pattern-changes-mismatch` — tapestry runs only:
  an entry (ID, action and text) the decision record's `## PATTERN changes` and the overview's do not both declare.
  Way forward: copy the record's bullets into the overview, without the added-after-Discussion suffix.
  A malformed record section is an error naming `lym loom validate-discussion`.
- `pattern-removes-prescribed` — a pending card fences a line for a `removes` entry.
  Way forward: drop the line from the card.
- `pattern-headroom` — the projected overview grows past the headroom line:
  the projection takes every card's fenced lines and the `removes` entries.
  Growth is measured from the task's merge base, and the size a merge of the parent left is no growth up to the hard cap.
  Way forward: shorten the prescribed lines or move detail into background files.
  When that is not enough, record a `changes` decision that shortens other entries.
  Record it with `lym loom decision add`, adding `--amends-plan` once the plan is approved.
  Once the task's scope is closed no decision enters the record, so only the shortening is left.
- `pattern-card-headroom` — a pending card's own step grows the projected overview past the headroom line.
  The projection takes the cards in plan order.
  Each card applies its fenced lines, then drops the `removes` entries it is first to name.
  The overview each card leaves is measured as `pattern-headroom` measures it, from the same base and up to the same limit.
  A card that does not grow the overview is never flagged.
  Way forward: `pattern-headroom`'s, with the shortening on the growing card or before it.
- `pattern-line-unprescribed` — tapestry runs only:
  an `adds` or `changes` entry no card fences a line for, whose overview bullet still equals the base's.
  An entry `PATTERN.local.md` holds and `PATTERN.md` lacks is never flagged, since no commit carries its line.
  Way forward: prescribe the entry's whole overview line in a fenced block.
  Put the block on a pending card that edits `PATTERN.md`, or on a card inserted with `lym loom insert-card`.

## Tests, docs and names

- `edit-test-file` — a `_test.go` file self glyph under `Edit` or `Extends`.
  A path holding a segment the go tool ignores is exempt.
  A file `lym quarry toc` lists with no symbol is exempt too, such as one holding only blank-identifier vars.
  No member glyph can name the edit of such a file.
  Way forward: name each test function, fake or helper the card changes as a member glyph under `**Edit:**`.
  Declare each new one as a `**Create:**` handle on the package directory or `<dir>_test`.
  Keep a new test file a `**Create:**` path.
  For a header-only change such as a build constraint, name every member of the file.
- `test-tier-unstated` *(loomshed)* — for Go code, a `**Create:**` `_test.go` file whose Intent lines name no tier.
  The tiers are the hub's `gate.yaml` tier keys.
  They are read as whole words on the Intent lines that name the file by path or base name.
  A line naming another test file counts toward that file too.
  It passes on exactly one tier, or on several joined pairwise by `||` on one line.
  It also passes on `untagged` alone for a support-only file.
  Way forward: an Intent line naming the file and its one tier, or `untagged`, on a line that names no other test file.
  It does not judge that the stated tier fits the file, nor see a test file created as a member handle.
- `seam-test-unlisted` *(loomshed)* — for Go code, a pending card touches a struct but not the test marking it:
  the test carries a `//lym:seam <unit>#<Type>` marker.
  A card touches `u#T` through a ref of `u#T`, a member `u#T.<x>`, a file declaring `T`, or `u#`.
  The ref may sit in a `Create`, `Edit`, `Extends`, `Delete` or `Rename` group.
  It covers the test when one of these holds:
  its target groups name the test's glyph or that glyph's package counterpart;
  its refs name the test's file or the package self glyph of the test's unit or of its counterpart unit;
  a later card names the test or its counterpart under `Edit` or `Extends`.
  The package counterpart is the same member in the other Go package of the directory, `<dir>` versus `<dir>_test`.
  Way forward: list the test under `Edit` when the card changes it.
  List it under `Uses` when it stays as is and no later card targets it.
  Leave it to the later card that edits it, or else list it under `Edit`.
  It passes a test listed under `Uses` that the card breaks.
  An unparsable marker or test file halts the gate with the file and line, for the operator to correct.
- `doc-go-unlisted` *(loomshed)* — for Go code, a pending card leaves a package's `doc.go` uncovered:
  the card changes the package's non-test Go code without covering its `doc.go`.
  A card changes a package through the refs of its `Create`, `Edit`, `Extends`, `Delete`, `Rename` and `Move` groups.
  A non-`.go` file and test code do not count.
  A member named `Test…`, `Benchmark…`, `Fuzz…` or `Example…` that does not resolve yet is test code.
  A package with no `doc.go` on disk is skipped.
  The card covers the `doc.go` when any of its groups or its `Uses` names it, or when a ref is the package self glyph.
  A later card that names it under `Edit` or `Extends` covers it too.
  Way forward: list it under `Edit` when the card changes what it says.
  List it under `Extends` when it only adds to it, and under `Uses` when it stays as is and no later card targets it.
  Leave it to the later card that edits it, or else list it under `Edit`.
  It passes a `doc.go` under `Extends` or `Uses` that the card falsifies.
  A handle without a `Test`, `Benchmark`, `Fuzz` or `Example` prefix makes a created test helper non-test code.
- `fabric-vocabulary-name` — a handle name the fabric-vocabulary scan would refuse once it lands.
  The name comes from a `Create` handle or a `Rename` `New` handle.
  The finding names the member and the fabric vocabulary rule it breaks.
  Way forward: rename the member.

## Run state and parts

- `done-card-edited` *(loomshed)* — an edited done card:
  a card that Weaver's run record holds done no longer hashes to what its batch recorded at begin.
  Way forward: restore the card file.
  A fix to its work is a follow-up card after the last begun batch, with its Card Index line.
- `overview-frame-edited` *(loomshed)* — an edited overview frame:
  Weaver's run record holds a begun batch and a recorded overview frame,
  and `00-overview.md` outside its Card Index no longer hashes to that frame.
  A record with no begun batch, or with no recorded overview frame, raises nothing.
  Way forward: restore the overview.
  Carry the change in a follow-up card after the last begun batch, with its Card Index line.
- `part-spot-target` — under a part scope: a card's target is a shared spot's path.
  Way forward: drop the target and say in the card's `**Intent:**` what it needs from the spot.
- `part-export-missing` *(loomshed, `--part` only)* — an export of the part's contract that no part card creates.
  Way forward: create the export on a card of the part:
  a `plan:` export declared on a `**Create:**` bullet with the parts file's spelling.
  When the part's area cannot meet it, message the chair naming the contract line.

`loom-parts-spec.md` defines the part scope and the join.
