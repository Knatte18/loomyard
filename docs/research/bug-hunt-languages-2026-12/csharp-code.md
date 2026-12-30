# Faults in how lym reads and reasons about C# code

```yaml
date: 2026-12-29
commit: 8a7145341
by: hunt-csharp-code, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; quarry v0.8.2, which lym now pins, gives each C# operator a glyph of its own and brings the two fixes that needed a newer pin;
  the other three faults in quarry stand, and this outcome does not follow the seventeen filed faults.
```

This is a hunt for faults in how lym looks up C# names, checks plans over C#, treats C# paths, moves C# code, picks and judges C# tests, and is set up for C#.
Six readers each took one area and drafted tests that assert the right behaviour; the writer ran them and judged each failure.
A fault counts as shown when such a test failed for the claimed reason on the commit above, beside a control that passed.
The tests of the gate and of red-first ran the real .NET SDK 10.0.116 with NUnit 4.3.2 and xUnit 2.9.3, over small projects in temporary directories.
None is kept in the tree; the notes hold them with their output.
How lym restores, builds and runs C# projects is the subject of another hunt.

The worst faults let broken code pass.
A change reached through a global using, a top-level `Program.cs`, a delegate or a Razor file selects no test at a card or diff gate.
A failing test never runs when its project is missing from the solution, and one missing from `all_targets` runs at no whole gate, the landing's included.
Red-first is the weakest part: of seven ordinary shapes tried with the real SDK beside three controls, six got the wrong answer.
Modern C# is the other pattern: C# 14 syntax, primary constructors and partial members are where the lookup and the move go wrong.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
"Other languages" is by reading, except where it says shown.

| Slug | Fault | Place | Other languages |
| --- | --- | --- | --- |
| `dotnet-all-targets-misses-new` | A new test project that `all_targets` does not list runs at no whole gate, and no line says so. | `gatecli/tiers.go` | TypeScript, Python |
| `dotnet-project-outside-solution` | A failing test in a project outside the solution passes: the build skips the project, and `dotnet test --no-build` runs nothing and exits 0. | `gatecli/tierrun.go`, `gatecli/notestnotice.go` | TypeScript, in part |
| `cs-scope-misses-dependents` | A change behind a `global using static`, a global alias, a top-level `Program.cs`, a delegate, a Razor component or a `[SetUpFixture]` selects no test. | `dotnetimpact/narrow.go`, `source.go`, `derive.go` | none |
| `delete-check-misses-unread` | A Delete card passes its done-check while the member still stands in a file that was read only in part. | `planglyph/donecheck.go` | all, mostly Python |
| `cs-red-first-missing-helper` | A test that only lacks a new helper of a test support project counts as red, so a test that shows no bug is taken as proof. | `gatecli/redfirstdotnet.go` | Go |
| `cs-red-first-fixture-args` | A test of an NUnit fixture with arguments is never run on the base, and the check passes. | `dotnetimpact/changedtests.go` | none |
| `fix-cap-misses-cs-tests` | A landing fixer's change to a test in `MyApp.Test`, `MyApp.Specs` or `Tests.MyApp`, or to a snapshot file, gets no review. | `langtable/languages.yaml`, `landingshed/fixcap.go` | TypeScript, Python |
| `run-paths-drop-touches` | A started run whose plan also names a file by path loses its task's `touches`, so an overlapping task looks independent. | `hubboard/runpaths.go` | Python |
| `move-cuts-primary-constructor` | `lym quarry move` takes a class's header line along with its primary constructor, and a record's closing line along with its last parameter. | `quarrycli/move.go` | none |
| `cs-red-first-display-name` | A red xUnit test with a display name or type parameters is not recognised, and the run stops for good. | `gatecli/redfirstdotnet.go` | none |
| `cs-red-first-one-project` | A true fix is refused when the tests stand in the project of the code, since the base keeps the fix. | `gatecli/redfirstdotnet.go` | none |
| `cs-red-first-data-row` | A fix proved by a new row in a `[TestCaseSource]` or `[MemberData]` member is held as having no test. | `dotnetimpact/changedtests.go` | Python, a stated bound; Go |
| `cs-rename-adds-arity` | A Rename that makes a type or method generic passes the plan gate as a rename onto itself, which no edit can finish. | `planglyph/handle.go` | none |
| `cs-member-per-if-branch` | A member declared once per `#if` branch cannot be named in a plan, and a Create of it never finishes. | `planglyph/buildenv.go` | Python and Rust, shown by their hunts |
| `cs-partial-type-rename` | A partial type cannot be renamed, and the message says it did not resolve. | `planglyph/handle.go` | Python, shown by its hunt; TypeScript |
| `cs-type-name-in-two-projects` | A type name that two projects share is refused, and no message says to name the file instead. | `planglyph/resolve.go`, `planglyph/create.go` | none |
| `rewrite-takes-bom-generated` | `lym rewrite` takes a generated file for source when a byte order mark stands before its mark. | `rewriteengine/divide.go` | all |

The scoper fault was shown on the derivation alone, which answered that no test class names the change.
For the display name, xUnit was run for real and MSTest only through a made-up failure report.

## Faults in quarry

lym pins quarry v0.8.1.
The tests ran against that version, and the newest `main`, `9f22aee`, was then run by its own command over the same shapes.
All four stand on `main` too.

- **C# 14 syntax hides the members below it.**
  After a method that holds `p?.T = "a"`, every later member of the class is missing, and the method itself is listed as a field.
  After an `extension(string s) { ... }` block, every later member of the static class is missing.
  A plan cannot name them, a Create of the method never finishes, and `delete-check-misses-unread` follows from it.
  The cause is the pinned C# grammar in `internal/engine/treesitter`.
  The second parse that `main` makes for a file with `#if` could blank these forms the same way.
- **Partial properties, indexers, events and constructors answer `ambiguous`.**
  Only types and methods are marked as partial in `internal/engine/csharp.go`.
  A plan that edits the property of a source-generated view model is refused, and a Create of one never finishes.
  The fix is to mark the other member kinds too.
- **An enum member cannot be created or renamed in a plan.**
  `Blue` and `Blue = 2` do not parse as heads, since `internal/engine/name.go` wraps every C# head in a class.
  A Rename fails too, on the head lym derives.
  The false head `int Blue` is accepted, and an Edit of the whole enum works as well.
  The fix is to try an enum around the head.
- **Two C# operators share a glyph with another.**
  `operator +=(Vec b)` is listed as `operator +(Vec)`,
  and an explicit interface operator gets the glyph of the ordinary one beside it.

These need only a newer pin:

- A comment after an opening brace, or after the field above, is taken for the next member's.
  `lym quarry move` of the first method below `{ // members` then takes the class's brace along.
  `main` gives the right lines.
- By its commits, `main` also finds declarations that an `#if` block hid, and accepts generic names such as `Single<T>`.

A member of a Razor `@code` block has no glyph, which is by design.
The plan gate then says that the member is misspelled; naming the `.razor` file by its path works.

## Shown and not filed

- A test method whose line endings alone changed counts as changed for red-first.
  It does harm only when an old test of that file also fails on the base.

## Read and not shown

- The guide `docs/languages/dotnet-hub.md` does not name `lenses.lens_set: csharp` or `language.skills`.
  A hub set up by it alone gives its writers no C# rules, and its example fan drops the `numerics` lens of the C# set.
  The languages page names the two keys, in its section on a further language.
- The guide's timing tier sets `counter: vstest` for `dotnet run`, so each pass would carry the notice that no test ran.
- The scribe plugin's C# rules tell an agent to run `dotnet test`, which the guide has the hub refuse.
- `Assert.Skip(` of xUnit v3 is not among the words that mark a skipped test for the cap on a landing's fixer.

## Tried without a fault

By a run:

- Removal of unused `using` directives: one that only a doc comment's `cref` needs, and one that only one of two target frameworks needs.
  Both stayed in the file.
- Red-first over a `[TestCase]` with a `TestName`, and plain red and green tests in NUnit and xUnit.
- A plan over a file with a byte order mark and CRLF, a Razor file by path, a Razor component's code-behind,
  a file of top-level statements, a file of global usings and a root `.props` file.
- Rename of a method and of a type in one file, Create of a field, and Edit of an enum member and a partial method.
- Test selection through a `using static` in the test's own file.
- Listing of nested and generic types, records, delegates, multi-name fields and events, finalizers, static constructors,
  `ref`, `scoped` and `params` parameters, tuples, pointers, escaped and non-ASCII names, and raw strings.

By reading:

- The C# lexer over raw, verbatim and interpolated strings, nested holes, char literals and `#if` branches.
- Test classes that inherit from an abstract base, nested and partial test classes, and attributes derived from `Fact`.
- Moves of attributes over several lines, CRLF files and files with no newline at the end; `lym quarry reencode` from Windows-1252 and UTF-16.
- The comment reader that `lym rewrite` uses, and the comment lint and file-length rule, which read Go alone.
- Drift detection, which runs the hub's own commands and reads no C#.
- Batch overlap: a C# glyph and a file path do not count as overlapping, which a test in the tree pins, and no batches were found to run side by side.
- A shared build that fails or times out, and a repository with no .NET code yet.

## Not tried

- The guide as one walk on a real hub from an empty repository.
  `lym config preset` has no C# preset, and a run may not write a hub's config, so its steps were read against the code
  and its tier and build were run over a fixture.
- Microsoft.Testing.Platform, and xUnit v3's own runner.
- A plan card that makes a new project, and the scope guard over a diff of partial and nested types.
- Reqnroll or SpecFlow bindings, and xUnit collection fixtures named by a string.
- A move that splits a `#region`, `#if` or `#pragma` pair.
- UTF-16 source in name lookup.
- Command-line limits when a format run names very many files.
