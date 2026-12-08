// redfirstdoc.go holds the package documentation's Red-first verb section:
// how `lym gate red-first` runs a change's tests on the base's code under each scoper, and what its exit codes mean.

// # Red-first verb
//
// `lym gate red-first --gate <key> [--base <rev>]` proves that a bug fix's test was red before the fix.
// A gate on a bug fix's writer row runs it as a subprocess and reads its exit code.
// The base is `--base`, else the merge base with the parent branch.
// A worktree with no parent branch and no `--base`, the prime's case, and a `--base` that names no commit are refused.
// `--gate` is required, and its refusal comes before hub resolution.
// A diff with no added or changed test is refused with exit `gateslot.RedFirstNoTestExit`,
// whose way forward is a recorded decision whose title opens `gateslot.NoTestSeamTitle`.
// A hub whose language row names the red-first kind none exits `gateslot.RedFirstUnjudgedExit`.
// A red-first gate passes that exit.
//
// Under the go scoper the verb puts the base's production code back with a Go build overlay.
// It runs the key's tiers once in this process, once per package that holds a changed test.
// The `{args}` are `-overlay=<file>` and `-run=^(<names>)$`.
// The overlay maps each changed production `.go` file of the module to its text at the base.
// It maps a file the base lacks to the empty path.
// It maps each changed non-Go file a base production file embeds to its base text.
// Test files and every other changed non-Go file keep their working-tree text.
// The key's lints and scope never run, and each tier's command must hold `{args}`.
//
// Under the dotnet scoper the changed tests are the test methods `dotnetimpact.ChangedTests` names in the changed files.
// Each belongs to the `.csproj` of the nearest directory above its file.
// The verb writes the base's tree into a temp checkout through fabric.
// Every changed file whose nearest `.csproj` is one of those test projects keeps its working-tree text there.
// It runs the key's tiers that hold `{targets}` once per test project, with the request's checkout root on the checkout.
// So the shared build and each tier build and run the base's production code with the changed tests.
// The one target is the project's absolute path in the checkout.
// Each test's `FullyQualifiedName~<Class>.<Method>` term fills `{filter}`.
// A failed test is red when the failure report names its method, bare, with arguments or fully qualified.
// With none named, a C# compile error in a file of the test project makes every test of the project red.
// A test that reads a member only the change adds does not build on the base.
// The envelope then lists the error under `build_errors`.
// The verb exits `gateslot.RedFirstUnjudgedExit` when no changed test is a method of a non-abstract class.
// It exits so too when a test file's directory chain holds no `.csproj` or its nearest holds two.
// It exits so too when no tier of the key holds `{targets}`.
// It exits so too when a project's tier run discovered no test:
// its filter selected none, or a restore or build failure ended the run before any test ran.
//
// The python-checkout and typescript-checkout kinds share one checkout run; each kind selects its changed tests.
// The verb writes the base's tree into a temp checkout through fabric.
// Every changed file the language's import reader puts on the test side keeps its working-tree text there.
// The language's directory of installed packages is `.venv` or `node_modules`.
// It is linked into the checkout through `fslink` from the worktree root and from each tier's `dir`.
// When none of them holds it, the hub's `gate.build` runs once in the worktree, on this machine, before the link;
// that build holds one gate slot and gets the gate's child environment.
// A build that fails, or that makes no such directory, fails the call with exit 1.
// So does a hub that declares no `gate.build` for such a worktree, and the refusal names the build to declare.
// Each tier the kind fits runs once, with the checkout as its root, and writes its own JUnit file outside the checkout.
// The verdict reads that file whatever the tier's exit code.
// The checkout's tiers run no shared build unless the row sets `red_first_shared_build`, as the dotnet row does.
//
// Under the python scoper the changed tests are the test functions `pythonimpact.ChangedTests` names.
// A tier fits when it holds `{targets}` and sets `results: junit`.
// Each test's node id fills `{targets}`: its file's absolute path in the checkout, then its classes and name.
// A test is red when a failed or errored test case names it, or a collection error names its file.
// Bound: an editable-mode package reads the worktree's sources unless `pythonpath` or a flat layout wins.
//
// Under the typescript scoper the changed tests are the changed test files of the row the working tree still holds.
// A tier fits when it holds `{targets}` and has counter `vitest`, and its `dir` must be vitest's root.
// Its targets are the changed files under its `dir`, relative to it; a tier whose `dir` holds none runs nothing.
// Each test case's classname and each test suite's name are joined to the tier's `dir` before they are matched.
// The judgement runs in order: no readable JUnit file judged none of the tests;
// a failed or errored test case of a changed file, or a test suite of it recording a failure or error, is red;
// a changed file no test case ran is unjudged; any other run is green.
// A run whose test cases name no changed file names vitest's root as the cause.
// A run with no test case at all names a test file that failed to load.
// Bound: a test file vitest records neither as a test case nor as a failing suite reads unjudged.
//
// The exit code is the contract:
//   - 0 when a changed test failed on the base.
//     The envelope lists the red tests as `<package>.<Name>` under the go scoper.
//     Under the dotnet scoper it lists them as `<Class>.<Method>`, under the python scoper by node id,
//     and under the typescript scoper by file.
//   - `gateslot.RedFirstGreenExit` when every changed test passed on the base, which does not show the bug.
//   - `gateslot.RedFirstNoTestExit` when the diff adds or changes no test.
//   - `gateslot.RedFirstUnjudgedExit` when the hub's language row names the red-first kind none,
//     or when a C# change's tests cannot be selected or run.
//     So it is when a Python or TypeScript change's tests cannot be run or one ran in no tier.
//   - 1 for a refusal, for a failed build the checkout needs,
//     and for a run that ran tests and judged none of them, such as a timeout or a crash.
//   - 128 plus the signal number after a terminating signal.
//
// The green exit's way forward names a second path, for a change that fixes no bug.
// That path is a recorded decision whose title opens `gateslot.NoBugFixedTitle`.
//
// A test is red when `gateslot.NamedFailedTests` names its package and name in the output,
// or `gateslot.PackagesFailedOutsideTests` names its package, so a test that does not build on the base counts as red.
// Bound: `go.mod` and `go.sum` are not put back.
// Bound: a changed non-Go file that the code reads at run time, rather than embeds, keeps its working-tree text.
// Bound: under the go and dotnet scopers, a test that every tier of the key skips counts as passing.
// Bound: a `lym` binary a tier prebuilds is built from the working tree, not from the base.
package gatecli
