// stepsdoc.go holds the package documentation's sections on what a call adds to or holds back from its listed tiers:
// the vet, importer, edited-tier and guard runs, and the watched and held tests.

// # Vet step
//
// Under the `go` scoper a `--card` scope also plans vet runs, after the listed tiers and before the guard step.
// Each declared tier whose tag `tierN` adds a `.go` file to a card-scope package gets a `go vet -tags tierN` run.
// The run covers the card scope's packages, once per module.
// A listed tier and a tier a listed tier covers get none.
// So a card that breaks the compile under another tier's tag fails at its own gate.
// The run holds one slot, takes part in the green record under its own fingerprint, and stops no later run.
// Bound: it does not vet a break visible only under a combination of tags.
// Nor does it vet one visible only under a tag that adds no file to a package of the card scope;
// the batch gate finds both.
//
// # Importers
//
// Under the `go` scoper a scope whose listed runs hold the change's packages alone also compiles their importers.
// Such a scope is a `--gate card` call's, a `--gate` key of scope `own`'s, and that of a key a low-risk change narrows.
// The importers are every package whose build or tests reach a changed package, test imports included.
// An importer in another module of the worktree than the changed package counts.
// For a key the changed packages are those of its derivation, and for the card key the cards' packages.
// A vet run, `go vet -tags tier0`, compiles them and their tests, after the listed tiers and before the guard step.
// So a change that closes an import cycle through another package's test files fails its own gate.
// The run holds one slot, takes part in the green record under its own fingerprint, and stops no later run.
// A stderr line names the importers, and a module whose packages cannot be listed adds none and says so.
// Bound: it compiles the files a build without a tier tag holds; a test file a tier tag adds waits for that tier.
//
// `--guards` beside explicit targets reads the change: the diff from the merge base with the parent branch.
// Within the guard step's module, the vet run compiles each package of the change's impacted set the targets do not name.
// The guard step also runs the tests of the impacted set that replay a recording, beside the guard tests.
// Such a test's file imports `internal/testkit/tmuxrec` or `internal/testkit/ghrec`,
// or the test calls a helper of its package's test files that uses one, directly or through other helpers.
// Its tier is tier0 or tier1.
// So a change that leaves such a test's recording stale fails a targeted call that asks for the guards.
// Bound: the scan follows plain calls of functions in the package's own test files.
// A replay reached through a method or through another package is not found.
// A worktree with no parent branch, and a change the derivation cannot narrow, add neither; a stderr line says so.
//
// # Edited tiers
//
// Under the `go` scoper a `--card` scope also runs tier1 over the packages that hold tier1 tests.
// A `--gate` key of scope `own` does so too, over the packages that hold a changed test file.
// Explicit targets add no such run.
// Only a package where the change edits a test file counts.
// So a card that edits a package's tests, support files included, runs the package's tier1 tests at its gate.
// That holds though the gate lists only tier0, and a tier1 test the card breaks in the package fails there.
// The change is the diff from the merge base with the parent branch, untracked files included.
// A call that cannot read it adds no such run.
// A test file's tiers are those its functions name in an opening `tiergate.Require` call.
// The network module's form of that call is `tiercheck.Require`.
// A file with no such call has the one `tierN` tag its build constraint names.
// Tier1 is not manual, and no listed tier is or covers it.
// Its run must narrow to packages, so it is left out when its command takes no targets or it sets `carry: false`.
// It is also left out under `--no-carry`, and when the call has words after `--` and its command holds no `{args}`.
// It runs after the listed tiers and before the vet runs.
// Its packages are those of the scope where the change edits a test file and some test file holds a tier1 test.
// A stderr line names tier1 and its packages.
// Bound: a tier1 test in a package where the change edits no test file waits for the batch gate.
// Under a key of scope `own` it waits for the landing gate.
//
// A `--card` call then names the tests of the change's test files that it leaves unrun, passing or failing.
// A call of a key of scope `own` names them too.
// It reads the change from the parent merge base whatever its derivation narrowed to.
// A high-risk, whole or explicit-targets call is included.
// Bound: a `--guards` call over explicit targets names none.
// A test counts when its file is a changed `_test.go` file in a package of the scope.
// Its tier must also be declared and not manual, and the call must not run it.
// A run of its tier, or of a covering tier, runs it when it holds the test's package and does not skip it as held,
// and the guard step runs it when it lists it under that tier.
// Its tier is the one its opening `tiergate.Require` call names, else the one its file's build constraint names.
// A test of the network module names its tier through `tiercheck.Require`.
// One stderr line per tier and package names the tests and the call that runs them through their tier:
// `lym gate test --tier <n> <package> -- -run '^(<names>)$'`.
// A command that takes targets and no `{args}` gets `--tier <n> <package>`.
// One that takes no targets gets `--tier <n>` alone.
// So a card whose own test is tier2 never reads its card gate as having run that test.
// Nor does a writer whose verify call runs a key of scope `own`.
//
// # Guard step
//
// The verb runs the guard step after the listed tiers when given `--guards`.
// Under the `go` scoper it also runs after any computed, `--base` or `--card` scope.
// So it does after a `--gate` call of scope `all` that narrows tier0 or a `gate.tiers.<tier>.diff_only` tier.
// It covers the module's `//lym:guard` tests outside the scope, so a narrower gate keeps full guard coverage.
// A `--gate card` call without `--guards` takes only the guard tests of the tiers its listed runs are or cover:
// a card's gate catches a break of a cheap repository-wide guard before its commit,
// and a higher tier's guard tests, whose runs build and vet the whole module, wait for the `--gate batch` call.
// It also covers a scope package's guard test whose tier no listed tier is or covers, which the listed runs skip:
// under `--card` for the cards' scope, and under a computed or `--base` scope for each base's impacted set and tiers.
// Under `--card` the step also takes a dependent package's guard test.
// It does so when the listed run of the test's tier holds the cards' packages alone.
// A guard test's tier comes from its file's `tierN` build tag, a file naming none counting as `tier0`.
// The step plans one run per tier holding guard tests, ascending.
// Each run is the tier's command with the group's packages as `{targets}`;
// `-run '^(<names>)$'` follows any words from `--`, so the guard's own pattern wins.
// It acquires its slots after the last listed tier and vet run released theirs, and a failed run stops no later run.
// A group is skipped when the call ran its tier, or a tier covering it, whole.
// A group whose tier the green record holds green carries.
// A group is refused before any slot when its tier is undeclared.
// It is also refused when its command lacks `{args}`, or lacks both `{targets}` and `{test_targets}`.
// A scan error refuses the call before any slot, naming the file, the line when there is one and a way forward.
// `--guards` under any scoper but `go` is refused, since the scan is Go's.
// A module with no marked test runs no guard step and logs so.
//
// # Watched tests
//
// A top-level test marked `//lym:watch <pattern>...` guards only the files its patterns name.
// An example is a cross-compile that matters only when a `_linux.go` file changes.
// Under the `go` scoper a narrowed computed or `--base` share and a `--card` scope skip such a test;
// it is skipped when no changed file matches a pattern and its own file did not change.
// A `--card` scope reads its changes as the diff from the merge base with the parent branch, and skips none without one.
// A listed tier's run gets `-skip '^(<names>)$'` after the words from `--`, and the guard step leaves such a test out.
// A call whose words after `--` carry a filter flag, and a tier whose command holds no `{args}`, get no skip.
// A whole scope and explicit targets skip nothing.
// A misplaced or malformed watch marker refuses the call, as a guard scan error does.
// Bound: `-skip` matches by name in every package of the run, so a test of the same name elsewhere is skipped too.
//
// # Held tests
//
// A top-level test marked `//lym:only <key>...` runs only in a `--gate` call whose key the marker names,
// so a slow whole-repository check runs at the gate key that needs it and leaves the others.
// Under the `go` scoper every `--gate` call scans the module of its guard step for the markers.
// A call holds back each marked test whose marker does not name its key, under every scope form.
// Each listed tier's run gets it in its `-skip` after the words from `--`, beside the watched tests.
// A line names it, and the guard step leaves it out.
// A call whose words after `--` carry a filter flag, and a tier whose command holds no `{args}`, hold nothing back.
// A call without `--gate` holds nothing back, so a hand run reaches every test.
// A marker that names a key `gate.gates` does not hold refuses the call, naming the test and the key.
// A directory with no `go.mod` holds nothing back.
// A module whose packages `go list` cannot list holds nothing back and says so on stderr, so its tiers report the break.
//
// A key of scope `marked` runs no package in its listed tiers, under any flag or tier setting.
// Its guard step runs every test marked for the key under its file's tier, the guard step's way.
// The key's tiers play no part in that, so no hub sets them to reach its marked tests, except for a manual tier:
// its marked tests run only when the key lists that tier or one that covers it, and any other call is refused.
// A marked test of a tier the hub does not declare refuses the call, as a guard test of such a tier does.
// Explicit targets narrow the call to the marked tests in the packages they name, each still under its file's tier.
// A target names a package by its path relative to the scanned module.
// A path that names nothing there is read from the worktree root, as for a listed run.
// A target ending in `/...` names that package and the packages below it.
// Targets that name no package holding a test marked for the key refuse the call.
// The refusal names the call that runs a test the key does not reach:
// `lym gate test --tier <its tier> <its package> -- -run '^<its name>$'`.
// A narrowed call names on stderr the tests it keeps and each target that names no package holding one.
// The guard step's `-run` replaces a `-run` among the words after `--`,
// and that line then says so and names the same call.
// `--copies` beside such a key is refused, since the guard step runs no copies.
// In a hub that declares tiers, a call that would run no test is refused too:
// no test is marked for the key, or the scanned directory holds no `go.mod`.
// The scope needs the `go` scoper, and a listing failure refuses the call, since the scope would run nothing.
// The template's `gateslot.UpkeepGateKey` is such a key.
package gatecli
