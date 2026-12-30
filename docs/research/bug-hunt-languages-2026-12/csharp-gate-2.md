# More faults in how lym restores, builds and tests C# projects

```yaml
date: 2026-12-30
commit: 6cd11ad4d
by: hunt-csharp-gate-2, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

A failing C# test still passes the gate in many ordinary setups, and in most of them no line says so.
The three widest causes:

- The gate checks that the build step builds a tested project only when the tier names that project's own file.
  A solution, another build configuration or a build switched off in the solution gets past the check,
  and old binaries are tested.
- The farm runs without the files of git submodules,
  and it does not hand back a .NET test that skipped there for a missing program.
- The choice of tests follows names in `.cs` files.
  An ASP.NET Core controller and a source generator reach their tests by other ways.

This is the second hunt over this ground; the first is `csharp-gate.md` beside this report.
It looked where the first did not, and tried the first round's fixes on layouts their own tests lack.
Six readers each took one part and wrote temporary tests over sample projects, and the writer ran and judged them.
A fault counts as shown when such a test gave the wrong answer for the claimed reason on the commit above,
beside a control that gave the right one.
The tests ran real `dotnet` commands with .NET SDK 10.0.116, through the code of `lym gate test` and `lym gate red-first`.
The farm runs went to a farm server the test started on the same machine, not to the real farm.
No test is kept; the notes hold the parts that matter, with their output.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
"Other languages" is by reading.

| Slug | Fault | Other languages |
| --- | --- | --- |
| `dotnet-stale-solution-target` | A solution in `all_targets` that the build step does not build is tested from old binaries, or not at all, and the gate passes. | none |
| `farm-dotnet-skip-not-rerun` | A .NET test that skips on the farm for a missing program is not run again here, so its failure is never seen. | none; vitest's case is documented |
| `farm-submodule-files-missing` | Files of a git submodule are not sent to the farm: a failing test there passes unseen, and a project there breaks the build. | all |
| `cs-scope-controller-http-test` | A change to a controller does not run the tests that reach it over HTTP. | not found |
| `dotnet-build-config-differs` | A build step with `-c Release` and a tier without it tests old Debug binaries. | none |
| `dotnet-solution-build-off` | A project that the solution lists but does not build counts as built, so old binaries are tested. | none |
| `cs-scope-source-generator` | A change to a source generator does not run the tests of the projects it generates code for. | none |
| `cs-scope-fixture-test-name` | An NUnit fixture with a `TestName` is selected by a filter that matches none of its tests. | none |
| `dotnet-block-build-command` | A build command written as a YAML block turns off the check for projects the solution leaves out. | none |
| `dotnet-platform-exit-zero` | Code that calls `Environment.Exit(0)` ends a Microsoft.Testing.Platform run half way, and the gate passes. | not checked |
| `farm-time-zone-differs` | The farm does not get the caller's `TZ`, so a time zone fault that fails here passes there. | all |
| `cs-scope-module-initializer` | A change to a `[ModuleInitializer]` runs no test. | none known |
| `cs-scope-utf16-source` | A test file in UTF-16 is never selected. | not checked for TypeScript |
| `farm-nuget-stale-restore` | A package added or raised in `Directory.Build.props` or `Directory.Packages.props` is not sent to the farm, so a right change is red there. | none |
| `dotnet-platform-filter-syntax` | Every narrowed gate over xUnit v3 or TUnit on Microsoft.Testing.Platform is red, since they know no `--filter`. | none |
| `farm-nuget-property-package` | A package that only a `-p:` property of the command adds is not sent to the farm. | none |
| `cs-red-first-other-files` | A true fix is refused when its proof is a new case in a JSON file or a new F# test. | not checked |
| `red-first-dotnet-base-crash` | A fix of a stack overflow is stopped by red-first, whose advice is to change the tier's command. | not checked |

Some of these print a line that hints at the hole while the gate passes:

- `dotnet-stale-solution-target` prints that no test ran, but only when the solution was never built.
- `cs-scope-fixture-test-name` and `dotnet-platform-exit-zero` print the same line, with causes that do not apply.
- `cs-scope-module-initializer` and `cs-scope-utf16-source` print that no test runs for the changed file.
  So does `cs-scope-source-generator`, unless the generator has a test of its own.

`farm-nuget-property-package` was shown by the packages lym names for the run, with no farm run.
So were two of the three cases of `farm-nuget-stale-restore`; the case of `Directory.Build.props` had one.
`farm-time-zone-differs` was shown with `TZ` set for the call;
a zone that only the machine's own settings give was not tried.

## Shown here and already on the board

- A package whose version stands in `Directory.Packages.props` leaves red-first unjudged, and the gate passes.
  The task `cs-red-first-central-packages` has it.

## Not filed

- Shown: a fix that only a changed `[SetUp]` method proves is refused by red-first, as a diff that changes no test.
  The package doc of `internal/dotnetimpact` names that as a bound.
- Shown: a type that only assembly scanning finds, such as a FluentValidation validator, selects no test.
  A line names the changed file, and the package doc's bound on reflection comes close to it.
  The note `cs-scope-controller-http-test` names it as the next case.
- Shown: a hanging test fails at `timeout_min`, but the report does not name the test.

## Tried without a fault

By a run:

- A failing test in a generic NUnit fixture, in a namespace written with `@`,
  in a project whose path holds a space, and in xUnit v3 on VSTest: each is selected and fails.
- An exception on a background thread, a hang, and `Environment.Exit(0)` under VSTest
  and on the runner of a `global.json`: each run fails.
- A failed row of a folded MSTest data test: the report shows its message.
- A `trx` logger in the tier's own command, green and red.
- A failing TUnit test under the command for VSTest.
- Whole gates over xUnit v3 and TUnit, and narrowed ones over MSTest, on Microsoft.Testing.Platform.
- A version raised in the project file, and a package that only `-c Release` adds: both are named for the farm.
- Red-first over a test that throws on the base, and over a changed arrangement inside the test.
- A plain failing test on the farm.

By reading:

- Build trees the farm keeps, files the change deletes or renames, line endings, symlinks and executable bits.
- Counts read from TRX files, whatever language or fake summary the console shows.
- F# and Visual Basic projects that reference the changed one, linked files, partial and abstract test classes,
  extension members and records.
- Lock files after a failed restore, and transitive packages under central package management.
- A changed file that is no `.cs` file: the tier runs whole.

## Faults in quarry

None was found; this part of lym does not call it.

## Not tried

- Older .NET SDKs and runtimes, workloads, and one test project that targets several frameworks.
- The real farm, a farm on another machine, and a test host killed half way there.
- `.runsettings` files, retries, and NUnit on Microsoft.Testing.Platform.
- `nuget.config` with source mapping or credentials, `PackageDownload`, and tools for one runtime identifier.
- `UseArtifactsOutput` in the setups above, and wildcards in the build command.
- File names that differ only in case, `farm_data`, and a hub of several languages.
- A call through `lym gate card-verify` over a real plan.
- Windows.
