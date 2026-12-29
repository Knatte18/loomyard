# Setting up a .NET hub

This guide sets up a hub's `gate.yaml` so that a card, batch or diff gate builds once
and tests only the classes it touches,
and only the landing gates run the whole solution.
Its worked example is the Models repository, a .NET solution
with fast tests, gated tests behind MSBuild properties and a numerical-baseline project.
Project names below are examples, so use the hub's own.

## The dotnet scoper

A computed, `--base` or `--card` scope of a tier of the `dotnet` row
is the test projects and test classes a change can reach.
A tier is of that row when `gate.languages` lists `dotnet` alone or the tier's `scoper` names it.
`internal/dotnetimpact` derives them from C# and Razor source alone.
It starts from the changed `.cs` files and the types they declare.
It closes that set over every file whose identifiers name a type already in it.
It then selects each test class whose file is in the closure.
A tier whose command holds `{targets}` then runs once per selected test project.
The project is `{targets}` and the selected classes are `{filter}`.
A call that names several test projects also runs the tier once per project, and reports them as one run.
So does a whole run of a tier whose `all_targets` names several.
In each case the run stops at the first project that fails, so the projects after it stay unrun until that project passes and the call is run again.
A change the derivation cannot reason about runs whole, naming the reason on stderr:

- a changed file that is neither inert nor a `.cs` file, such as a `.csproj` or `global.json`
- a `.cs` file outside the tier's `dir`
- a `.cs` file that declares no type
- a test class with no single `.csproj` above it

In a hub of several languages, a changed source file of another one is skipped, as [the languages page](README.md#what-a-change-runs-in-each-language) says.
So is a file in [another tier's folder](README.md#a-file-in-another-tiers-folder) that nothing in the tier's own names.
A tier that a gate key of scope `all` narrows runs whole on such a file instead.

A call of an extension method, or a use of an extension property, counts as naming the class that declares it.
An attribute's short name counts too: `[Retry]` names the class `RetryAttribute`.
Four shapes name or declare a type for more than their own file:

- a `global using static` or a `global using` alias names its type in every file of the project
- a file of top-level statements declares `Program`, which a test names in `WebApplicationFactory<Program>`
- a `.razor` file declares the component it is named after, and names every word it holds
- a non-abstract class with NUnit's `[SetUpFixture]`, its own or inherited,
  selects every test class of its namespace and those below it,
  or of its whole project when it has no namespace

Bound: the closure misses a reference that spells neither a type's name nor an extension member's,
such as a reflection lookup by a computed name or a `foreach` over an extension `GetEnumerator`.
It also misses a name given only in a `Using` item of an MSBuild file or in an `_Imports.razor`,
a test written in a `.razor` file,
and tests that MSTest's `[AssemblyInitialize]` or an xUnit collection fixture named by a string runs around.
The whole gates catch those, so the gate keys below keep the whole solution at landing.

The `dotnet` scoper plans no guard step and no vet step, and `--guards` is refused in a hub none of whose languages takes Go's gate extras.

## Tiers

A tier's command holds `{targets}`, `{filter}` and optionally `{args}`.
A tier's fields, such as `filter` or `timeout_min`, are named relative to its entry, `gate.tiers.<tier>`:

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

`{targets}` renders the selected test project, or for a whole run each word of the tier's `all_targets` in turn,
since `dotnet test` takes one project or solution file.
Name the solution file the build step builds in `all_targets`:
a test project added to the solution then runs at every whole gate with no change to the config.
A list of projects costs an edit of `all_targets` for each new one,
and until then its tests run at no whole gate, the landing's included.
After a whole run the call names on stderr each test project under the tier's `dir` that no declared tier's targets reach,
directly or through a solution file, a solution filter or a directory, with the `lym config gate` call that adds it.
When the longer value would not run, as beside an option, the line names the key to change instead.
The line fails nothing, since a run cannot change the config and a project may be left out on purpose.
Put options in the `command`, never in `all_targets`:
a value holding a word that starts with `-`, or a slash switch such as `/p:Name=value`,
goes into one command, which fails when it names several projects.
A run over several projects stays on the calling machine, and so does any run of a tier with `results: trx`.
For a whole run that may go to the farm, name one solution file and leave `results` out.
`{filter}` renders as `--filter <expression>`, quoted for the platform shell.
Under a narrowed scope the expression is the tier's `filter` ANDed with the selected classes,
and for a whole run it is the tier's `filter` alone, so `{filter}` renders empty for a tier with none.
A `--filter` among the words after `--` replaces the tier's `filter`,
so a call that names one test runs it whatever its category, an NUnit `[Explicit]` class included.
A `filter` is allowed only when the command holds `{filter}`.
A landing tier uses its `filter` only to exclude categories, such as `Category!=Slow`.
The filter applies at whole scope too,
and a filter that matches no test passes the tier vacuously and writes a green entry that later gates carry.

`results: trx` makes the gate read the run from a TRX results file instead of the console text.
It fits only a `vstest` tier whose command holds `{args}`,
since the gate puts
`--results-directory <dir> --logger trx;LogFilePrefix=gate --blame` at the front of the `{args}` words.
The file then decides the counts and failed tests, whatever console logger the call's own words after `--` choose,
and a crashed test host's cause reaches the gate log.
A call whose own words hold a results directory or a `trx` logger is refused, since the gate owns them.
A tier without `results` keeps counting the console summary and logs no crash cause.

`shared_build: true` makes the tier depend on [the build step](#the-build-step), so the tier's command carries `--no-build`.
lym runs that step once per call on this machine, before the tier.
On the farm it runs once per call, as the first command of the call's first such run sent there.
A command without `--no-build` builds again inside its own run, since lym does not read the command.
A build on this machine that exits 128 plus a crash signal's number crashed, as an Internal CLR error's SIGABRT does.
It runs once more after the tier rerun's delay, and the rerun's result is the build's.

A selected class that the tier's `filter` excludes entirely runs no test and passes.
So does a project the tier does not run as a test project.
A gate key of scope `all` may narrow a tier,
by `gate.tiers.<tier>.diff_only` or a low-risk change.
When the tier's command holds `{filter}`, its filter is then read against the selected classes' source:
the call's own `--filter`, else the tier's `filter`.
That covers names, `Category`, `TestCategory`, `Property("Category", …)` and `Trait("Category", …)` attributes.
A tier whose filter can select none of the selected classes runs no test command;
otherwise it runs every selected class.
On Microsoft.Testing.Platform a session that ran zero tests exits 8.
So put `--ignore-exit-code 8` in the command of every tier that holds `{filter}`,
or set `TESTINGPLATFORM_EXITCODE_IGNORE: "8"` in the tier's `env`.

## The build step

`gate.languages.dotnet.build` is the build step of every .NET tier with `shared_build`
that declares no `gate.tiers.<tier>.build` of its own.
A call runs each distinct step once, inside the slots of the first such tier of that step whose run takes slots:

```yaml
languages:
  dotnet:
    build:
      about: build the solution with the gated and baseline projects
      command: dotnet build Models.sln -m -p:RunSlowTests=true -p:RunBaseline=true
      timeout_min: 30
```

It builds the whole solution whatever the tiers' scopes,
and relies on MSBuild's incremental up-to-date checks for the projects a change did not touch.
It restores implicitly, so there is no separate restore step:
NuGet's no-op restore does real work only when a project file or package reference changed.
The properties on the command make the gated and baseline projects test projects,
so the tiers' `--no-build` runs find them built.
A test project the solution does not list is never built, and `dotnet test --no-build` then exits 0 without running a test.
The gate fails such a run when the project's directory holds no `obj/project.assets.json`,
and names the `dotnet sln add` call that puts the project in the solution.
It does not judge a project whose `obj` directory may be moved, such as with `UseArtifactsOutput` or `--artifacts-path`,
by its build files and what they import, the tier's command, the words after `--` or the names in the tier's `env`.
An import whose path a build works out counts as one that may move it,
apart from `$(MSBuildThisFileDirectory)`, which the gate follows, and the search for a `Directory.Build.props` above.
It does not judge a run on the farm either.
lym adds no switch to the command, and the words after `--` never reach it.
Its output passes into the call's output and its own log.
The step has its own `timeout_min`, counted from the slot hold,
and the tier's `gate.tiers.<tier>.timeout_min` starts after the build.

A scope whose changes no test class names still runs the build inside the first `shared_build` tier's slots.
It runs no test command in that tier, so a compile break fails the gate.
A tier that does not opt in runs whole.
A call whose opted-in tiers are all carried, or whose scope is empty, runs no build.
A failed or timed-out build fails every opted-in tier of the call with that step, without running its command.
Each failure names the build's log.
The call exits with the build's code, or 1 for a timeout.

A `shared_build` tier run sent to the farm runs the build there, as the first command of that run.
The farm keeps the tree as a passing build left it,
and the call's later runs with the same step sent there start from that tree and skip the build.
Each farm machine keeps its own builds, so a call whose tiers go to two farm machines builds once on each.
A later run starts from a build made with the tier `env` of the run that built,
for each variable that env sets and neither the call nor the build's `env` sets.
That build ran under that run's own directory, so output that records the tree's absolute path names that run's path.
A kept build counts toward the farm's cache bound, and once a trim drops it the call's next run there builds again.
On the farm the build runs in its `dir`.
It gets the call's own value of each variable the tier's `env` sets and of `GOFLAGS`, then its own `env`.
Its own `timeout_min` adds to the tier's bound.
The `wall` of the run that built holds the build, and a build's timeout or crash reads as the tier's.
A build that fails there fails that tier run alone.
A scope that runs only the build keeps it on this machine.

## Inert paths

`gate.inert_paths` lists glob patterns of files no test reads:

```yaml
inert_paths: ["*.md", "docs/*"]
```

A pattern without a slash matches a path's base name and one with a slash matches the worktree-relative path.
A diff whose changed paths are all inert, untracked files included, runs no listed tier's command,
and a whole gate carries a tier over history that changed only inert files.
Finalize's gate takes such a carry only from a pass a run made on the ancestor's tree,
never from an entry an earlier carry wrote.
On its own tree it reuses only a pass of that tree, or of a tree that the format step alone turned into it.
Bound: a test that reads an inert file is skipped when only that file changes, so list only files no test reads.
The list joins every tier's fingerprint, so changing it voids the green entries written under the old one.

## Unused imports

`gate.unused_imports.remove: true` removes the unused `using` directives of the files a branch changed,
so no agent spends a turn on them and `IDE0005` need not be a build warning.
It is off by default:

```yaml
unused_imports:
  remove: true
  leave_paths: ["src/Windows/", "*.g.cs"]
```

It runs once a row's gates have passed and no agent of the row edits again, just before the formatting.
The command is `dotnet format style <project> --diagnostics IDE0005 --severity hidden --include <files>`,
once per project that holds a changed file.
The severity is `hidden` because that is the diagnostic's default:
under `--severity info` the command exits 0 and removes nothing,
unless the repository's `.editorconfig` raises `IDE0005`.

Removing an import can break code in ways formatting cannot,
so each distinct build step of the .NET tiers, `gate.languages.dotnet.build` by default, runs once after a removal, with no test:

- When it passes, the removal is committed and the gate's pass carries over to it.
- When it fails, the files are put back and the run's parent gets a note.
  No agent is needed.
- A hub with no .NET build step removes nothing, and the run's parent gets a note.

A tier of the `dotnet` row with a build step of its own, `gate.tiers.<tier>.build`, has that step run once too,
and the removal stands only when every one passes.

The build cannot check code outside its own configuration.
An import that only another build property or an unset conditional symbol needs looks unused,
and the build passes without it.
So name such files in `gate.unused_imports.leave_paths`.
A pattern ending in a slash matches every file below that directory,
and any other matches as a `gate.inert_paths` pattern does.

Each run loads and restores the project, and the build adds to that,
so time both on a large solution before you turn the key on.
The worktree's files change on this machine, so the build runs here even when the tiers run on the farm.

## A complexity limit in the build

.NET ships a limit on a method's cyclomatic complexity, the rule
[CA1502](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/quality-rules/ca1502).
It is off by default, and an `AnalysisMode` of `All` does not turn it on either.
Turning it on is the choice of each repository's owner, and it takes three edits in the repository.

Set the severity in `.editorconfig`:

```ini
[*.cs]
dotnet_diagnostic.CA1502.severity = error
```

Set the threshold in a `CodeMetricsConfig.txt` beside the `Directory.Build.props` the projects already use,
beside each one when different projects use different ones,
or at the repository's root when they use none:

```text
CA1502: 40
```

Hand that file to the analyzers in the `Directory.Build.props` beside it, creating one when there is none:

```xml
<ItemGroup>
  <AdditionalFiles Include="$(MSBuildThisFileDirectory)CodeMetricsConfig.txt" />
</ItemGroup>
```

MSBuild imports only the nearest `Directory.Build.props` above a project,
so a project with a nearer one does not read the root's file unless that one imports it.

- **Severity:** with `error` a violation fails the build step, so a run fixes it like any other build error.
  With `warning` the build and the gate pass and no agent is asked to act on it,
  unless the repository treats warnings as errors.
- **Older targets:** code analysis is on by default only for projects that target .NET 5 or later.
  Others need `<EnableNETAnalyzers>true</EnableNETAnalyzers>`.
- **First threshold:** take the highest value already in the repository, and lower it later.
  To find it, first turn the analyzers on for older targets,
  then set the severity to `warning` and a low threshold such as `CA1502: 10`,
  and run the build step's command once with `--no-incremental` added;
  add `-p:TreatWarningsAsErrors=false` when the repository treats warnings as errors.
  Read the highest complexity the CA1502 warnings name, then set that value and severity `error`.
  When no warning comes, any threshold from 10 up passes.
  The rule checks all the code, not only what a branch changed,
  so a lower threshold fails every run on code it never touched.
  A method breaks the rule when its complexity is greater than the threshold,
  so the highest value is the lowest threshold the build passes with.
  Without a threshold of your own the limit is 25.

## Gate keys

The recommended keys for a .NET hub keep the whole solution to the landing gates:

```yaml
gates:
  card: {tiers: [0], scope: card}
  batch: {tiers: [0], scope: card}
  weave: {tiers: [0], scope: diff}
  darn-write: {tiers: [0], scope: own}
  code-burler-fix: {tiers: [0], scope: own}
  pr-review: {tiers: [0], scope: diff}
  finalize: {tiers: [0], scope: all}
  adopt: {tiers: [0], scope: all}
```

Under the dotnet scoper, scope `own` runs as scope `diff`.

A landing key may list more tiers than the card keys, such as one that runs the slow category.

Finalize is then the one planned whole-solution run per task.
It carries that run from the green record when no commit landed between,
and over a fix or a moved parent that changed inert files alone.
It runs whole again after a fix or a moved parent changed any other file.
When the hub sets `gate.inert_paths` and every file the branch changed matches them, the Finalize gate runs no tier,
except a tier with `carry: false`, which runs whole unless the repository holds no code yet.

## Where the gates run

On a hub with a farm, choose `beam.gate_host` by the size of the solution:

- **`auto`, the default, for a small solution**, whose tier takes seconds on the caller's own machine.
  Each run then goes where it is expected to finish first.
  In [a trial on a small solution](../research/csharp-farm-trial.md)
  a tier that took 2 s on the caller's machine took 14 to 41 s on the farm, after a wait for a slot of up to 218 s.
- **`farm` for a large one**, whose runs would load the caller's machine for long.
  A tier the farm does not take still runs on the caller's machine; `## Tiers` above names two such cases.
  So does every run while no linked peer runs tiers for the caller's machine.
  Any other run fails when no farm can take it,
  and is refused when the packages of a project it reaches cannot be restored on the caller's machine.

Set it from the prime worktree, such as `lym config beam --set gate_host=farm`.
Under `auto` the Finalize gate prefers a farm with a free slot.
It waits up to two minutes in all for one expected back, and then runs on the caller's machine;
`local` keeps it there from the start.
The runs named above that stay on the caller's machine under `farm` stay there under every value.

## A timing tier

A tier that must run on an unchanged tree, such as a BenchmarkDotNet run, never carries.
It takes the pool's exclusive lock:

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

The tier sets no `results`, so the gate adds no result words to the benchmark program's `{args}`.
`slots: all` waits for every running holder to finish.
It then blocks every new gate run of the hub until the tier ends,
so other worktrees' gate runs wait while their agents keep working.
`manual: true` keeps it out of `--upto`.
`carry: false` keeps the green record from carrying it or recording it,
and runs the tier whole under every scope form but explicit targets.
Run it only through a direct call, which passes `--wait` so it runs its drain in-process to its end:

```
lym gate test --wait --tier 2 -- <benchmark arguments>
```

These still skip or narrow a `carry: false` tier:

- a verify site's verified-tree record
- explicit targets
- a listed tier whose `covers` names it
- a repository that holds no code yet, for a tier whose command takes targets

So keep the tier out of darn's gate keys and out of every tier's `covers`, and never run it through a verify site.

## A slow tier numbered 3

lym takes `tier3` for the tier that drives a billed LLM session, so a run asks for the operator's leave before any test there.
A hub whose `tier3` only holds slow tests says so:

```
lym config gate --set tiers.tier3.billed=false
```

A run's agent may then run one test of the tier by itself, named in full:

```
lym gate test --tier 3 --all -- --filter FullyQualifiedName=<Namespace.Class.Method>
```

When the tier's command holds `{targets}`, name the test project before `--` in place of `--all`.
The gate refuses a run agent's `--tier` or `--upto` call of `tier3` that names no test or several,
such as one with `FullyQualifiedName~`, `|` or `&` in its filter.
The hub's orch and the operator may still run more of the tier.
The tier's command must hold `{args}`.

## Refusing raw test runs

```yaml
refuse_raw: ["dotnet test"]
```

With `gate.refuse_raw` listing it, the shell guard refuses an agent's raw `dotnet test`
and steers it to `lym gate test`.

## Build processes

lym sets `MSBUILDDISABLENODEREUSE=1` and `DOTNET_CLI_USE_MSBUILD_SERVER=0` in every gate run and agent pane it starts.
No MSBuild worker node or MSBuild server then outlives the build that started it.
Otherwise idle reuse nodes from parallel agents' builds pile up until the user's task limit refuses every fork.
What calls still save is running each build step once per call and the `--no-build` test runs, not warmth across calls.
The shared compiler server is left at the SDK's default.
Every gate run also gets `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true`,
since the SDK's background workload update check is the likely cause of an `Internal CLR error` that aborts `dotnet`.
A warm node holds none of the child's output pipe, so a call ends when the build or test process does.
Set neither `MSBUILDENSURESTDOUTFORTASKPROCESSES` nor `MSBUILDNODEWINDOW` in a `build` or tier `env`:
on a later SDK either leaves a Unix node's output unredirected,
and the call then waits on idle nodes until `gate.tiers.<tier>.timeout_min`.
A tier's own `env` is applied after these values, so a hub that wants warm nodes for a tier sets them there;
a `build` `env` likewise.

## The repo-rules lens

The Models review rules are lens prose in the hub's `lenses.lenses`.
They are added to the `lenses.fans.review-code` fan the code review reads:

```yaml
lenses:
  models-rules: |
    Check the repository's own rules.
    No test in the test projects runs, mirrors or references a Program demonstration, so grep the test projects for Program0NN_.
    Comparisons against stored output live in NORCE.Models.NumericalBaseline alone, while an in-process test may byte-compare two arms it builds itself.
    Add no argument guards and no try/catch around the repo's own code.
    Report anything else you notice too — emphasis, never exclusion.
fans:
  review-code:
    - code-correctness
    - code-affected-set
    - code-scope
    - models-rules
```

A fan entry replaces the template's whole list,
so the entry above repeats the template's lenses and appends the new one.

## Before installing

Take a `lym gate report` baseline on OSL-1046 before installing a new binary,
so the machine's tier run totals can be compared after:

```
lym gate report --slug <slug>
```

A report row totals the build step's runs and time apart, in `build_runs` and `build_seconds`.
