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
// The `lym` binary of a tier with `prebuilt_lym` is built from that same code.
// Test files and every other changed non-Go file keep their working-tree text.
// So does a package that serves tests alone, so a new test may call a new helper:
// it imports `testing` or a word of its path opens with `test`, and only test files and other such packages import it.
// Such a package takes the base's text when it holds a changed test file of its own.
// It does so too when the diff changes no other production code, since it is then what the diff fixes.
// Production code there is a Go file of a package, or a file that one embeds.
// A test changed when its function did, or a declaration of its package's test files that it reaches by name.
// So a row added in a helper changes each test that calls the helper, directly or through others.
// The same holds for a helper in a package that serves tests alone and keeps its working-tree text:
// it changes each test that reaches it through an import, directly or through other such packages.
// A helper that many packages use marks many tests, and each of their packages runs in turn.
// Bound: a change to a helper in another package that takes the base's text changes no test.
// Nor does a change reach a test through such a package, although the changed helper keeps its working-tree text.
// Nor does one to a method no test code names although its type is, as when production code calls it on a fake.
// Nor does one to `TestMain` or an `init` function.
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
// The member or type a data attribute names, such as `TestCaseSource` or `MemberData`, is part of its method.
// So is a helper the method reaches by name, directly or through others, in a file that declares tests.
// A helper in a project that serves tests alone counts too, when the diff changes other production code in a `.cs` file.
// Each belongs to the `.csproj` nearest above its file.
// A changed method of an abstract class cannot be selected by name and is not run;
// when the diff's changed tests are all such methods, the verb exits `gateslot.RedFirstUnjudgedExit`.
// In those test projects, every changed file that declares a test class or is no `.cs` file keeps its working-tree text.
// So does a file with a changed source of a changed test's data, such as a new row in a `ClassData` type.
// A source is changed when the text of the type, of a part of it or of a type it derives from differs from the base's.
// It lies in a test project or in one that serves tests alone; in any other project it may be the fix.
// So does a `Directory.Packages.props` anywhere that only gains `PackageVersion` items of packages it did not name.
// Without them a test project that references such a package does not restore.
// So does every changed file of a project that serves tests alone:
// a word of its path opens with `test`, and only test projects and other such projects reference it.
// Such a project's files are kept when the diff changes production code.
// That is a `.cs` file that declares no test and lies outside two kinds of project:
// those that serve tests alone and test projects whose path names tests.
// So is a file of another kind in a project of neither kind that holds no changed test.
// An inert file, a Markdown file and another language's code or build configuration never count.
// Without such a change they are what the diff fixes, and take the base's text.
// Another `.cs` file of a test project may be a test helper or the code under test, so it takes the base's text first.
// That holds too for a test project with no changed test whose path names tests,
// and no changed file of such a project counts as production code.
// Beside such a file, and without production code, the files of a project that serves tests alone are treated as it is.
// When the tests of a project do not build so, the files take their working-tree text,
// and each test project whose tests did not build or were not judged runs once more.
// Tests that then pass are unjudged, since such a file may be the fix:
// the verb exits `gateslot.RedFirstUnjudgedExit` and names the files.
// The key's tiers that hold `{targets}` run once per test project.
// The shared build and each tier build and run the base's production code with the changed tests.
// The one target is the project's absolute path in the checkout.
// Each test's `FullyQualifiedName~<Class>.<Method>` term fills `{filter}`.
// The term of a generic fixture, or of one that takes arguments, is `FullyQualifiedName~<Class>`:
// the runner puts the arguments between the two names.
// That of a fixture that `TestName` or a `[TestFixtureSource]` may name is `FullyQualifiedName~.<Method>`:
// the runner puts that name in place of the class's.
// A result in that namespace that ends in the method's name counts for the test.
// One that lies in a test class there that has no name of its own does not.
// Each `vstest` tier writes TRX files for the run, whether or not it sets `results: trx`.
// The words that ask for them follow `{targets}` when the command holds no `{args}`.
// A tier on the testing platform of a `global.json` writes them only when it sets `results: trx`.
// A failed test is red when a TRX file names its class and method, whatever name the test displays.
// So is a changed test that was running when the test host died.
// A run that also timed out, was refused or gives a reason for judging no code counts no running test so.
// VSTest's blame file names such a test, or else the crash's stack trace in the TRX file does.
// NUnit records a case that `TestName` renames by that name in the method's place.
// So a failed result of the fixture also counts when it names no test method there.
// That holds for a test that an attribute argument or a data source may rename.
// A test no TRX file names is red when the failure report names its method, bare, with arguments or fully qualified.
// With none failed, a C# compile error in a file that serves the tests makes every test of the project red.
// Such a file is one of the test project or of a project that serves tests alone.
// A test that reads a member only the change adds does not build on the base.
// The envelope then lists the error under `build_errors`.
//
// The python-checkout and typescript-checkout kinds share one checkout run.
// Each kind selects its own changed tests.
// Changed files the language counts as test-side keep their working-tree text.
// So does a source file that serves tests alone:
// a word of its path opens with `test`, and only test-side and other such files import it.
// Such a file takes the base's text when the diff changes no other production code.
// That code is a source file that is neither test-side nor such a file.
// So is another file that is not test-side.
// An inert file, a Markdown file and another language's code or build configuration never count.
// A TypeScript tree in which an import may stay unresolved has no file that serves tests alone.
// Such a tree has a tsconfig file setting `paths` or `baseUrl` outside the root `tsconfig.json` and what it extends.
// So is one whose `package.json` sets `workspaces` or `imports`.
// What a package's configuration sets, for a tsconfig file that extends it, is not read.
// Bound: in such a tree a helper outside the test directories takes the base's text,
// so a test that needs its change counts as red.
// The language's directory of installed packages is `.venv` or `node_modules`.
// When neither the worktree root nor any tier's `dir` holds it, the build steps of the tiers that fit the kind run first.
// Each distinct one runs once in the worktree.
// When some of those directories hold it, only tiers' own builds run.
// Such a build is that of a tier with a changed test to run, whose `dir` and the worktree root both hold none.
// Each tier that fits the kind and has a changed test to run runs once, with the checkout as its root.
// The checkout's `.venv` is one link to the worktree's.
// Its `node_modules` is a directory with a link per package.
// There is one at the worktree root, in each tier's `dir` and beside every tracked `package.json`.
// npm makes a package that is a workspace member a link to its folder in the worktree.
// The checkout's link leads to its own folder instead.
// The verdict reads each tier's JUnit file whatever its exit code.
// The checkout's tiers run no shared build unless the row sets `red_first_shared_build`, as the dotnet row does.
//
// Under the python scoper the changed tests are the test functions the diff adds or changes.
// A helper or fixture that a test reaches by name, directly or through others, is part of it.
// It stands in the test's file, in a test-side file that file imports or in a `conftest.py` above.
// A tier fits when it holds `{targets}` and sets `results: junit`.
// Each test's node id fills `{targets}`: its file's absolute path in the checkout, then its classes and name.
// A tier leaves out a test whose file lies in another tier's folder, as a narrowed run does.
// A test is red when a failed or errored test case names it, or a collection error names its file.
// Bound: an editable-mode package reads the worktree's sources unless `pythonpath` or a flat layout wins.
//
// Under the typescript scoper the changed tests are the changed test files of the row the working tree still holds.
// A test file counts as changed too when it imports a changed test-side file, directly or through others.
// Bound: it does not for a helper its import reaches only through a workspace package's name.
// The same holds for one reached through a `package.json` `imports` subpath.
// Nor does it through a tsconfig file other than the root `tsconfig.json` and what that extends.
// Nor does it for a vitest `setupFiles` entry, which no test file imports.
// A tier fits when it holds `{targets}` and has counter `vitest`;
// its `dir` must be vitest's root.
// Its targets are the changed files under its `dir`, relative to it.
// A tier whose `dir` holds none runs nothing.
// The first of the following rules that applies decides.
// Without a readable JUnit file, every test is unjudged.
// A failed or errored test case of a changed file, or a test suite of it recording a failure or error, is red.
// A changed file that no test case ran is unjudged.
// A run that failed all the same, as for an unhandled rejection, may still show the bug.
// It makes every changed file it ran red when a test case names each changed file under the tier's `dir`.
// It judges none of them when it held a test file the change does not touch.
// The run with every change follows this rule only for the files that the rule made red on the base.
// It also takes the changed files that such a run on the base held without running a test of them.
// Any other run is green.
// Bound: a test file vitest records neither as a test case nor as a failing suite reads unjudged.
// Bound: a workspace member whose entry point is a file git ignores, such as build output, is not there to import.
// Bound: a third-party package that imports a workspace member gets the worktree's.
//
// The exit code is the contract:
//   - 0 when a changed test failed on the base
//     and, under the dotnet, python and typescript scopers, passed there with every change in place.
//     The envelope lists the red tests as `<package>.<Name>` under the go scoper.
//     Under the dotnet scoper it lists them as `<Class>.<Method>`, under the python scoper by node id,
//     and under the typescript scoper by file.
//   - `gateslot.RedFirstGreenExit` when every changed test passed on the base, which does not show the bug.
//   - `gateslot.RedFirstNoTestExit` when the diff adds or changes no test and none of the unjudged cases below holds;
//     its way forward is to add a test that fails on the merge base and passes with the fix,
//     or, when the bug has no seam a test can reach, to record a decision whose title opens `gateslot.NoTestSeamTitle`.
//   - `gateslot.RedFirstUnjudgedExit` when the tests are of a language that is unjudged,
//     or when a C# change's tests cannot be selected or run, or build only with a changed file that may be the fix.
//     So it is when a C# change holds no changed test but a changed file of a test project that may hold a test's data,
//     such as a `.json` file, or an `.fs` or `.vb` file of one; the reason names each.
//     So it is when a Python or TypeScript change's tests cannot be run or one ran in no tier,
//     or when no test that failed in a checkout of the base passes there with every change in place.
//     A red-first gate passes that exit.
//   - 1 for a refusal, a failed build the checkout needs, or a run judging none of its tests, such as a timeout or a crash.
//     When a C# test host died, the reason names the tests that it was running.
//     So it is for a C# test run that passed with no test summary the gate can read,
//     or failed with no test run and nothing to explain it:
//     no restore or build error with its code, no crash, no lost prebuilt binary and no refused config.
//     A test project the diff adds that was never built in the checkout is unjudged instead.
//     So is one that passed with no summary and has no restore output beside it, as when that output is moved.
//   - 128 plus the signal number after a terminating signal.
//
// The green exit's way forward names a second path, for a change that fixes no bug.
// That path is a recorded decision whose title opens `gateslot.NoBugFixedTitle`.
//
// A test is red when the output names its package and name as failed,
// or names its package as failed outside its tests,
// so a test that does not build on the base counts as red.
//
// Bound: a test helper whose path does not name tests takes the base's text under the go, python and typescript scopers.
// It does so under dotnet too when it lies in a project of its own.
// A new test that needs its change then does not build and counts as red.
// Go's exception is a helper package that imports `testing`.
// Bound: under the dotnet scoper, another `.cs` file of a test project that declares no test first takes the base's text.
// When the tests build so, one that fails only for the old text of a helper counts as red.
// The verdict cannot tell this from code under test in the same project, whose change such a test does show.
// Bound: a changed source of a changed test's data may stand in the file that holds the fix.
// In a test project, or one that serves tests alone, that file is kept, and a test that shows the bug passes on the base.
// Bound: a `Directory.Packages.props` that also changes a version takes the base's text.
// The restore of a test project that references a package the file gains then fails, which leaves its tests unjudged.
// Bound: a version added there to pin a package that others bring in is kept, also when that pin is the fix.
// Bound: under the dotnet scoper, a result is matched by its class name.
// One that records an NUnit fixture's new name in the class's place names no test.
// Bound: `go.mod` and `go.sum` are not put back.
// Bound: when the base's code of `cmd/lym` does not build with them, a tier run that has to build it is refused.
// Its tests are then not judged.
// A tier with `prebuilt_lym` builds it only when a test it runs may use the binary,
// so a test that calls the code in process needs no such build.
// Bound: a changed non-Go file that the code reads at run time, rather than embeds, keeps its working-tree text.
// Bound: under the go and dotnet scopers, a test that every tier of the key skips counts as passing.
// Bound: a binary that a test builds itself is built from the working tree, not from the base,
// so a test of a change that shows only in such a binary passes on the base.
// A test that calls the code in process shows the change.
package gatecli
