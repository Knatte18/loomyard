# Faults in how lym restores, builds and tests C# projects

```yaml
date: 2026-12-29
commit: 8a7145341
by: hunt-csharp-gate, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

This is a hunt for faults in what lym does with a .NET project once its code is written:
restore, build, choice of tests, the reading of their result, red-first, and all of it again on the gate farm.
Six readers each took one part and wrote sample projects that lym's fixtures do not cover.
The writer then ran the samples through the installed `lym gate test` and `lym gate red-first` with .NET SDK 10.0.116.
A fault counts as shown when such a run, or a temporary test,
gave the wrong answer for the claimed reason on the commit above.
The farm faults were shown by runs on the real farm from the sandbox hub, except where the text says otherwise.
No sample is kept; the notes hold the parts that matter, with their output.
How lym looks up, plans and moves C# code is the subject of `csharp-code.md` beside this report.

The worst faults let a failing test pass at a card or diff gate, and most of them print nothing.
The scoper follows type names through `.cs` files, and .NET joins code and tests in many other ways.
A whole gate, such as the one at landing, catches those.
It does not catch old binaries when `all_targets` names projects one by one.
On the farm the reverse is more common:
projects that are right fail there, and lym often counts the failure as the code's own.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
"Other languages" is by reading.

| Slug | Fault | Other languages |
| --- | --- | --- |
| `dotnet-stale-binary-passes` | A test project outside the solution that was built once is run with its old binaries, so the gate shows a green test over broken code. | none |
| `farm-withheld-file-passes` | A new source file named `Credentials...` stays off the farm while uncommitted; its failing tests exit 0 there and 1 here. | all |
| `cs-scope-if-branch-braces` | A brace opened in both branches of an `#if` nests the classes below it, so their filter matches nothing and the gate passes. | none |
| `cs-scope-program-cs-change` | A change in a top-level `Program.cs` selects no test for a plan card, nor for a diff when the file declares a type. | none |
| `cs-scope-unnamed-links` | A change that no test names, as with MediatR, Reqnroll or an xUnit collection, runs no test and no line says so. | Python and TypeScript |
| `cs-scope-linked-test-file` | A test file linked into a second project is run in the first project alone. | none |
| `cs-scope-misses-fsharp-tests` | A C# change never selects the F# tests over it. | none |
| `cs-scope-record-test-class` | A test class declared as a `record` is never selected. | none |
| `farm-locale-differs` | The farm runs under `LANG=C.UTF-8`, so a culture fault that fails here passes there. | all |
| `dotnet-counter-misses-summary` | A skipped, a localized and a testing-platform run all read as no test; red-first then passes, and failure reports name nothing. | none |
| `red-first-ignored-files` | A test that only lacks a file git ignores counts as red on the base, so a test that shows no bug is taken as proof. | Python and TypeScript |
| `farm-no-test-notice` | The line that says a .NET run ran no test is printed for local runs alone. | none |
| `farm-sends-json-secrets` | An uncommitted `secrets.json` or `appsettings.Development.json` is sent to the farm, though `secrets.yaml` is not. | all |
| `farm-nuget-sdk-and-tools` | `MSTest.Sdk` and `dotnet tool restore` fail on the farm, and the failure counts as the code's own. | the misread cause: all but Go |
| `farm-line-endings` | A file whose line endings differ from `.gitattributes` has other bytes on the farm, which turns a raw-string test red. | all |
| `farm-nuget-offline-restore` | A floating version, a package only Release uses, and a new worktree with a lock file and an older target framework cannot restore on the farm. | not checked |
| `farm-nuget-audit-red` | A project that sets `NuGetAudit` and treats warnings as errors is always red on the farm. | none |
| `dotnet-testing-platform-args` | A project on Microsoft.Testing.Platform ignores the gate's filter, and the guide's words for the platform end the run. | none |
| `farm-nuget-cache-refusal` | A renamed lock file or a fallback package folder refuses the farm run, with an advice that changes nothing. | none |
| `dotnet-build-error-not-shown` | A compile error beside a green test project is left out of the failure report. | Rust, filed by its hunt |

`farm-line-endings` was shown by a temporary test that carried a tree through the farm's own checkout code,
and `farm-nuget-cache-refusal` by lym's own functions; neither had a farm run of such a project.
The cases of `cs-scope-unnamed-links` fall under a bound that the package doc of `internal/dotnetimpact` states.
The fault is that the gate's result does not mention it.

## Shown here and filed by the other C# hunt

Runs of the real gate gave the same answer as these entries of `csharp-code.md`:

- `dotnet-project-outside-solution`: a new project that was never built, exit 0.
- `cs-scope-misses-dependents`: `global using static`, `WebApplicationFactory<Program>`,
  a Razor component and a `[SetUpFixture]`, each exit 0.
- `cs-red-first-fixture-args`: exit 5 where 3 is right.
- `cs-red-first-display-name`: a `[TestCase]` whose `TestName` is free text and that fails on the base exits 1.
  Its note says that such a test is judged correctly, which did not hold for a name unlike the method's.

`farm-toolchain-of-tier-dir`, from the Rust hunt, names a C# `global.json` in a tier's folder as its next case.
By reading it has the fault too; with one SDK installed it could not be shown.

## Not filed

- Shown: a class that holds only FsCheck `[Property]` methods selects nothing.
  The package doc names test attributes with other endings as a bound.
- Read: an `all_targets` path that holds a space is split into two targets.
- Read: a test that asserts `[CallerFilePath]` or another absolute path sees the farm's directory.

## Tried without a fault

By a run:

- Changes to `.csproj`, `.props`, `.targets`, `global.json` and `.fs` files run the tier whole.
- Nested test classes in xUnit, NUnit and MSTest, and class filters over fixtures with arguments.
- A class filter longer than one command-line argument may be: the project runs whole.
- Test names with commas, quotes, brackets, line breaks and filter characters.
- Failures in class fixtures, `OneTimeSetUp`, `OneTimeTearDown` and `ClassInitialize`,
  a `FailFast` and a stack overflow: each run fails.
- Several test projects in one run, each with a TRX file of its own.
- The format and unused-using steps over paths with spaces and non-ASCII letters,
  `UseArtifactsOutput` and several target frameworks.
- On a copy of what the farm is sent: a local package feed outside the repository,
  runtime identifiers and self-contained packs, a project's own `RestorePackagesPath`,
  analyzer packages, and a floating version with a lock file.
- MinVer and Nerdbank.GitVersioning on a tree without commits.
- Red-first over a plain green and a plain red test.

By reading:

- Files from Git LFS, executable bits and symlinks are sent as they stand on disk.
- Compile errors keep their `error CS` form in a localized SDK.
- A NuGet restore error is not taken for a shortage of the machine's resources.

## Faults in quarry

None was found; this part of lym does not call it.

## Not tried

- Older .NET SDKs and runtimes, workloads, and an SDK that a `global.json` picks among several.
- ASP.NET Core and Blazor projects on the farm; they ran on this machine.
- TUnit, and newer major versions of MSTest and xUnit v3.
- `msbuild-sdks` in `global.json`, and submodules on the farm.
- Time zone, processor count and very long paths on the farm.
- A test run that hangs or is cut off half way.
- A Visual Basic test project, and `.shproj` shared projects.
- A call through `lym gate card-verify` over a real plan; the card scope was tried by its derivation alone.
