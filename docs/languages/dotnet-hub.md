# Setting up a .NET hub

This guide sets up a hub's `gate.yaml` so that a card, batch or diff gate builds once
and tests only the classes it touches,
and only the landing gates run the whole solution.
Project names below are examples, so use the hub's own.

## The smallest setup

A build step and one tier make the gates build and test a solution.
Run this from the hub's prime, with your solution's file for `App.sln`:

```
lym config gate --layer default \
  --set 'languages.dotnet.build={command: "dotnet build App.sln", timeout_min: 30}' \
  --set 'tiers.tier0={command: "dotnet test {targets} --no-build {filter} {args}", all_targets: App.sln, counter: vstest, shared_build: true, timeout_min: 30}'
```

This is for a hub with no other language; for one that has another,
see [a hub of several languages](README.md#setting-up-a-hub-of-several-languages).
These add the C# review lenses, the C# skills and the [refusal of a raw `dotnet test`](#refusing-raw-test-runs):

```
lym config lenses --layer default --set lens_set=csharp
lym config language --layer default --set 'skills=[scribe:csharp-code, scribe:csharp-testing]'
lym config gate --layer default --set 'refuse_raw=[dotnet test]'
```

## The dotnet scoper

A computed, `--base` or `--card` scope of a tier of the `dotnet` row
is the test projects and test classes a change can reach,
derived from C# and Razor source and from the project files, whose `Compile` items and project references are read:
the changed types, closed over every file that names one of them.
A tier is of that row when `gate.languages` lists `dotnet` alone or the tier's `scoper` names it.
A tier whose command holds `{targets}` runs once per selected project, with its selected classes as `{filter}`.
A run over several projects stops at the first one that fails, bar a call with explicit targets, which runs them all;
otherwise the projects after it stay unrun until it passes and the call is run again.
A change runs whole, naming the reason on stderr, for:

- a changed file that is neither inert nor a `.cs` file, such as a `.csproj` or `global.json`;
- a `.cs` file outside the tier's `dir`, or one that declares no type;
- a test class with several `.csproj` files in the nearest folder above it that holds one,
  or with none above it and none that compiles it by a `Compile` item;
- any `.csproj` with a `Compile` item whose files cannot be told,
  since it leads outside the tier's `dir`,
  or holds an MSBuild property other than `$(MSBuildThisFileDirectory)` or `$(MSBuildProjectDirectory)` at its start;
- a project under the tier's `dir` with a `ProjectReference` that leads outside it,
  since the chain may lead back into `dir`.

A test file that several projects compile, by a `Compile` item or an imported `.projitems` file, runs in each of them.

A project runs whole, with no class filter, in these cases:

- it is an F# or Visual Basic project that references a changed project, directly or through others,
  since its code is not read;
- it is a test project that references such an F# or Visual Basic project, directly or through others;
- it holds `.feature` files, and the change reaches a `[Binding]` class of it
  or of a project it references, directly or through others;
- it is a test project over a project that references a changed one as an `Analyzer`, such as a source generator;
- it is a test project over a project where the change reaches a file
  with a `[ModuleInitializer]` or MSTest's `[AssemblyInitialize]`;
- it holds a selected NUnit fixture that `TestName` or a `[TestFixtureSource]` may name,
  since no class filter matches the tests of such a fixture;
- it is a test project, and the change reaches a C# file of it whose `#if` branches leave different numbers of braces open,
  or in which one `#if` leaves different namespaces or types open and another `#if` stands apart from it,
  neither inside the other.
  The change need not reach such a file when it reaches a non-abstract `[SetUpFixture]` class that the project compiles.

An F# or Visual Basic library is among them, whatever its project file says.
Its run holds no test.
It passes, and the gate names it on stderr as a project that ran no test, when the build step builds it.
The gate fails the run of one that [the build step](#the-build-step) leaves out,
and names the `dotnet sln add` call that adds it to the solution.

Some shapes tie a file to more than the types it spells out:

- a `global using static` or a `global using` alias names its type in every file of the project;
- a file of top-level statements declares `Program`, which a test names in `WebApplicationFactory<Program>`;
- a type that an app finds by scanning its assemblies selects every test class that names `Program`:
  one with `[ApiController]`, or one that derives, directly or not,
  from `ControllerBase`, `Controller`, `Hub`, `PageModel`, `AbstractValidator<T>` or `Profile`;
- a `.razor` file declares the component it is named after, and names every word it holds;
- a non-abstract class with NUnit's `[SetUpFixture]`, its own or inherited,
  selects every test class of its namespace and those below it, or of its whole project when it has no namespace;
- a class with xUnit's `[CollectionDefinition("Db")]` selects every test class with `[Collection("Db")]`,
  and one that takes the name from a constant selects the test classes of every collection;
- a type that implements a generic interface, such as `IRequestHandler<GetPrice, int>`,
  selects every test class that names `GetPrice` or another of the solution's types between the brackets.

In a hub of several languages, see also [what a change runs](README.md#what-a-change-runs-in-each-language)
and [a file in another tier's folder](README.md#a-file-in-another-tiers-folder).

Bound: the closure misses a reference that spells neither a type's name nor an extension member's,
such as a reflection lookup by a computed name or a `foreach` over an extension `GetEnumerator`.
It also misses a name given only in a `Using` item of an MSBuild file or in an `_Imports.razor`,
a test written in a `.razor` file,
a project reference or `Compile` item set in a file such as `Directory.Build.props`,
a chain that leaves the tier's `dir` through a `ProjectReference` whose path cannot be told,
such as one through `$(SolutionDir)`,
a type that an app finds by scanning in another way than those above,
and a test that starts the app by another type than `Program`.
The landing gates catch those, since they run the whole solution.

The `dotnet` scoper plans no guard step and no vet step,
and `--guards` is refused in a hub with no language that has Go's gate steps.

## Tiers

A tier's command holds `{targets}`, `{filter}` and optionally `{args}`.
A tier's fields are named relative to its entry, `gate.tiers.<tier>`:

```yaml
tiers:
  tier0:
    about: fast tests of the whole solution
    command: dotnet test {targets} --no-build {filter} {args}
    all_targets: Models.sln
    counter: vstest
    results: trx
    shared_build: true
    filter: "Category!=Slow"
    timeout_min: 30
```

- `{targets}` is the selected test project, or for a whole run each word of `all_targets` in turn.
- Name the solution file the build step builds in `all_targets`, so a test project added to it runs at every whole gate.
  A list of projects needs an edit for each new one, and until then its tests run at no whole gate, the landing's included.
- After a whole run the call names on stderr each test project under the tier's `dir` that no tier's targets reach,
  with the call that adds it, or the key to change when that call would not work.
  The line fails nothing.
- Put options in the `command`, never in `all_targets`:
  a value with a word such as `-x` or `/p:Name=value` goes into one command,
  which fails when it names several projects.
- A run over several projects stays on this machine, and so does any run of a tier with `results: trx`.
  For a whole run that may go to the farm, name one solution file and leave `results` out.
- When a test skips in a passing farm run for a program the farm lacks, the whole tier run is repeated on this machine.
  After a failed farm run the skipped tests are named instead, and `--host local` runs them.
  The farm run writes TRX files to tell the reason, which needs a `dotnet test` command with `{targets}` or `{args}`.
  Without a reason to read, a line on stderr names the skipped tests and nothing is repeated:
  under [Microsoft.Testing.Platform](#projects-on-microsofttestingplatform),
  when the command or the call sets a `trx` logger or a results directory of its own,
  when the command or the call holds `--collect` or a `--blame` option,
  when `{args}` stands inside quotes or in another shell command than `dotnet test`,
  and when the run's TRX files pass 32 MiB together.
- `{filter}` is `--filter <expression>`: the tier's `filter`, ANDed with the selected classes under a narrowed scope.
  A `--filter` after `--` replaces the tier's `filter`,
  so a call that names one test runs it whatever its category, an NUnit `[Explicit]` class included.
  A call whose `--filter` after `--` matches no test in any tier it runs fails.
- A `filter` is allowed only when the command holds `{filter}`.
  Use it in a landing tier only to exclude categories:
  a filter that matches no test passes the tier vacuously and writes a green entry that later gates carry.
- `results: trx` reads counts, failed tests and a crashed test host's cause from a TRX file.
  It needs counter `vstest` and `{args}` in the command,
  and a call whose own words hold a results directory, a `trx` logger, `--report-trx` or `--report-trx-filename`
  is refused.
- With counter `vstest`, a run with no failing test whose output holds `Internal CLR error. (0x80131506)` is run once more,
  since the .NET runtime itself crashed.
  When the rerun ends so too, the call fails and says that the code was not judged.
  A test host that dies of anything else, such as a stack overflow, fails the run at once.
- `shared_build: true` runs [the build step](#the-build-step) first, so the command carries `--no-build`.

### Projects on Microsoft.Testing.Platform

A test project runs on Microsoft.Testing.Platform in one of two ways, and each takes a command of its own.
A session that ran zero tests exits 8 there, so both commands hold `--ignore-exit-code 8`.

When the project file sets `TestingPlatformDotnetTestSupport`, the platform's words go after a `--`:

```yaml
command: dotnet test {targets} --no-build {args} -- {filter} --ignore-exit-code 8
```

- A `--filter` before the `--` is ignored, and every test of the project runs.
  The gate names this when the output holds `warning MTP0001` with `VSTestTestCaseFilter`.
  Bound: an older platform, such as the 1.5.3 that `NUnit3TestAdapter` 5.0.0 brings, ignores the filter without a warning.
- Leave `results` out, since `results: trx` puts its words before the `--`.
- The output gives the counts but names no failed test, so the failure report names the project's log file instead.
- The gate fails a run in which a test project passed with no summary of its tests:
  a test, or the code it runs, then ended the test process with exit code 0.
- `-p:TestingPlatformCommandLineArguments="--filter <expression> --ignore-exit-code 8"` works too,
  but `{filter}` quotes its expression for the shell, so do not put it inside that property.
- [Red-first](#red-first) cannot name a test here that builds on the base and fails when it runs:
  the TRX words it puts before the `--` are ignored and the output names no failed test,
  so `lym gate red-first` exits 1 with `judged none of`.
  A test that does not compile on the base still counts as red.
  A project whose tests must pass red-first runs on VSTest,
  or on the runner of a `global.json` with `results: trx`.

When a `global.json` sets `test.runner` to `Microsoft.Testing.Platform`, `dotnet test` takes the words itself,
and the project after `--project`:

```yaml
command: dotnet test --project {targets} --no-build {filter} --ignore-exit-code 8 {args}
```

- List each test project in `all_targets`, not the solution.
- `results: trx` asks for the file with `--report-trx`,
  so each test project needs the package `Microsoft.Testing.Extensions.TrxReport`, which `MSTest` brings.
- That runner refuses `--logger` and `--blame`,
  so the gate's hint to add `--logger "console;verbosity=detailed"` holds for VSTest alone.

Some frameworks take no `--filter` on the platform, whichever way a project reaches it: xUnit v3 and TUnit.

- The gate runs a project that references one of them whole wherever a scope selects only some of its classes.
  It finds the framework by a `PackageReference` in the project file, in a `Directory.Build.props` above it
  or in a file that one of these imports.
- Leave `filter` unset in the tier of such a project, and pass no `--filter` after `--`,
  since the platform refuses the option and the run fails.
  To leave out a category, write the framework's own option in the tier's command,
  such as xUnit v3's `--filter-not-trait` or TUnit's `--treenode-filter`.

## The build step

`gate.languages.dotnet.build` is the build step of every .NET tier with `shared_build`
that declares no `gate.tiers.<tier>.build`:

```yaml
languages:
  dotnet:
    build:
      about: build the solution with the gated and baseline projects
      command: dotnet build Models.sln -m -p:RunSlowTests=true -p:RunBaseline=true
      timeout_min: 30
```

- A call runs each distinct step once per machine, and relies on MSBuild's incremental build.
  It restores implicitly, so there is no separate restore step.
- Properties that make gated projects test projects go on this command, so the `--no-build` runs find them built.
- A test project the solution does not list is not built, and `dotnet test --no-build` then tests old binaries or none.
  The gate fails the run of such a project before it starts,
  and names the `dotnet sln add` call that adds the project.
  A tier run that names such a project stays on this machine.
  A target that is a solution or a solution filter is judged by the C# test projects it lists,
  so a second solution in `all_targets` needs a build step that builds its test projects too.
  A filter that is no plain JSON, such as one with comments, is not judged.
  A project that a built one references counts as built,
  except one that its solution, also behind a filter, lists and switches off.
  A `.sln` with no line at all for the project switches nothing off:
  a reference then builds it in the configuration of a command that names none.
- A project that the solution lists but does not build is refused the same way:
  one with no `Build.0` line in a `.sln` for the configuration and platform the step builds,
  or with `<Build Project="false" />` in a `.slnx`.
  The platform is the one `-p:Platform=` or a `Platform` in the step's `env` names,
  else one that the hub's `env` module or the session's environment sets, else `Mixed Platforms` or `Any CPU`,
  else the first platform the solution lists.
  A project that a tested solution or solution filter itself leaves out of its build is not tested, and not refused.
- The tier must test the configuration the step builds.
  A step with `-c Release` and a tier without it would test old Debug binaries,
  so the gate refuses the run and names both keys.
  It reads `-c`, `--configuration`, `-p:Configuration=` and a `Configuration` in the `env` of the step or the tier.
  A command that names none takes the `Configuration` that the hub's `env` module or the session's environment sets.
  It does not judge a command that names its own output directory,
  a tier's command that sets `Configuration` in front of `dotnet`,
  or a project whose build files set `Configuration`, `OutputPath` or `OutDir`.
- These checks need a build command made of `dotnet` calls, such as `dotnet restore && dotnet build Models.sln`,
  joined by `&&` or `;` or each on a line of its own, which a backslash may continue:
  a script, a `dotnet run`, a shell variable or a quoted path with a space does not tell what is built.
- After any other build, the gate fails a run without a test
  when the project's directory holds no `obj/project.assets.json` on the machine that ran it.
  On a farm machine whose `lym` is too old to report that, the run passes, and a line says that it ran no test.
  A target that is a solution or a solution filter is judged so by the C# test projects it lists,
  except on a farm run, since the farm is asked about one project file alone.
  It does not judge a project whose `obj` directory may be moved, such as with `UseArtifactsOutput` or `--artifacts-path`.
- A scope that selects no test class still runs the build, so a compile break fails the gate.
  A narrowed run names on stderr each changed file for which it runs no test, and the call that runs the tier whole.
- A build that fails or times out on this machine fails every tier that uses it, naming the build's log;
  one that fails on the farm fails that tier run alone.
- On the farm the build runs in its `dir`, and its `timeout_min` adds to the tier's bound.
- A farm run's later tiers reuse a passing build's tree, and each farm machine builds its own.

## Inert paths

`gate.inert_paths` lists glob patterns of files no test reads:

```yaml
inert_paths: ["*.md", "docs/*"]
```

A pattern without a slash matches a path's base name and one with a slash matches the worktree-relative path.
A diff whose changed paths are all inert runs no listed tier's command, bar a tier with `carry: false`.
A matched file that code names, or one in a test folder that no pattern with a slash matches,
[counts all the same](README.md#inert-files-a-test-may-read).
A test that reads an inert file in another way is skipped when only that file changes, so list only files no test reads.
Changing the list voids the green entries written under the old one.

## Red-first

Under the dotnet scoper `lym gate red-first` runs, in a checkout of the merge base,
the test methods the diff adds or changes.
A method counts as changed too when a helper that it reaches by name changed, directly or through others.
The helper must stand in a file that declares tests,
or in a project that serves tests alone when the diff changes a `.cs` file of production code too.

The checkout keeps the head's text of:

- each changed file of those tests' projects that declares a test class or is no `.cs` file;
- each changed file of a test project, or of one that serves tests alone,
  where a type that a changed test's data comes from differs from the base's,
  such as a new row in the type that `[ClassData(typeof(CalcData))]` names;
  the parts of that type and the types it derives from count as that type;
- a `Directory.Packages.props` that only gains `PackageVersion` items of packages it did not name;
- each changed file of a project that serves tests alone, when the diff changes production code too.

Production code is a `.cs` file that declares no test,
outside the test projects whose path names tests and the projects that serve tests alone,
or another file, in a project that is neither of these and holds none of those tests,
that is not inert, Markdown or another language's code or build configuration.

A project serves tests alone when a word of its path opens with `test`, such as `TestSupport`,
and only test projects and other such projects reference it.
So name a helper project that way: one named `Fakes` takes the base's text.

Another changed `.cs` file of a test project may be a helper or the code under test, so it takes the base's text first.
When the tests do not build so, they run once more with its head text,
and tests that then pass are unjudged, naming the file.
When the diff changes no production code elsewhere, the files of a project that serves tests alone
take the same two steps beside such a file.

The run writes TRX files for each `vstest` tier with `{targets}`, whether or not it sets `results: trx`,
unless the command names a results directory, a `trx` logger, `--report-trx` or `--report-trx-filename` of its own.
A tier on [the testing platform of a `global.json`](#projects-on-microsofttestingplatform) writes them only with `results: trx`.

A changed test that was running when the test host died on the base, as from a stack overflow, counts as red.
It does not when the run also timed out, was refused or gives a reason for judging no code.
When the host died in another test, the call exits 1 and names that test.

A diff that changes no C# test method is unjudged, and passes a red-first gate, when it changes one of these,
which the reason names:

- a file of a test project that is not C# and may hold a test's data, such as a `cases.json`;
- a `.fs` or `.vb` file of a test project, since that code is not read.

A run that passes with no test summary the gate can read exits 1 as a fault, since nothing says whether the tests ran.
So does a failing run that ran no test, unless it reports a restore or build error with its code, crashed,
lost its prebuilt binary or had its config refused.
`error MSB1001:`, by which MSBuild refuses a command word, and `error run failed:` are no such errors.
A test project the diff adds that the base's build never reaches is unjudged and no fault.
So is one that passes with no summary and has no restore output beside it, as when a build setting moves that output.

## Unused imports

`gate.unused_imports.remove: true` removes the unused `using` directives of the files a branch changed,
so no agent spends a turn on them and `IDE0005` need not be a build warning.
It is off by default:

```yaml
unused_imports:
  remove: true
  leave_paths: ["src/Windows/", "*.g.cs"]
```

It runs `dotnet format style` for `IDE0005` after a row's gates have passed, just before the formatting.
Each distinct build step of the .NET tiers then runs once, with no test:
when all pass the removal is committed, and when one fails the files are put back.
A hub with no .NET build step removes nothing.
The run's parent gets a note in both of those cases.

The build cannot check code outside its own configuration:
an import that only another build property or an unset conditional symbol needs looks unused.
Name such files in `gate.unused_imports.leave_paths`;
a pattern ending in a slash matches every file below that directory.

It loads and restores each project and adds a build, on this machine even when the tiers run on the farm,
so time it on a large solution before you turn it on.

## Analyzers

Many rules of the [.NET analyzers](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/overview),
which are in the SDK, are off or only suggestions by default.
Widening them is the repository owner's choice.

`Directory.Build.props` widens the set:

```xml
<PropertyGroup>
  <AnalysisMode>Recommended</AnalysisMode>
</PropertyGroup>
```

`.editorconfig` makes single rules warnings:

```ini
[*.cs]
dotnet_diagnostic.CA2016.severity = warning
dotnet_diagnostic.CA2012.severity = warning
dotnet_diagnostic.CA1849.severity = warning
```

- CA2016 finds a `CancellationToken` that is not passed on, CA2012 a `ValueTask` used wrongly,
  and CA1849 a blocking call in an async method.
- A warning fails no build.
  Add `-warnaserror` to the command of [the build step](#the-build-step) to make warnings fail it.
- A widened set on old code gives many warnings at once, so fix those before you add `-warnaserror`.
- Projects targeting .NET Standard or .NET Framework need `<EnableNETAnalyzers>true</EnableNETAnalyzers>`.

## A complexity limit in the build

.NET's limit on a method's cyclomatic complexity, rule
[CA1502](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/quality-rules/ca1502),
is off by default, even under `AnalysisMode` `All`.
It is the repository owner's choice, and takes three edits in the repository.

The severity goes in `.editorconfig`:

```ini
[*.cs]
dotnet_diagnostic.CA1502.severity = error
```

The threshold goes in a `CodeMetricsConfig.txt` beside each `Directory.Build.props`,
or at the repository's root when there is none:

```text
CA1502: 40
```

The `Directory.Build.props` beside it, created when there is none, hands it to the analyzers:

```xml
<ItemGroup>
  <AdditionalFiles Include="$(MSBuildThisFileDirectory)CodeMetricsConfig.txt" />
</ItemGroup>
```

- MSBuild imports only the nearest `Directory.Build.props`,
  so a project with a nearer one does not read the root's unless that one imports it.
- With `warning` severity the build and the gate pass and no agent is asked to act,
  unless the repository treats warnings as errors.
- Projects targeting older than .NET 5 need `<EnableNETAnalyzers>true</EnableNETAnalyzers>`.
- The rule checks all code, so a low first threshold fails every run on code it never touched.
  To find the highest value in use, set severity `warning` and `CA1502: 10`,
  build with `--no-incremental` (add `-p:TreatWarningsAsErrors=false` when warnings are errors),
  and take the highest complexity the warnings name.
  Without a threshold of your own the limit is 25.

## Mutation testing with Stryker.NET

[Stryker.NET](https://stryker-mutator.io/docs/stryker-net/getting-started/) shows weak tests:
it changes the code and reports each change that no test fails on.
Run it by hand, outside the gates, on code where a missed fault is costly.
Install it with `dotnet new tool-manifest` and `dotnet tool install dotnet-stryker`,
then run `dotnet stryker --since:main --break-at 60 --skip-version-check` in the test project's folder,
which tests only what changed since `main` and exits 1 under a score of 60.

## Gate keys

The template's gate keys keep the whole solution to the landing gates.
Set `weave` to the diff scope:

```
lym config gate --set gates.weave.scope=diff
```

A landing key may list more tiers than the card keys, such as one that runs the slow category.
Finalize runs no tier when the hub sets `gate.inert_paths` and every changed file is inert, as [above](#inert-paths),
except a tier with `carry: false`.

## Where the gates run

On a hub with a farm, set `beam.gate_host` from the prime, such as `lym config beam --set gate_host=farm`:

- **`auto`**, the default, suits a small solution: each run goes where it is expected to finish first.
  In a trial on a small solution, a tier that took 2 s on the caller's machine took 14 to 41 s on the farm,
  after a wait for a slot of up to 218 s.
- **`farm`** suits a large one, whose runs would load the caller's machine for long.
  Runs still stay on the caller's machine when [a tier](#tiers) cannot go to the farm,
  when no linked peer runs tiers for it, or when [no farm can restore the run](#the-farm).
  Any other run fails when no farm can take it,
  and is refused when the packages of a project it reaches cannot be restored on the caller's machine.
- **`farm-first`** sends a tier run to the first peer with free slots, and waits for a slot while every peer is full.
  It uses the caller's machine only when the run is expected to finish there before that slot comes free,
  or when no farm takes runs.
- **`local`** keeps every run on the caller's machine.

## The farm

A .NET hub's tiers run on a gate farm set up as [gate-farm.md](../guides/gate-farm.md) describes.
The farm reaches no NuGet feed, so a run sends these packages from the caller's machine:

- those the lock file or restore result of each project the run reaches names,
  also with a renamed lock file or a fallback folder;
- the project SDKs that project files and the `msbuild-sdks` of `global.json` name with a version,
  and the tools of `.config/dotnet-tools.json`, when a packages folder there holds them;
- those that a project references only under a build configuration or an MSBuild property,
  when a `dotnet` command of the run sets it, as with `-c Release` or `-p:RunSlowTests=true`.
  A value the shell expands, such as `-p:Slow=$SLOW`, is not read.

The gate first runs `dotnet restore` in the worktree when these files do not name every package the run needs,
or when a packages folder lacks one.
It does so too when the restore result is older than a file that decides the packages:
the project file, a `Directory.Build.props`, `Directory.Build.targets`, `Directory.Packages.props` or `nuget.config`
in the project's folder or above it,
or a file that the project file or the nearest of those build files imports.
A project with an import whose path cannot be told without evaluating it, such as one with a property or a wildcard,
is restored once in every gate call, since a change there cannot be seen.
An import of an SDK's file, or of the nearest file above by `GetPathOfFileAbove`, is no such import.
A lock file counts only when it fits the packages the project references.
Where the files do not tell, as for a version a property gives or a target framework the lock file lacks,
the gate restores the project unless its restore result is newer than the files that decide its packages.
It does the same for a project that names a `PackageDownload`, which no lock file holds.
Only a run of a .NET tier restores.
A tier of another language sends the .NET packages of such a project only after such a run in the same call restored it,
and otherwise goes without any .NET package, with a warning.
A failed restore leaves the lock files as they were.

These keep a run on the caller's machine, under `--host farm` too, naming the reason:

- a `global.json` where the run's commands run that picks another SDK than the anchor worktree's,
  when the farm does not hold that one;
- a lock file git ignores, since the farm would not be sent it;
- a package at a floating version, such as `2.9.*`, in a project with no lock file;
- a package whose lowest version no feed holds, which a restore warns of with `NU1603`, in a project with no lock file:
  set `RestorePackagesWithLockFile` to true for the project and commit its lock file;
- a package that is still missing after a restore that passed:
  remove the `obj` directory that still names it,
  or give the project a lock file when no feed holds the package;
- a project that has a lock file and names a `PackageDownload`,
  or targets another framework than its SDK's own, such as `net8.0` on SDK 10,
  and whose restore writes its result outside its `obj` directory, as under `UseArtifactsOutput`.

A restore on the farm makes no NuGet vulnerability audit:
the run's `dotnet` commands get `-p:NuGetAudit=false`, which wins over a project that sets `NuGetAudit` itself.
A restore that a script or a test starts does not get the option,
and an audit that fails there counts as a dependency the farm lacks.

## A timing tier

A tier that must run on an unchanged tree, such as a BenchmarkDotNet run, never carries:

```yaml
tiers:
  tier2:
    about: timing run
    command: dotnet run -c Release --project NORCE.Models.Benchmarks -- {args}
    counter: vstest
    slots: all
    manual: true
    carry: false
    timeout_min: 120
```

- `slots: all` waits for every running gate run and blocks every new one until the tier ends:
  the hub's on your machine, and every peer's on a farm.
  See [running a benchmark alone](../guides/gate-farm.md#running-a-benchmark-alone).
- `manual: true` keeps it out of `--upto`.
- `carry: false` runs it whole under every scope form but explicit targets.
  A verify site's verified-tree record, explicit targets, a `covers` that names it
  or a repository with no code yet still skip or narrow it,
  so keep the tier out of darn's gate keys and every `covers`, and never run it through a verify site.

Run it with a direct call:

```
lym gate test --wait --tier 2 -- <benchmark arguments>
```

## A slow tier numbered 3

lym takes `tier3` for the tier that drives a billed LLM session, so a run asks for the operator's leave before testing there.
A hub whose `tier3` only holds slow tests says so:

```
lym config gate --set tiers.tier3.billed=false
```

The tier's command must hold `{args}`.
A run's agent may then run one test of it, named in full:

```
lym gate test --tier 3 --all -- --filter FullyQualifiedName=<Namespace.Class.Method>
```

When the command holds `{targets}`, name the test project before `--` in place of `--all`.
An agent's `--tier` or `--upto` call of `tier3` that names no test or several is refused.

## Refusing raw test runs

```yaml
refuse_raw: ["dotnet test"]
```

The shell guard then refuses an agent's raw `dotnet test` and steers it to `lym gate test`.

## Build processes

lym sets `MSBUILDDISABLENODEREUSE=1`, `DOTNET_CLI_USE_MSBUILD_SERVER=0`
and `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true` in its gate runs,
so no MSBuild node outlives its build and piles up against the user's task limit.
It also sets `DOTNET_CLI_UI_LANGUAGE=en`, since it reads the counts and errors from the English output.

Set neither `MSBUILDENSURESTDOUTFORTASKPROCESSES` nor `MSBUILDNODEWINDOW` in a `build` or tier `env`:
on a later SDK the call then waits on idle nodes until the tier times out.

## The repo-rules lens

A repository's own review rules are lens prose in `lenses.lenses`,
added to the `lenses.fans.review-code` fan the code review reads:

```yaml
lenses:
  repo-rules: |
    Check the repository's own rules.
    Add no argument guards and no try/catch around the repo's own code.
    Report anything else you notice too — emphasis, never exclusion.
fans:
  review-code:
    - code-correctness
    - code-affected-set
    - code-scope
    - repo-rules
```

A fan entry replaces the template's whole list, so repeat the template's lenses before the new one.
