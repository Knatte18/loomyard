// redfirstdoc.go holds the package documentation's section on the Red-first verb,
// which judges a change's tests on the base's code under each scoper and gives the verb's exit codes.

// # Red-first verb
//
// `lym gate red-first --gate <key> [--base <rev>]` proves that a bug fix's test was red before the fix.
// The base is `--base`, else the merge base with the parent branch.
// `--gate` is required.
//
// Under the go scoper the tests run against the base's production code.
// The key's tiers run once per package that holds a changed test.
// The `{args}` placeholder holds `-overlay=<file>` and `-run=^(<names>)$`.
// A changed production file the base lacks is absent from the run.
// Changed non-Go files that a base production file embeds take their base text.
// Test files and every other changed non-Go file keep their working-tree text.
// The key's lints and scope do not run,
// and each tier's command must hold `{args}`.
//
// In a hub of several languages the verb runs once per language that a changed file may hold a test of.
// Each run takes the key's tiers of that language alone, under that language's scoper.
// A language whose row names the red-first kind none, or that no tier of the key is of, is unjudged.
// It counts once a changed file is a test file by its row, or any of its code when the row names no test-file pattern.
// An inert file counts for no unjudged language.
// A row that names no source file counts once a changed file is none of these:
// an inert file, another language's code, another language's build configuration.
// A deleted file counts for no language.
// One envelope covers every language, and the first of these ends that a language has gives the exit code:
// a red test, a refusal, unjudged tests, green tests and no test.
// The envelope of a red call lists the languages it did not judge under `unjudged`, each with its reason.
// A hub of one language always runs that language.
//
// Under the dotnet, python and typescript scopers the tests run in a checkout of the base.
// It holds the commit's files alone, so a file git ignores, such as a local settings file, is not there.
// The tests that fail there therefore run once more, in a checkout of the base with every change of the working tree.
// A test is red only when it passes in that second run.
// Under the python and typescript scopers, each tier that found it failing must also run it there.
// The dotnet scoper passes none of a project's tests when its run names a failure and is then cut short.
// A timeout and a crash cut a run short.
// One that does not pass there is unjudged, and the reason names files and directories git ignores in the worktree.
// When another test is red, the envelope lists that reason under `unjudged`.
//
// Under the dotnet scoper the changed tests are the test methods the diff adds or changes.
// Each belongs to the `.csproj` nearest above its file.
// A changed method of an abstract class cannot be selected by name and is not run;
// when the diff's changed tests are all such methods, the verb exits `gateslot.RedFirstUnjudgedExit`.
// Every changed file whose nearest `.csproj` is one of those test projects keeps its working-tree text.
// The key's tiers that hold `{targets}` run once per test project.
// The shared build and each tier build and run the base's production code with the changed tests.
// The one target is the project's absolute path in the checkout.
// Each test's `FullyQualifiedName~<Class>.<Method>` term fills `{filter}`.
// A failed test is red when the failure report names its method, bare, with arguments or fully qualified.
// With none named, a C# compile error in a file of the test project makes every test of the project red.
// A test that reads a member only the change adds does not build on the base.
// The envelope then lists the error under `build_errors`.
//
// The python-checkout and typescript-checkout kinds share one checkout run.
// Each kind selects its own changed tests.
// Changed files the language counts as test-side keep their working-tree text.
// The language's directory of installed packages is `.venv` or `node_modules`.
// When neither the worktree root nor any tier's `dir` holds it, the build steps of the tiers that fit the kind run first.
// Each distinct one runs once in the worktree.
// When some of those directories hold it, only tiers' own builds run.
// Such a build is that of a tier with a changed test to run, whose `dir` and the worktree root both hold none.
// Each tier that fits the kind runs once, with the checkout as its root.
// The verdict reads each tier's JUnit file whatever its exit code.
// The checkout's tiers run no shared build unless the row sets `red_first_shared_build`, as the dotnet row does.
//
// Under the python scoper the changed tests are the test functions the diff adds or changes in the changed test files.
// A tier fits when it holds `{targets}` and sets `results: junit`.
// Each test's node id fills `{targets}`: its file's absolute path in the checkout, then its classes and name.
// A test is red when a failed or errored test case names it, or a collection error names its file.
// Bound: an editable-mode package reads the worktree's sources unless `pythonpath` or a flat layout wins.
//
// Under the typescript scoper the changed tests are the changed test files of the row the working tree still holds.
// A tier fits when it holds `{targets}` and has counter `vitest`;
// its `dir` must be vitest's root.
// Its targets are the changed files under its `dir`, relative to it.
// A tier whose `dir` holds none runs nothing.
// The first of the following rules that applies decides.
// Without a readable JUnit file, every test is unjudged.
// A failed or errored test case of a changed file, or a test suite of it recording a failure or error, is red.
// A changed file that no test case ran is unjudged.
// Any other run is green.
// Bound: a test file vitest records neither as a test case nor as a failing suite reads unjudged.
//
// The exit code is the contract:
//   - 0 when a changed test failed on the base
//     and, under the dotnet, python and typescript scopers, passed there with every change in place.
//     The envelope lists the red tests as `<package>.<Name>` under the go scoper.
//     Under the dotnet scoper it lists them as `<Class>.<Method>`, under the python scoper by node id,
//     and under the typescript scoper by file.
//   - `gateslot.RedFirstGreenExit` when every changed test passed on the base, which does not show the bug.
//   - `gateslot.RedFirstNoTestExit` when the diff adds or changes no test;
//     its way forward is to add a test that fails on the merge base and passes with the fix,
//     or, when the bug has no seam a test can reach, to record a decision whose title opens `gateslot.NoTestSeamTitle`.
//   - `gateslot.RedFirstUnjudgedExit` when the tests are of a language that is unjudged,
//     or when a C# change's tests cannot be selected or run.
//     So it is when a Python or TypeScript change's tests cannot be run or one ran in no tier,
//     or when no test that failed in a checkout of the base passes there with every change in place.
//     A red-first gate passes that exit.
//   - 1 for a refusal, a failed build the checkout needs, or a run judging none of its tests, such as a timeout or a crash.
//   - 128 plus the signal number after a terminating signal.
//
// The green exit's way forward names a second path, for a change that fixes no bug.
// That path is a recorded decision whose title opens `gateslot.NoBugFixedTitle`.
//
// A test is red when the output names its package and name as failed,
// or names its package as failed outside its tests,
// so a test that does not build on the base counts as red.
//
// Bound: `go.mod` and `go.sum` are not put back.
// Bound: a changed non-Go file that the code reads at run time, rather than embeds, keeps its working-tree text.
// Bound: under the go and dotnet scopers, a test that every tier of the key skips counts as passing.
// Bound: a `lym` binary a tier prebuilds is built from the working tree, not from the base.
package gatecli
