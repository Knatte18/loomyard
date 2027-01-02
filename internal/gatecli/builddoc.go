// builddoc.go holds the package documentation's section on the build step that tiers share, here and on the farm.

// # Build step
//
// A build step declares a shell command that `shared_build: true` tiers depend on.
// A tier's step is its own `gate.tiers.<tier>.build`, or else its language's `gate.languages.<language>.build`.
// Steps with one command and one directory are one build, which runs once per call here, whichever tiers declare it.
// The first such tier in plan order whose run takes slots runs its build inside its slots, before its own command.
// A call whose opted-in tiers are all carried or empty runs no build; a `carry: false` tier runs it before its command.
// A `shared_build` tier with no invocation takes its slots only to run the build,
// so a compile break still fails the gate.
// A tier with nothing to test, in a repository with no code or with no package in any run directory, runs no build.
// The command runs in the build's `dir` with the call's environment plus the build's `env`.
// The words after `--` never reach it.
// The build's own `timeout_min` counts from the hold.
// A timeout kills the tree, exits 1 and prints `gateslot.BuildTimeoutLine`.
// The build writes a run record with `build` true and scope form `build`, and prints `gateslot.BuildSummaryLine`.
// A failed build is a failed run counted before its tier, and every tier that opts into it from there on runs no command:
// its record has outcome failed, the build's exit code and `blocked_by` the build's log.
// Tiers that do not opt in, and tiers with another build, still run.
// Messages name a language's build `build of <language>`, and one a tier declares `build of tier<N>`.
// A build whose shell could not start ran no build, so the next opted-in tier runs it before its command.
// That holds after a budget re-run on this machine that such a refusal left unmeasured.
// `lym gate report` totals build records apart, in `build_runs` and `build_seconds`.
// Bound: a `shared_build` tier whose command lacks `--no-build` builds again inside its own run; lym does not read it.
//
// A `dotnet test --no-build` run of a project the build leaves out would test the binaries of some earlier build.
// So would one in another build configuration than the build's.
// The run of such a project fails without starting, and the line names the way forward, such as a `dotnet sln add` call.
// A tier run that names such a project stays on this machine, so it fails the same way whatever the call's host.
// A solution or solution filter among the targets is judged by the C# test projects it lists.
// A build takes the projects that its command names or that a solution or solution filter named there builds.
// A command that names none builds the solution or project file of its `dir`.
// A build also takes what such a project references, directly or through others.
// Bound: a reference through a property such as `$(SolutionDir)` counts for every project whose path ends as it does.
// One that is a property alone counts for every project, so no project is then told to be left out.
// Bound: this is judged only for a build command made of `dotnet` calls that name what they build.
// A script, a `dotnet run`, a `.proj` file, a shell variable, a pipe or a quoted space leaves every project unjudged.
// Bound: a project whose build files set a configuration or an output path is tested in whatever configuration.
//
// A `shared_build` tier run sent to the farm runs the build there as its first command.
// The run names the call's id with a digest of the build's command and directory as the build's key.
// The farm keeps the tree as a passing build left it under that key.
// A later farm run of the call with that build, a budget re-run included, starts from that tree and skips the build,
// so the farm runs each build once per call, and that run's log says it reused the build.
// A kept build is a cache item of the farm, so once a trim drops it the call's next farm run builds again.
// The build runs in the build's `dir` in the farm's tree, with the build's `env` over the run's environment,
// and the build's `timeout_min` adds to the tier's bound.
// The build also gets the call's own value of each variable the tier's `env` sets and of `GOFLAGS`,
// so it builds as a local build does, and the build's own `env` wins over them.
// A variable the call's environment lacks keeps the tier's value, since a sent entry cannot unset it.
// A build that fails there fails that tier run with the build's exit code; it writes no build record and blocks no tier.
// The farm's result names no command that ended the run,
// so a farm build's timeout reads as the tier outliving its summed bound,
// and a build killed by a crash signal with no failing test reads as a crash of the tier's test runner.
// Bound: each farm machine keeps its own builds, so a call whose tiers go to two farm machines builds once on each.
// Bound: a later farm run starts from the build as the run that built it made it.
// That build got that run's tier `env` for each variable the env sets and neither the call nor the build's `env` sets.
// It ran under that run's own directory, so output that records the tree's absolute path names that run's path.
// Bound: the farm record of the run that built counts the build in its `wall`, while a local record does not,
// so the machine choice weighs that farm run with its build against a local run without it.
// A run of the build alone, whose scope selected no test class, stays on this machine.
// A tier rerun on this machine after its farm attempt runs its build first, unless the call already ran it.
// A `vstest` farm run sends back TRX files for its skip reasons, and a line names the skips whose reasons it lacks.
package gatecli
