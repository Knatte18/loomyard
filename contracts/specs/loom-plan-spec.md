# Loom plan-spec — flat card list

> **Status: Contract — pinned.** This doc pins **plan-format**: the flat card-list plan `Plan-Write` writes and Weaver reads through its sole parser, `internal/planparser`. It is the parser's as-built contract, kept under `contracts/specs/`. The plan writer's prompt carries the LLM-facing subset in the plan-format blocks `contracts/stencils/loom/loom-block-plan-*.md`, which `contracts/stencils/loom/loom-template-plan.md` includes.

## Files of this contract

The contract is split by need; read the file that covers what you are doing.

- `loom-plan-spec.md`, this file — the card format:
  layout, fields, types, refs, handles, numbering, the verify model and granularity.
- `loom-plan-checks-spec.md` — the catalogue of the plan gate's validation checks.
  `lym loom validate-plan` names each failing check and its way forward,
  so a check's entry is read only when the finding does not settle it.
- `loom-plan-csharp-spec.md` — what a plan under `language: csharp` adds.
- `loom-parts-spec.md` — a split task:
  its parts, the part scope a part's plan is checked under, and the join of the parts' plans.

## Producer and contract

`Plan-Write` produces the plan, and the gates of `Plan-Write` and `Plan-Burler-Fix` validate it.
`Plan-Review` reviews it, and the `Weave` row's implementer executes it.

## What a card is

What a card is, the smallest change that builds on its own, commits on its own and carries the coverage for what it introduces,
is the `### What a card is` section of the plan-format block `loom-block-plan-format`, which the plan writer's prompt carries.
That block is deployed as `loom/loom-block-plan-format.md` under the hub's stencils directory, the Bolt checkout's `_lym/stencils/`.
This spec does not restate it.

The card is the plan's unit.
How Weaver groups cards into batches is no card property; `internal/batcher`'s package doc describes it.

## Plan vs. schedule

A valid plan is executable strictly in card-number order: a card never depends on anything a later card does.
Weaver takes a card out of that order only where no dependency the plan shows forbids it,
so a card that needs a symbol, file or fixture a later card creates is a defect of the plan.
`uses-later-target` and `delete-before-reference` refuse the cases a card's own refs show;
every other dependency on a later card is the writer's to avoid and the plan reviewer's to flag.

## On-disk layout

```
_lym/plan/
  00-overview.md       # frontmatter + Card Index + task framing + optional plan-level sections
  NN-<card-slug>.md    # one file per card (NN = zero-padded card order)
  amendments.md        # optional; append-only handle-substitution log, see Plan: handles below
```

`00-overview.md` frontmatter carries scalar keys only:

```yaml
format: 5
approved: false                          # optional; has no effect, see below
root: <optional worktree-relative dir>   # see Card path resolution below
language: go                             # optional; a language row's name or its glyph alphabet's name; default below
first_card: 1                            # optional positive integer, default 1; see Numbering below
```

A plan's approval lies outside the plan, in `_lym/plan-approval.yaml`, which only lym writes.
The record holds a digest of the overview and the cards it approves,
so a plan changed after its approval is not approved, and no key in the plan approves it.

The body carries a short task-framing paragraph and an ordered **Card Index**.
Its entries read `N — <card-slug> — <one-line intent>`.
It may also carry the sections `## Shared Decisions`, `## Rename mechanic` and `## PATTERN changes`;
a `## verify:` section is accepted and ignored.
A heading inside a fenced code block is text: it neither opens nor ends a section.

`## PATTERN changes` carries the decision record's `## PATTERN changes` entries, one bullet each.
The bullet shape is the one `loom-discussion-spec.md` defines, without the record's added-after-Discussion suffix.

Each `NN-<card-slug>.md` is one card.
The Card Index and the card files must agree:
numbering and slugs match, with no gap and no orphaned file (`index-file-mismatch`).

## Card fields and order

A card file holds, in this order:

1. **Title heading** — `# Card N — <name>`, `N` the card's flat number.
2. **One or more bold type labels**, each one of:
   `**Create:**`, `**Edit:**`, `**Extends:**`, `**Delete:**`, `**Rename:**`, `**Move:**`, `**Prosa:**`, `**Custom:**`.
   Each label's indented, backtick-wrapped sub-bullets are that label's targets:

   ```markdown
   **Edit:**
   - `internal/boardcli#newListCmd`
   - `internal/boardcli#TestList`

   **Create:**
   - `list_json_test.go`
   ```

3. Optionally **`**Uses:**`** — what the card reads but does not change, in the same bullet shape.
4. Optionally **`**After:**`** — the ids, `N-<slug>`, of earlier cards whose result the card needs, in the same bullet shape.
5. A required, multi-line **`**Intent:**`** — what, and why.
6. **`**ImpactSummary:**`**, required when any group is `Edit`, `Extends` or `Delete`.
   Its value is inline on the label line: a one-line blast-radius conclusion, never a restatement of `Intent`.
   An example is "3 callers, all local to the billing package, no cross-module effects".
7. Optionally **`**Commit:**`** and **`**Verify:**`**:
   see [Numbering and commit subject](#numbering-and-commit-subject) and [verify model](#verify-model).

A field with no content is omitted; the format has no `none` sentinel.
A missing required field is `card-missing-field`, and a present label with nothing under it is `card-field-empty`.
A card does not parse when the parser would otherwise drop part of it:

- a line under a type label, `**Uses:**` or `**After:**` that is no `- ` bullet, such as a `* ` bullet or a note;
- a `**Commit:**` or `**Verify:**` with no value on its label line;
- text below a `**Verify:**` line, since the field is one command on that line;
- text outside a fenced code block before the first label or below a `**Commit:**` line;
- a second `**Uses:**`, `**After:**`, `**Intent:**`, `**ImpactSummary:**`, `**Commit:**` or `**Verify:**`.
  A type label may repeat, and each one is a target group of its own.

A label inside a fenced code block is text of the field it stands in, so an `Intent` may quote an example card.
A fence that is never closed runs to the end of the card, and a card with a label after it does not parse.
Nor does a card with a label in an earlier block while a later fence is never closed,
or with a label in a block that also holds a fence line with an info string, such as ` ```go `,
of the block's own fence character and at least as long as its opening fence.
The same holds when such a line stands in a later block whose opening fence could have closed the label's block,
the line then being measured against that later block's fence.
A list-item line that opens a fence of the measured character and length, such as ``- ```go``, counts as such a line.
An example card that holds code blocks of its own is therefore quoted in a longer fence, such as four backticks.
A card that opens a fence on a list-item line, such as ``- ```go``, does not parse;
the opening line goes on a line of its own, indented at most three spaces.

Rules on targets:

- A new test file is a `**Create:**` file target.
  The card's Intent states its tier, such as `tier0`, on a line that names no other test file (`test-tier-unstated`).
  The tier is the one its test functions name in their opening `tiergate.Require` call,
  or `tiercheck.Require` in the network module.
- When the tiers the planner is given hold a plan tier0 budget line, set by `gate.plan_tier0_budget_sec`,
  a card that creates or widens a `tier0` test states, in its Intent, the seconds the test adds to one `tier0` run.
  The plan's estimates together stay within that budget;
  a test that cannot fit moves to a higher tier or shares an existing test.
- A card that touches a struct a `//lym:seam` test marks lists that test by its member glyph (`seam-test-unlisted`).
  The test goes under `Edit` when the card changes it and under `Uses` when it stays as is.
- A card that changes a package's non-test Go code covers the package's `doc.go` (`doc-go-unlisted`):
  under `Edit` when it changes what the doc says, under `Extends` when it only adds to it,
  under `Uses` when it stays as is.
- An `Edit` bullet may carry the re-sign arrow, `` `<glyph>` -> `<new declaration head>` ``.
  The arrow marks a signature change.
  It states the new head, written like a `Create` declaration head.
  The left token is an ordinary `Edit` target and must be a member glyph (`resign-not-member`).
- A `Custom` group combines with no group of another type; `Custom` groups may repeat.
- An `Extends` group holds existing refs the card only adds to, changing nothing already there;
  everywhere else its refs read as `Edit` targets.
  The same ref under `Extends` and another label of one card is `extends-overlap`,
  and an arrow under `Extends` is `extends-resign`.
- A `Rename` label's sub-bullets carry `` `old` -> `new` `` pairs — see [Rename and Move](#rename-and-move).

**Uses:** names what the card reads, never a target.
One entry in both a card's targets and its `Uses:` is `card-field-overlap`.
The rule is per card: one card's `Create` of a target and a later card's `Edit` of it is ordinary sequencing.

There is no `Produces` field: what a card produces is its targets.
Dependency edges are derived: a card's `Uses:` against every other card's targets.
Two `Extends` on one ref make no edge unless both cards fence a verbatim `PATTERN.md` line for one entry ID;
an `Extends` against any other label, and a `Uses` against an `Extends` target, make one.

A dependency no ref shows, such as one card relying on figures an earlier card measures, is declared.
The card lists the earlier card's id under `**After:**`, as in `` - `3-measure-baseline` ``,
and a batcher never runs it ahead of that card.
An entry names a card before the card holding it (`after-card-unknown`, `after-card-not-earlier`).
A card whose `Intent:` names an earlier card, by its id or as `card N`, lists that card under `**After:**` (`dependency-undeclared`).
`lym loom insert-card` and `remove-card` rewrite the ids under `**After:**` as they rewrite every card id.
An entry naming the card `remove-card` drops stays as written, and `after-card-unknown` refuses it until the entry is dropped.

## Card types

| Type | Target list holds | Mechanical check | `ImpactSummary` |
|---|---|---|---|
| Create | new symbol(s)/file(s) | none — check nothing equivalent exists first | not required |
| Edit | existing symbol(s) | impact on the symbol changed; `caller-uncovered` for a re-signed member | required |
| Extends | existing symbol(s) or file(s) the card only adds to | `extends-overlap`, `extends-resign` | required |
| Delete | existing symbol(s) or whole file(s) | assert-no-callers, mechanically `caller-uncovered` for a member | required |
| Rename | existing symbol(s), `old -> new` pairs | the hub's structure-aware rename tool (`language.rename_tools`) + grep verify, never text or regex replace | not required |
| Move | existing symbol or whole file relocated | `git mv` + import fixup; destination stated in `Intent`, not the target list | not required |
| Prosa | file(s), no symbol target | none | not required |
| Custom | either | none — explicit escape hatch | as applicable |

A card with several labels runs each group's mechanical check against that group's own targets.
`Create`'s obligation is included.
The card carries one `ImpactSummary` across all its `Edit`, `Extends` and `Delete` groups.

Assert-no-callers is necessary, not sufficient:
interface satisfaction, dispatch-table registration, reflection and prose references
survive a delete or a rename without failing the build.
A rename also rewrites the symbol's own doc-comment opening to the new name, and the same grep pass verifies it.

A `Create` target under the worktree root's git-ignored `.scratch/` is a transient draft:
the card may remove it once read, and Weaver's `create-not-done` check skips it.
A target no glyph spells, such as a path whose directory holds a space, stays a plain path,
and Weaver's done-checks judge it by whether the path exists.
A card that renames or deletes what an earlier card targets never shares that card's batch.

## The shape classifier

A card's target, `Uses` and `Rename` entries are classified by shape alone, in this order:

1. A ref beginning `plan:` is a **handle**.
2. Otherwise a ref containing `#` is a **glyph**, the `unit#member` string.
   Quarry's `glyph` package defines it (`docs/glyph.md`).
3. Otherwise a ref holding `/` is a **path**.
   A ref whose final dot-segment is all-lowercase ASCII alphanumeric (`list.go`) is a **path** too.
4. Otherwise a ref with no `.` and no `/` is a **path**: an extensionless repository-root file such as `Makefile`.
5. Otherwise it is a **bare symbol** (`shedrecipe.Lookup`).

`language:` names a language row (`docs/languages/README.md`) by the row's name or by its glyph alphabet's name.
A plan without the key is of `none` in a hub that lists no language in `gate.languages`,
and in a worktree with no `gate.yaml`, inside a hub or outside one;
it is of `go` otherwise.
The row's glyph alphabet sets the plan's:
`go` reads refs in Go's glyph grammar;
`csharp`, the glyph alphabet of the `dotnet` row, which `dotnet` names too, reads them in C#'s, per `loom-plan-csharp-spec.md`;
`none`, like any row with no glyph alphabet, opts out of the alphabet and skips every glyph check.
The writer sets `csharp` when the code the cards change is C#.

A plan may change code of several languages, whichever of them `language:` names.
Each member glyph, and each `plan:` handle's body, is then read in its own language:

- a member whose unit is a source file is read in that file's language;
  a slash-free dotted unit that `language:` spells as a name, such as the Python module `app.rs`,
  is a source file only when a card names it as one;
- any other is read in the languages of the source files its card names, then in the plan's own,
  then in those of the source files the other cards name;
- a slash-free dotted unit, such as a namespace, is read first in a language whose units are no paths;
- a `Create` handle that several of these can read takes the first one its declaration head is source of.

A slash-free dotted self glyph, such as `Glyphchain.Sharp#`, is read in the plan's own language,
and also as a namespace or module of each language with dotted units whose source file its card names;
it is then no path on disk.

So a card that changes a member of another language names a source file of that language,
under `Uses` when the card does not change the file.

Two hard rules hold under every language with a glyph alphabet:

- `bare-symbol-target` — a bare symbol is refused under every card type;
  spell it as a glyph, copied from a quarry answer.
- `directory-target` — a slashed path with no extension names a directory;
  spell a package as its unit glyph (`internal/foo#`), and list a non-code directory's files.
  An extensionless file under a `root:` other than `.` is spelled as its file self glyph:
  repository-root-relative, as in `internal/foo/Makefile#`.

`internal/planparser` never resolves a ref:
existence of a path or self glyph is checked on disk at validation (`path-missing`),
and a member glyph's existence is `internal/planglyph`'s resolve pass.

**Known limitation:**
an unexported symbol whose final dot-segment is all-lowercase (`shedrecipe.lookup`) classifies as a path.
It surfaces as `path-missing`.
Write it as a glyph, or `//`-escape it when it is a path.

## Card path resolution: `root:` and `//`

The overview's optional `root: <worktree-relative-dir>` prefixes every path-shaped entry as `<root>/<path>`.
A path starting with `//` is always worktree-root-relative and takes no prefix: `//cmd/lym/main.go`.
`root: "."` leaves a path unchanged.
Glyphs, handles and bare symbols are never `root:`-joined.
A file self glyph is therefore worktree-relative under any `root:`.
Under `root: docs`, `docs/README.md#` names the file and `README.md#` names one at the worktree root.
The path `README.md` resolves to `docs/README.md`.

The parser normalizes each path once at parse time to a clean, worktree-relative, forward-slash path.
Then, under a language with a glyph alphabet, it turns a path with an extension or no `/` into its self glyph.
Examples are `list.go` → `internal/boardcli/list.go#` and `LICENSE` → `LICENSE#`.
A slashed extensionless path stays a path, for `directory-target` to judge.
The parser records each canonicalized entry's surface spelling in `Plan.SurfaceRefs`,
so a rewrite of the card files restores the bytes the card carried.
A single `/` prefix or a `..` segment is `card-path-malformed`.

## Rename and Move

A `Rename` card's sub-bullets are `` `old` -> `new` `` pairs, backtick-wrapped on both sides with one arrow;
both sides join the card's target list, `Old` then `New`.
A symbol pair's `Old` side is a glyph and its `New` side a `plan:` handle;
a file pair has a self glyph or path on both sides.

A `Move` card states its destination in `**Intent:**`; its target list holds only what is relocated.
The plan records no `Move` destination.
A later card naming the moved file at its new path therefore gets a false `path-missing`:
reorder the cards, or name the pre-move path.

A plan with any `Rename` group carries `## Rename mechanic` in `00-overview.md` (`rename-mechanic-missing`).
The section is reproduced verbatim from the stencil `loom-fragment-rename-mechanic`, which the plan writer's prompt carries.
That stencil is deployed as `loom/loom-fragment-rename-mechanic.md` under the hub's stencils directory, the Bolt checkout's `_lym/stencils/`.

A hub with an empty `language.rename_tools` list cannot run a symbol pair (`rename-tool-missing`).
Before a batch holding a symbol pair begins, each `language.rename_checks` command runs from the worktree root;
one that exits non-zero refuses the batch, naming the command and its output.
An empty `language.rename_checks` list runs no check.
With a rename tool listed, the batch then goes ahead with a warning that the tool was not checked.

## Plan: handles

A `plan:` handle is a plan-local draft spelling for a symbol that does not exist yet, so no quarry answer can name it.
It only has to be consistent within the plan, and quarry never sees it.

A `Create:` sub-bullet takes either a plain ref or the declaration form:

```markdown
**Create:**
- `plan:internal/boardcli#RowJSON` -> `type RowJSON struct`
- `plan:internal/boardcli#newRowJSON` -> `func newRowJSON(r Row) RowJSON`
```

The left token is the handle, `plan:<unit>#<member>`.
Its unit is the package directory, never a `.go` file (`handle-malformed`).
The right token is the declaration head, parsed as source and declaring exactly one symbol:
`type RowJSON struct`, `type Reader interface`, `func (c *Cache) Get(k string) (Row, bool)` with its receiver.
A placeholder body such as `struct{...}`, or a head declaring several symbols, is `handle-name-failed`.
Once bound, the bullet collapses to the plain `` - `<glyph>` `` form.

A symbol `Rename` pair's `New` side is a handle whose declaration is derived from the resolved `Old` side,
so it needs no head.
It keeps the `Old` side's unit and owner (`rename-not-a-rename`).
A member whose owner is renamed on the same card stands under the owner's new name:
`shop#Cart` -> `plan:shop#Basket` beside `shop#Cart.Add` -> `plan:shop#Basket.Put`.
It may stand under that name too when an earlier card renames the owner, never when only a later one does.
The `Old` side must resolve against the tree before any card runs.
A plan therefore cannot rename a symbol it creates:
give the `Create` target its final name (`rename-old-unresolved`).

Every handle a card references is declared once, by a `Create` bullet or a `Rename` `New` side
(`handle-dangling`, `handle-collision`); a declared handle no card references is valid.
The handle checks run under every `language:`, `none` included.

Once a handle binds to a real glyph, `planparser.RewriteRefs` rewrites it across every card file,
and `planparser.AppendAmendment` logs the substitution in `amendments.md`.
`index-file-mismatch` exempts that file, like `00-overview.md`.
No card author writes either.

## Numbering and commit subject

Cards are numbered flat across the plan, from the overview's `first_card:` (default `1`) upward with no gap.
The file prefix `NN` (zero-padded) equals the heading `N`.

A card is inserted or removed with `lym loom insert-card` or `lym loom remove-card`.
The verbs move every later card by one in file prefix, heading, explicit `Commit:` prefix and Card Index number.
They rewrite every card id naming a moved card, `<N>-<slug>` or `<NN>-<slug>`.
They rewrite every bare reference naming one too, such as `card N`, `cards N–M`, `cards N to M` or a list of these.
In a table column headed `Card` or `Cards`, a cell that holds only numbers is such a reference.
All are read against the numbering before the call.
A bare reference naming the removed card has no faithful rewrite.
Neither has a range the inserted or removed card falls inside.
The verbs leave both as they are and report their lines.
They do the same with a reference that wraps across a line break,
and with a table cell whose changed number may or may not name a card.
Such a cell holds a number beside other text in a card column, a number under another header that says card,
or nothing but one or more numbers under any other header.
They also leave and report a reference in a Card Index line's intent.
They do so for a reference with `to`, `through` or `thru` after the singular `card`, since a count may follow the word,
and for one carried on by a joiner they do not read, such as `..` or `up to`.
A card id naming a moved card is rewritten and listed under `rewritten_refs`.
One naming the removed card is left as it is and is not listed.
`prose_mentions` holds bare references and such table cells only.

Once a batch has begun, the verbs leave the references in frozen plan text as they are.
Frozen are each done card's file (`done-card-edited`) and `00-overview.md` outside its Card Index (`overview-frame-edited`).
A reference there keeps the numbering it was written with, which is older than the numbering before the call
when an earlier call already renumbered, so a card id's slug, not its number, names the card.
The verbs list under `frozen_mentions` each line whose references the call would otherwise have rewritten or reported,
so a line an earlier call left stale can be missing, and no one edits it.

The default commit subject is `N: <name>`, from the heading.
An explicit `**Commit:**` must start with the card's `N: ` (`commit-subject-mismatch`).
The `N:` subjects are the resume trail:
a fresh session reads from `git log` which card the last one reached,
and a half-done card restarts from a clean tree.

## Pattern-Departure trailer

Weaver's implementer or a gate fixer records each departure from a card as one trailer line.
A departure is a change of the card's way because a PATTERN entry forbids it.
The line goes in the departing commit's body, in the commit message's last paragraph, where git reads trailers:
`Pattern-Departure: <PATTERN-entry-id> — <what differs from the card and why>`.
The overview's `## PATTERN changes` can declare an entry changed.
A departure from such an entry cites the declared new text, never the old.
When Weaver records a batch, it fills the digest's `departures` from the trailers of the batch's own non-merge first-parent commits.
Code-Review reads them in the commit messages of its range.

## verify model

The hub's tests run through `lym gate test`.
It runs the numbered tiers `gate.yaml` declares over a scope lym computes.
A gate key names a site's tiers and scope, `card`, `diff` or `all`.
A Go site runs `lym gate test --wait --gate <key>`; an agent's card and batch calls carry no `--wait`.
The `card` key runs per card and once per batch, over the cards' packages alone;
`weave` once for the whole plan;
`finalize` at Finalize.
The plan writer and reviewer get the hub's tiers and gate keys in their prompts,
so a plan names no gate, tier list or target list.

- **Per card.** The implementer runs `lym gate test --gate card --card <card id>`.
  The call computes the card's packages from the plan and runs every tier the key lists over them alone.
  It also runs tier1 over the packages where the change edits a test file and that hold tier1 tests, unless the key lists tier1 or a tier that covers it.
  It then runs the `//lym:guard` tests of the tiers the key lists, and the lints the key lists.
  A higher tier's `//lym:guard` tests wait for the plan's gate.
  It does not test the rest of the module,
  or the tiers the key leaves out, tier1 aside over those packages,
  and a passing call names the declared tiers it did not run.
- **Per batch.** The implementer runs `lym gate test --gate card` again after its last card.
  The call carries one `--card <card id>` per card of the batch, so it runs every card's packages together.
- **Per plan.** The gate `weaver.verify_gate` names, `weave` by default, runs after the last batch.
  It runs the packages that depend on the cards' packages, every `//lym:guard` test,
  and the `//lym:seam` tests over the structs of the packages the change edits.
  Weaver sends a failure that survives a rerun to a cold verify fixer and runs the gate again,
  unless no source edit can fix it or only budget findings stand.
- Tier 3 tests drive a real LLM or a real desktop session, and no gate runs them,
  unless the hub sets `gate.tiers.tier3.billed` to false, which makes tier 3 an ordinary tier.

Finalize runs its own gate key whenever the tree differs from the last verified tree, or the gate config declares something else for the key than it did at that pass.
A key whose `gate.gates.<key>.reuse` is false always runs.
`internal/verifytree` records that tree.
On a failure it runs the merge fixer before anything lands.
Both halt Stuck on a dirty tree.

The per-card **`**Verify:**`** field is the rare escape hatch for a check no gate expresses.
Examples are a CLI smoke test or a targeted higher-tier scenario.
With `tent.gates` on, a line of `lym gate test`, `red-first` and `card-verify` calls alone, joined by `&&`,
with no `-C`, `--dir`, comment or shell expansion, runs outside every tent,
and any other line runs in one tent, which holds no `lym` and only the programs the hub's policy opens.
A `**Verify:**` line that tests is one `lym gate test --wait` call with a gate key or a tier list and a scope form.
An example is `lym gate test --wait --tier 1 --card <card id>`.
It is never a raw test command or a target list.
One pair of backticks around the whole value is not part of the command.
The overview's `## verify:` section is accepted and ignored (`plan-verify-retired`).

## Card granularity

One card per independently reviewable unit, never one card per symbol.
A private supporting type or a constructor inseparable from its type goes on the card of the symbol it serves,
and so does a helper serving one surface.
A symbol of a module's public surface, or one reused across packages, gets its own card.

A card whose `**Intent:**` covers every instance of one kind across the repository lists every file holding one.
Its Intent names the repository search that found them, so a reviewer can re-run it to prove the list complete.

Removing a symbol's last caller and deleting the symbol are separate cards:
each caller's `Edit` card, then one `Delete`.

A docstring is never a card of its own:
the `Create`, `Edit` or `Rename` card that touches a symbol writes its doc comment.
`docs/reference/code-comment-conventions.md` states the rules.
`Prosa` is for documentation with no single-symbol owner:
design docs, `docs/architecture/overview.md`, a `doc.go` header no code change triggers, a comment sweep.

## Worked example

A plan for a fictional task, "add a `--json` flag to `lym board list`".
It is modelled on the fixture `internal/planparser/testdata/goodplan`.
It uses every type label but `Extends`.
It shows a multi-label card (card 2), `root:` with `//`-escaped entries, and a pinned `Commit:` and `Verify:`.
It also has a `Rename` card with its `## Rename mechanic`.

`_lym/plan/00-overview.md`:

```markdown
---
format: 5
root: internal/boardcli
language: go
---

# Plan: add --json to `lym board list`

Add a `--json` output mode to `lym board list`.
It emits one JSON object per row via the `internal/output` envelope.
Tests and help text are updated, and the row mapper is relocated ahead of a later extraction.

## Card Index

1 — json-row-type — define the RowJSON struct
2 — json-flag — add the --json bool flag and wire list.go
3 — json-emission — marshal each row through output.Ok when --json is set
4 — legacy-rows-delete — remove the superseded legacy row-conversion file
5 — rowmapper-rename — rename the row mapper ahead of a later extraction
6 — helppins-move — relocate the pinned help-tree fixture
7 — json-docs — update the package doc comment and the standalone docs page

## Shared Decisions

### Decision: json-envelope-reuse

- **Decision:** `--json` marshals each row through the existing `internal/output.Ok` envelope.
  No new envelope type is introduced.
- **Rationale:** one JSON emission path for the whole CLI;
  a second envelope shape would fork behavior for no gain.
- **Applies to:** all cards

## Rename mechanic

<the section the stencil loom-fragment-rename-mechanic holds, verbatim>
```

`_lym/plan/01-json-row-type.md`:

```markdown
# Card 1 — json-row-type

**Create:**
- `plan:internal/boardcli#RowJSON` -> `type RowJSON struct`

**Intent:** Define the `RowJSON` struct carrying the list command's existing table columns as JSON-taggable fields.

**Commit:** `1: json-row-type`
**Verify:** lym gate test --wait --tier 0 --card 1-json-row-type
```

`_lym/plan/02-json-flag.md`:

```markdown
# Card 2 — json-flag

**Edit:**
- `internal/boardcli#newListCmd`

**Create:**
- `list_json_test.go`

**Uses:**
- `//internal/output/envelope.go`

**Intent:** Add the `--json` bool flag to `newListCmd`.
Branch its row output between the table writer and the JSON path.
`list_json_test.go` is tier0.

**ImpactSummary:** Adds a --json flag to the list command and branches its row-emission path on it.
```

`_lym/plan/03-json-emission.md`:

```markdown
# Card 3 — json-emission

**Custom:**
- `internal/output#emitJSON`
- `//internal/output/emit.go`

**Uses:**
- `list.go`

**Intent:** Introduce `emitJSON`, a new helper in a new file.
It marshals each row through `output.Ok` when `--json` is set.
```

`_lym/plan/04-legacy-rows-delete.md`:

```markdown
# Card 4 — legacy-rows-delete

**Delete:**
- `//internal/boardengine/legacyrows.go`

**Intent:** Remove the legacy per-row conversion helper, which the JSON path supersedes.

**ImpactSummary:** Deletes the legacy row-conversion file; no remaining callers reference it.
```

`_lym/plan/05-rowmapper-rename.md`:

```markdown
# Card 5 — rowmapper-rename

**Rename:**
- `internal/boardengine#MapRow` -> `plan:internal/boardengine#MapRowJSON`
- `//internal/boardengine/rows.go` -> `//internal/boardengine/rowsjson.go`

**Intent:** Rename the row mapper and its file to make the JSON-oriented behavior explicit ahead of a later extraction.
```

`_lym/plan/06-helppins-move.md`:

```markdown
# Card 6 — helppins-move

**Move:**
- `//cmd/lym/helppins.go`

**Intent:** Relocate the pinned help-tree fixture to `//cmd/lym/helptree/helppins.go`.
This happens ahead of the CLI help-tree split and changes no behavior in this card.
```

`_lym/plan/07-json-docs.md`:

```markdown
# Card 7 — json-docs

**Prosa:**
- `doc.go`
- `//docs/boardcli-json.md`

**Intent:** Update the package doc comment and the standalone docs page describing `--json` output.
```

Under `root: internal/boardcli`, `list.go`, `doc.go` and `list_json_test.go` resolve to `internal/boardcli/…`.
They canonicalize to their file self glyphs, and the `//` entries stay worktree-root-relative.
The glyphs are copied from quarry answers and pass through unchanged.
Card 5's `New` side is a handle, because the renamed symbol does not exist until the rename lands.

## Related

- [implementer-spec.md](implementer-spec.md) and `internal/weaverengine`'s package documentation:
  the module that executes this format.
- `contracts/stencils/loom/loom-template-plan.md` and the plan-format blocks it includes — what `Plan-Write` reads.
