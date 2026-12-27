# Do quarry and its glyphs work, and are they worth it

```yaml
date: 2026-12-27
commit: e94c65940
by: quarry-glyph-evaluation, darn writer, Claude Opus 5.6
status: open
outcome: >-
  open; fault 3 is acted on: the plan check names the files quarry could not read whole
  when a member is not found, and tells of a `Create` it cannot verify;
  fault 6 is acted on: `lym quarry` takes an absolute path inside the worktree;
  fault 8 is acted on: the plan check lists the neighbours of a misspelled Python or C# name; the other faults stand.
```

The study reads quarry v0.8.1, the version this repository pins.
A glyph is quarry's name for a declaration, written `unit#member`.

## Answers

1. **Are the answers correct?**
   Yes for Go, Python, TypeScript and Rust: all 800 checked declarations are listed and resolve to themselves.
   The one fault there is a Go line range that starts a line early after a trailing comment.
   Not for C# with conditional compilation:
   one `#if` can make quarry lose the rest of a file without saying so in `resolve`.
2. **Do the plan checks catch real faults?**
   Yes, but they rarely meet a wrong name.
   In the 40 sampled runs the checks flagged 24 names that could be judged: 19 rightly, 4 wrongly in effect,
   and 1 rightly but with a misleading text.
   No wrong glyph was found to have reached an implementer.
   Every landed run with a plan is in Go, so for the other four languages only hand-written plans speak:
   there the check stopped 5 of 5 wrong names and passed 5 of 5 right ones per language.
3. **Do agents use it?**
   Plan writers do; nobody else does.
   They made 171 of the 180 `lym quarry` commands, and still ran five times as many `grep` commands.
   Few calls fail: 14 of 180 answers held an error, 10 of them for an absolute path.
4. **Are glyphs worth it against plain paths?**
   The records cannot tell.
   Every Go plan uses glyphs, so there is no run with plain paths to compare with.
   They show that glyphs cost little and that the checks find real slips, not that results are better.
   A trial that could tell is proposed below.
5. **Is it fast, and does it fail clearly?**
   It is fast: under 0.3 s for every verb except `glyphs` over the whole repository, which takes about 3.6 s.
   It does not fail clearly: `resolve` answers `not_found` for a declaration in a file quarry could not read whole,
   the same answer as for a name that does not exist.

## Faults, worst first

Faults 1, 2, 4, 5 and 7 are in quarry itself; 3, 6 and 8 are in this repository.

### 1. C#: one `#if` can drop every later declaration of a file

`#if` blocks that split a statement, such as an `else if` between `#if` and `#endif`,
can make the parser give up on the rest of the type.

- In Newtonsoft.Json (`52fa3aef1f2c`), 67 of 951 `.cs` files are marked incomplete,
  38 of them among the 242 of the main library.
- `JsonTextReader.cs` lists 34 glyphs, and 105 with its directives removed.
  The class ends at line 244 instead of 2660.
  With only the `#if` block at line 209 kept, it lists 36.
- `JValue.cs` lists 27 instead of 68, with the block at line 332 alone.
- `DictionaryWrapper.cs` lists 27 instead of 48, with the block at line 246 alone.
  It also gives a nested struct the wrong owner, as a top-level type.

Reproduce, in a clone of Newtonsoft.Json at that commit:

```sh
quarry resolve 'Newtonsoft.Json#JsonTextReader.ReadAsBytes()' --root .   # declared at line 497
quarry resolve 'Newtonsoft.Json#JsonTextReader.Close()' --root .         # declared at line 2601
```

Both answer `not_found` with `"unit": "found"`.
Small hand-written files with the same kind of block are marked incomplete but keep all their glyphs,
so the loss needs a longer file; the smallest cut found still had over 200 lines.
Eight Schema sample files that start with `#pragma` and hold no `#if` are incomplete too, for a cause not found.

### 2. `resolve` does not say that the file was read only in part

`glyphs` lists such a file under `incomplete`, and `toc` marks it `lossy` or gives the error.
`resolve` says nothing, in every language.

Reproduce: put `func Before() {}`, `func Half( {` and `func After() {}` in a Go file.
`resolve` on `After` answers `not_found` with `"unit": "found"`.
A Go file in Latin-1 answers the same for every name in it.

### 3. The plan check calls such a name misspelled

This was read from the code, not run as a plan.
`resolveVerdict` in `internal/planglyph/resolve.go` turns every `not_found` into a missing glyph,
and the finding then says to check for a misspelled member.
So a plan that names a real C# method lost to fault 1 is refused with a wrong reason,
and a `Create` of a method that exists is let through.
Only `glyphlessFile` in `internal/planglyph/index.go` reads whether a file is lossy.

Reproduce: write a plan that edits `Newtonsoft.Json#JsonTextReader.Close()` in that clone.

### 4. TypeScript: a type alias and a function of one name cannot be named

`type Post = ...` beside `function Post(...)` is legal TypeScript and common in React code.
quarry answers `ambiguous`, as `docs/glyph.md` there says it should.
An `interface` beside a `const` of one name answers `multipart`, which is accepted.
By the code of `resolveVerdict`, a plan that names an ambiguous TypeScript glyph is refused,
with no spelling that passes; this was not run as a plan.

Reproduce in TanStack query (`ece0b548e54a`):
`quarry resolve 'examples/react/eslint-legacy/src/index.tsx#Post' --root .`.
Of the 66 glyphs that repository declares more than once, 60 were drawn: 4 answer `ambiguous`, 56 `multipart`.

### 5. Go and C#: a trailing comment is taken as the next declaration's lead

```go
const (
	alpha = 1 // the first
	beta  = 2
)
```

`beta` gets the range from the line of `alpha` to its own line.
The same happens for two `var` lines and for C# members.
`CommentBlockAbove` in quarry's `internal/engine/nodes.go` accepts any comment on the line above.
The effect is small: `lym quarry move` refuses to move such a declaration, saying it shares a line with another.
It was met only in the hand-written files, never among the 164 other Go declarations checked.

### 6. An absolute path inside the repository is refused as outside it

`lym quarry glyphs "$PWD/internal/quarrycli"` answers `target outside repository`.
This is the most common error agents met, 10 times in the sampled runs.
The help asks for a repository-relative path, but the error does not.

### 7. C#: a record's primary constructor has no glyph

`docs/glyph.md` in quarry lists primary constructors among the C# declarations.
A class gets one; `public record Price(decimal Amount, string Currency)` gets its properties but no constructor.
Either the table or the code is wrong.
All 5 records with a primary constructor in the sample lack it.

### 8. The plan check gives no neighbours for some misspelled names

A finding for a misspelled Go name lists the members beside it, and so do the TypeScript and Rust ones.
It lists none for a misspelled top-level Python name (`shop.cart#plane` for `plain`),
nor for a C# type written without its arity (`Renderer` for `Renderer<>`).

## Question 1: how correctness was checked

200 declarations per language were checked, by the same checks:
the glyph is listed with the right owner, first line, last line and, for C#, parameter count,
and `resolve` on it returns that declaration.

**Sample.**
All declarations of a hand-marked file set per language, 35 to 45 each, covering the special forms:
Go build-tag twins, methods on generic types, constant groups and `init`; C# partial types, overloads, records,
explicit interface members and local functions; Python decorators, overload stubs and nested functions;
TypeScript overloads, `.tsx` components and default exports; Rust traits, macros and `#[cfg]` twins.
Then up to 40 from the sandbox hub, and the rest from one public repository, or this one for Go.
These were drawn up to 8 per kind of declaration, rarest first, then evenly.
The sandbox holds little Python, TypeScript and Rust, so those lean on the public repository.

**Reference readers.**
Go's own parser, Microsoft's Go port of the TypeScript compiler, and `rustc`'s syntax tree.
Python and C# were read by scanners written for the study and checked against the hand-marked files,
so those two have a weaker judge than the other three.

| Language | Hand-marked | Sandbox | Other source | Real faults |
| --- | --- | --- | --- | --- |
| Go | 36 | 40 | 124, this repository | 7 early first lines (fault 5) |
| C# | 45 | 40 | 115, Newtonsoft.Json | 6 from `#if` (1), 5 record constructors (7), 21 early first lines (5) |
| Python | 38 | 21 | 141, click `fb0a8e1a6283` | none |
| TypeScript | 38 | 3 | 159, TanStack query | none |
| Rust | 35 | 5 | 160, serde `8efca9250535` | none |

The early first lines all come from the hand-marked files, whose trailing markers provoke fault 5.
16 further differences are put down to the study's own checker and not counted:
1 multi-line decorator in Python, 12 multi-line attributes in Rust and 3 class constructors in C#.
Of the 12 Rust ones, three were compared by eye, and the rest have the same form.

No Go, Python, TypeScript or Rust file in the sources read was incomplete.

**Left out by design**, so no fault:
Go struct fields, Python module and class assignments, TypeScript object-literal and computed names,
Rust enum variants and fields, C# locals, `.pyi` files and symlinked files.
A file whose name the alphabet cannot spell, such as `my-tool.py` or `my file.ts`,
gets no glyph and is marked incomplete.

## Question 2: what the plan checks stopped

**Sample.**
118 archived runs since 2026-11-01 hold a plan and 87 of them landed.
40 were drawn, evenly spaced by archive time.
All 40 declare Go; no landed run with a plan is in C#, Python, TypeScript or Rust.
The archive keeps findings only where a repair of the plan was needed, in 14 of the 40.
16 of the 40 still have session transcripts, and those show every check the agents ran:
141 checks, 25 with a blocking finding.
A finding in the other 24 runs may therefore have gone unseen.

Most blocking findings concern the plan's form, such as an unlisted `doc.go` or a missing field, not a glyph.
The glyph findings, each compared with the code of that day and the plan as it ended:

| Finding | Names | Runs | Judgement |
| --- | --- | --- | --- |
| `create-already-exists` | 6 | 3 | Right. An earlier part of the work had built the name, and the plan was then changed |
| `caller-uncovered` | 3 | 3 | Right. The caller exists at the line named |
| `glyph-not-found` | 1 | 1 | Right. `lymnet/farmserve#TestRun` was declared in the external test package |
| `glyph-not-found` | 1 | 1 | Right, wrong text: `internal/beamcli_test#` names a test package, which has no glyph, not a member |
| `handle-malformed`, `handle-name-failed` | 2 | 2 | Right. The declaration line did not parse |
| `delete-not-done` | 1 | 1 | Right. The helper was still there after the work |
| `later-target-removed` | 6 | 1 | Right. Names a later part needed were gone, with no rename reported |
| `create-not-done` | 4 | 1 | Wrong in effect, see below |

A `handle-dangling` finding followed from the malformed line, and `redundant-file-target` is a rule of form;
neither is counted among the 24 names above.
Both `glyph-not-found` names came up in a plan reviewer's check, not in the plan writer's own.

The 4 `create-not-done` names are `BridgeSender.Send`, `BridgeSender.SettleAccepted`, `BridgePoll.Run`
and `BridgePoll.Wake` in `internal/slackengine`.
`BridgeSender` is a test alias of `bridgeSender`, and quarry spells a method by its written receiver.
The methods were found under the unexported name, and the code that landed writes the alias as receiver.

No implementer report in the 40 runs says that a glyph in its plan was wrong.
That is a search of 338 report files by wording, so a silent workaround would be missed.

**Hand-written plans.**
Ten per language over the hand-marked files, five right and five with one wrong name:
a misspelling, a wrong unit or owner, a wrong form, and a `Create` of what exists.

| Language | Right plans passed | Wrong names stopped |
| --- | --- | --- |
| Go, C#, Python, TypeScript, Rust | 5 of 5 each | 5 of 5 each |

These files hold no `#if` that breaks a file, so they do not meet fault 1.

## Question 3: how agents use quarry

Counted from the transcripts of the 16 sampled runs that still have them:
983 files and 27,798 tool calls, all in Go work.

| Role | `lym quarry` commands | `grep` commands | of those, for a declaration |
| --- | --- | --- | --- |
| Plan writers | 171 | 937 | 341 |
| Plan reviewers | 5 | 1,239 | 535 |
| Implementers | 3 | 1,411 | 692 |
| Code reviewers and fixers | 0 | 746 | 249 |
| Others | 1 | 854 | 350 |

- 15 of the 16 runs call quarry at least once.
- `glyphs` alone is in 92 commands and `resolve` alone in 77; `toc` is called twice and `expand` once.
- 160 of the 180 commands pipe the answer into a filter; the median output is 1,927 characters.
- 14 answers held an error: 10 for an absolute path (fault 6), 1 for a wrong working directory,
  and 3 whose cause was not read out.
- 16 answers held a `not_found`, for 27 glyphs.
  Those are checks doing their job, since a writer also asks whether a name is free.

So quarry serves as the place to copy a glyph from.
To find code, agents of every role use `grep` and read the file.

## Question 4: worth against plain paths

What the records show:

- **Wrong names.** The checks stopped the names in the table under question 2, such as a declaration
  that exists already or a caller nobody was to change.
  A plain path carries no member name, so a check could not have found these from paths alone.
- **Turns.** quarry commands are 0.6% of all tool calls and 6% of the plan writers' calls.
- **Cost.** The priced sessions of 34 sampled runs cost 62.64 USD per run on average,
  15.42 USD of it for the plan writer.
  Some sessions have no price, so both are low.
  How much of the plan writer's share glyphs cause cannot be separated.
- **Earlier measurements.** The four [glyph audits](../glyph/glyph-audit-2026-10-17/report.md) found no gain
  from handing implementers resolved glyphs up front, and that was removed.
  They did not test glyphs in the plan itself.

The expectation that glyphs give better results is neither supported nor refuted.
The benefit seen is in checking, and it is real but infrequent.

**A trial that could tell.**
Take 10 landed Go tasks and write each plan twice from the commit before it landed,
once with glyphs and once with file paths and names in prose.
Count the wrong names in each plan against the code, and the writer's turns and cost.
That is 20 plan sessions, about 310 USD at the mean above.
Carrying the same 20 plans through to finished code would show the implementers' turns too,
at about 1,250 USD, and is worth it only if the first part shows a difference.

## Question 5: speed and failure

Each verb was run 5 times per target on this repository, on a machine with 12 threads and a load of 16 to 20.
Times are seconds of wall clock for the whole `lym quarry` command.

| Verb | Target | Median | Slowest |
| --- | --- | --- | --- |
| `glyphs` | `internal/quarrycli`, 11 files | 0.05 | 0.07 |
| `glyphs` | `internal/loomcli`, 233 files | 0.19 | 0.21 |
| `glyphs` | whole repository | 3.64 | 4.34 |
| `toc` | `internal/quarrycli` | 0.04 | 0.05 |
| `toc` | `internal/loomcli` | 0.17 | 0.21 |
| `toc` | repository root | 0.05 | 0.06 |
| `resolve` | one glyph in `internal/quarrycli` | 0.04 | 0.05 |
| `resolve` | one glyph in `internal/loomcli` | 0.20 | 0.28 |
| `resolve` | one glyph in `cmd/lym` | 0.07 | 0.12 |
| `expand` | `internal/planglyph#Repo` | 0.06 | 0.08 |
| `expand` | `internal/planindex#Finding` | 0.03 | 0.03 |

`glyphs` over the whole repository prints 9.9 MB, or 4.8 MB with `--text`, which no agent can read unfiltered.

What an agent sees for a file quarry cannot read:

| File | `glyphs` | `toc` | `resolve` |
| --- | --- | --- | --- |
| Does not parse | the glyphs it could read, and the file under `incomplete` | `lossy` | `not_found` for a lost name |
| Not UTF-8 (Latin-1, UTF-16) | no glyphs, the file under `incomplete` | `not valid UTF-8` | `not_found` |
| Unread language (`.java`, `.js`, `.jsx`, `.pyi`) | nothing at all | the bare file name | `not_found`, but the file itself is found |
| Name the alphabet cannot spell | no glyphs, the file under `incomplete` | `lossy` | `not_found`, or a refusal naming the bad character |

A broken function costs different things by language:
in the test files, Python kept every glyph, while Go, TypeScript and Rust lost those after the broken line.
C# kept them all but read the broken method as a property.
For an unread language `glyphs` does not say that it skipped anything.
