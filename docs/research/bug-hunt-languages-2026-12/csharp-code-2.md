# More faults in how lym reads and reasons about C# code

```yaml
date: 2026-12-30
commit: 6cd11ad4d
by: hunt-csharp-code-2, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; the filed faults `rename-type-and-its-member`, `move-enum-member-comma`,
  `scope-guard-names-own-type`, `format-command-too-long` and `cs-explicit-member-not-listed` are left,
  and the one fault in quarry.
```

This is a second hunt over the ground of `csharp-code.md`, made after every fault that report filed was fixed.
It looked where the first did not, and tried the first round's fixes on code their own tests lack.
Six readers each took one area and drafted tests that assert the right behaviour; the writer ran them and judged each failure.
A fault counts as shown when such a test failed for the claimed reason on the commit above, beside a control that passed.
The two faults that rest on what .NET itself does were run with the real SDK, 10.0.116.
No test is kept in the tree; the notes hold the parts that matter, with their output.

The worst fault is new ground: the format step can change what a program does,
and the green pass from before it still counts, at the landing's own gate too.
Four more let a change pass without its tests, or without a word that they did not run.
The most ordinary fault is in `lym quarry expand`, which fails for every partial class of two parts.
Of the first round's fixes, three have a gap: the check for projects outside the solution,
the fixer's cap on test files, and the list of neighbours of a misspelled name.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
"Other languages" is by reading, except where it says shown.

| Slug | Fault | Place | Other languages |
| --- | --- | --- | --- |
| `format-crlf-changes-literals` | With `end_of_line = crlf`, formatting changes the text of multi-line string literals, and the pass from before it carries over. A program that printed `PASS` printed `FAIL` after it. | `sourceformat/step.go`, `gatecli/green.go` | none |
| `cs-scope-base-argument-braces` | A test class whose primary constructor passes its base an argument with braces is not selected. No line says so when another class covers the change. | `dotnetimpact/source.go` | none |
| `dotnet-property-ref-unbuilt` | One `ProjectReference` through `$(SolutionDir)` turns off the check that fails a test project the solution leaves out. | `dotnetimpact/wholeprojects.go`, `gatecli/unlistedproject.go` | none |
| `fix-cap-misses-feature-files` | A landing fixer's change to a `.feature` file, a `.razor` test, `global.json`, `nuget.config`, a lock file or a `.runsettings` file gets no review. | `landingshed/fixcap.go`, `langtable/languages.yaml` | Python and TypeScript, in part |
| `cs-red-first-central-packages` | When the diff adds a package version to `Directory.Packages.props`, no test can be judged on the base, and the check passes. | `gatecli/redfirstdotnet.go` | none |
| `dotnet-slnf-in-command-unnamed` | A tier whose command names a `.slnf` file does not say that it left out a selected project. | `gatecli/dotnetscope.go` | none |
| `cs-red-first-data-file` | A fix proved by a new row in a test data class in a file of its own is refused, since the base runs the old rows. | `gatecli/redfirstdotnet.go` | none found; Rust not checked |
| `rename-type-and-its-member` | A card that renames a type and one of its members passes the plan gate, and no edit can finish it. | `planglyph/handle.go` | all |
| `expand-refuses-partial-types` | `lym quarry expand` fails for a type of several parts with the one word `multipart`, and names no file for an ambiguous one. | `quarrycli/expand.go` | TypeScript, shown; Python |
| `move-enum-member-comma` | `lym quarry move` of an enum member answers ok and leaves two members with no comma between them. | `planglyph/alphabet.go`, `movecheck.go` | TypeScript; Rust, rarely |
| `scope-guard-names-own-type` | A card that targets a member has its own file listed as changed outside its targets, since the class around the member changed too. | `planglyph/scope.go` | Python, TypeScript |
| `format-command-too-long` | A branch that changes some 1,300 or more C# files is not formatted, since all names go into one argument. | `sourceformat/format.go`, `tool.go` | Python, TypeScript |
| `cs-explicit-member-not-listed` | For a member implemented explicitly, the list of neighbours leaves out the one spelling the author needs. | `planglyph/repo.go`, `alphabet.go` | Rust, not checked |

For the central package version, the test run was replaced by one that prints NuGet's error;
a real build with a missing version gave that same error, NU1010.
For the long command, `dotnet` was replaced by a stand-in that rewrites each file it is given.

## Faults in quarry

lym pins quarry v0.8.1. The newest `main` is `9cca71a`, which is v0.8.2.

- **`expand` does not say that it missed a part of a type.**
  When one part of a partial class stands in a file quarry could not read whole, such as a Windows-1252 file,
  the answer is `found` with the members of the other parts, and names no such file.
  This was shown with v0.8.1.
  On `main` it stands by reading: `expandIn` in `internal/engine/expand.go` fills `Incomplete` on `not_found` alone.
  Every language has it.
  The fix is to fill it on `found` and `multipart` too.

## Shown and not filed

- A changed test that the tier's filter leaves out is reported as passed on the base when another changed test ran.
  The package doc of `internal/gatecli` states that a skipped test counts as passing.
- The check that a rewrite changed comments alone takes `// csharpier-ignore` and `// Stryker disable` for plain comments.
  It protects `// ReSharper`. The harm is small: a formatter or a mutation run then treats the line anew.

## Read and not shown

- A misspelled owner, such as `Ordr.Total()`, lists no neighbours, and the message blames the member.
- A type named under the wrong namespace is called a misspelled member, with no hint of the namespace that holds it.
- A `Rename` onto a name that already exists seems to pass every plan check.

## Tried without a fault

By a run:

- The gate examples of `docs/languages/dotnet-hub.md`, loaded together as one config,
  with each of its three test commands: VSTest and the two ways to Microsoft.Testing.Platform.
- `lym config preset csharp`, which is refused with the way to set the keys by hand.
- `dotnet format whitespace` over raw and verbatim strings with no `.editorconfig` and with `end_of_line = lf`:
  the literals stay as they were.
- Rename of a type alone and of a member alone, up to the done-check.
- A move of an enum member that has its comma, and a scope report for a card that targets a file.

By reading:

- Name lookup: overloads, members named without their parameters or arity, record properties and primary constructors as neighbours,
  files in UTF-16 or Windows-1252 that hold a missing name, and an `#if` around a whole type.
- Plan checks: creating a name another project has, renames of generic and explicit members,
  re-signs of constructors and generic members, and deletions blocked by a half-read file.
- Moves: attributes, XML docs, trailing comments, expression bodies, nested types, whole records, several names in one field,
  CRLF into LF, a last line with no line end, and byte order marks.
- Paths: the fix for a run's lost `touches`, generated files with a byte order mark or a banner,
  `#pragma`, `#region` and `#if` in the comment check, and directory names such as `UnitTests` and `TestUtilities`.
- Test choice: terms of nested, generic, partial and record classes, abstract bases in another project, aliases,
  extension members, raw and `u8` strings, deleted and renamed files, `Compile` wildcards,
  and `.sln`, `.slnx` and `.slnf` files in the check for projects outside the solution.
- Changes to `.resx`, `.cshtml`, `appsettings.json` and `Directory.Build.props`, which run the tier whole.
- Red-first: added `[InlineData]` rows, a test name that opens another's, nested classes, moved tests,
  a new test beside a new type, and results from several target frameworks.

## Not tried

- The guide as one walk on a real hub from an empty repository: a run may not write a hub's config.
- Lookup of Razor code-behind, source-generated partials, `file`-scoped types and top-level statements in a run.
- A plan card that makes a new project, callers in Razor files, and drift over a real C# diff.
- Two cards in separate batches that rename a type and its member.
- Real runs of Reqnroll, bUnit, MediatR and TUnit, and a solution filter with the real SDK.
- The review diff's treatment of generated files, and repositories of several languages.
- C# 14 syntax under quarry v0.8.2, since the first round's report covers it for v0.8.1.
- Moves that split a `#region`, `#if` or `#pragma` pair in a run; by reading, the verb moves the lines it is given.
