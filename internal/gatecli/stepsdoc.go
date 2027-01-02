// stepsdoc.go holds the package documentation's sections on what a call adds to or holds back from its listed tiers:
// the touched tiers, the vet, importer, edited-tier and guard runs, and the watched and held tests.

// # Touched tiers
//
// A call with no target, no words after `--` and no flag that picks tiers or a scope runs tier0 over the diff.
// Beside it the call runs the lowest tier of each other language and folder the diff touches.
// It adds no manual, billed or tmux tier, and names those it adds on stderr.
//
// # Another language's targets
//
// Explicit targets run the listed tiers whose language they hold a code or build configuration file of.
// A tier is skipped when they hold none of its language and some of another declared tier's, and a stderr line says so.
// A call left with no tier is refused.
// The refusal names the tiers that test the targets' language, or the worktree's when the targets hold none.
// A file below a target in a fixture directory of one of the languages does not count.
// A target that names no existing path, such as an import path or a crate name, counts as the whole worktree.
// Targets that hold no code of any declared tier's language run every listed tier.
// The exception is a tier whose language the worktree holds no code of, which is skipped under any targets.
// These rules apply where the declared tiers test more than one language.
//
// # Changed files no tier tests
//
// A passing call names on stderr each changed source or build configuration file that counts for no tier it ran.
// Only files of a language the hub lists or a declared tier tests are judged, each by the folders its tiers run in.
// The line names the lowest tier that tests the files, or says that the hub declares none, and changes no exit code.
// The change is the diff from `--base`, or else from the merge base with the parent branch.
// In a worktree with no parent branch, a call without `--base` takes the diff from HEAD.
// A `--card` call, a key of scope `marked` and a call with words after `--` name none.
// Neither does a call that ran a tier whose language row names no source file, since such a tier may test any file.
// Under explicit targets, the `input_paths` of a tier whose command takes them do not make a file count for it.
// Bound: a tier counts as run whatever its targets, so a file of its language outside them is not named.
//
// # Another tier's folder
//
// A computed or `--base` scope skips a changed file in the `dir` of a tier beside the one it narrows.
// It counts the file when something in the tier's `dir` names it, or a workspace file above both joins them.
// `gate.tiers.<tier>.input_paths` names a file a test reads with no trace of it in the text.
// `docs/languages/README.md` gives the whole rule.
//
// # Vet step
//
// Under the `go` scoper, a `--card` scope also runs vet after the listed tiers and before the guard step.
// Each declared tier whose tag `tierN` adds a `.go` file to a card-scope package gets a `go vet -tags tierN` run.
// The run covers the card scope's packages, once per module.
// A listed tier, and a tier a listed tier covers, get none.
// So a card that breaks the compile under another tier's tag is caught at its own gate.
// Not caught here: a break visible only under a combination of tags,
// or only under a tag that adds no file to a card-scope package; the batch gate catches both.
//
// # Importers
//
// Under the `go` scoper, a scope whose listed runs hold the change's packages alone also compiles their importers.
// Such a scope is a `--gate card` call's, a `--gate` key of scope `own`'s, and that of a key a low-risk change narrows.
// The importers are every package whose build or tests reach a changed package, test imports included.
// An importer in another module of the worktree counts.
// For a key the changed packages are those of its derivation, and for the card key the cards' packages.
// A `go vet -tags tier0` run compiles them and their tests, after the listed tiers and before the guard step.
// So a change that closes an import cycle through another package's test files is caught at its own gate.
// A stderr line names the importers.
// A test file that only a tier tag adds waits for that tier.
//
// With `--guards` beside explicit targets, the change is the diff from the merge base with the parent branch.
// In the guard step's module, the vet run covers each impacted package that the targets do not name.
// The guard step also runs the tests of the impacted set that replay a recording, beside the guard tests.
// Such a test's file imports `internal/testkit/tmuxrec` or `internal/testkit/ghrec`,
// or the test calls a helper of its package's test files that uses one, directly or through other helpers.
// Its tier is tier0 or tier1.
// So a change that leaves such a test's recording stale is caught by a targeted call that asks for the guards.
// Not covered: a replay reached through a method or through another package.
// Only plain calls of functions in the package's own test files are followed.
// A worktree with no parent branch, or a change the derivation cannot narrow, adds neither.
// The seam tests of the guard step below need the parent branch alone.
//
// # Edited tiers
//
// Under the `go` scoper, a `--card` scope also runs tier1 over the packages that hold tier1 tests.
// A `--gate` key of scope `own` does so too, over the packages that hold a changed test file.
// Explicit targets add no such run.
// Only a package where the change edits a test file counts.
// So a card that edits a package's tests, support files included, runs the package's tier1 tests at its gate.
// That holds even when the gate lists only tier0: a tier1 test the card breaks in the package is caught there.
// The change is the diff from the merge base with the parent branch, untracked files included.
// Where that diff cannot be read, no such run is added.
// A test file's tiers are those its functions name in an opening `tiergate.Require` call;
// a file with no such call has the one `tierN` tag its build constraint names.
// The network module's form of that call is `tiercheck.Require`.
// Tier1 is not manual, and no listed tier is or covers it.
// Its run must narrow to packages, so it is left out when its command takes no targets or tier1 sets `carry: false`.
// It is also left out under `--no-carry`, and when the call has words after `--` and its command holds no `{args}`.
// It runs after the listed tiers and before the vet runs.
// Its packages are those of the scope where the change edits a test file and some test file holds a tier1 test.
// A stderr line names tier1 and its packages.
// Not covered: a tier1 test in a package where the change edits no test file waits for the batch gate.
// Under a key of scope `own`, it waits for the landing gate.
//
// A `--card` call names the tests of the change's test files that it leaves unrun, passing or failing.
// A call of a key of scope `own` names them too.
// It reads the change from the parent merge base, whatever its derivation narrowed to.
// A high-risk, whole or explicit-targets call is included.
// A test counts when its file is a changed `_test.go` file in a package of the scope.
// Its tier must be declared and not manual, and the call must not run it.
// A run of its tier, or of a tier covering it, runs the test when the run holds the test's package
// and does not hold it back; the guard step runs it when it lists it under that tier.
// One stderr line per tier and package names the tests and the call that runs them through their tier:
// `lym gate test --tier <n> <package> -- -run '^(<names>)$'`.
// A command that takes targets and no `{args}` gets `--tier <n> <package>`.
// One that takes no targets gets `--tier <n>` alone.
// So a card whose own test is tier2 never reads its card gate as having run that test.
// Nor does a call that runs a key of scope `own`.
//
// # Guard step
//
// The guard step runs after the listed tiers when a call gives `--guards`.
// Under the `go` scoper, it also runs after any computed, `--base` or `--card` scope.
// So it runs after a `--gate` call of scope `all` that narrows tier0 or a `gate.tiers.<tier>.diff_only` tier.
// It covers the module's `//lym:guard` tests outside the scope, so a narrower gate keeps full guard coverage.
// Beside explicit targets, a key of scope `own` leaves out the watched ones that the change leaves alone.
// A `--gate card` call without `--guards` takes only the guard tests of the tiers its listed runs are or cover.
// That catches a break of a cheap repository-wide guard before the commit,
// while a higher tier's guard tests, whose runs build and vet the whole module, wait for the `--gate batch` call.
// It also covers a scope package's guard test whose tier no listed tier is or covers, which the listed runs skip:
// under `--card` for the cards' scope, and under a computed or `--base` scope for each base's impacted set and tiers.
// Under `--card`, the step also takes a dependent package's guard test when the listed run of the test's tier
// holds the cards' packages alone.
//
// A `--gate` call with `--guards-only` runs this step alone, whatever scope its key has.
// It is for a change that no package's own tests cover, such as one of documents.
// Each listed tier passes with zero discovered, a tier with `carry: false` included.
// The step takes the guard tests of every tier, bar the watched ones that the change leaves alone.
// That change is the diff from the merge base with the parent branch.
// A hub with no tier of the `go` row has no guard test, so the call runs none there and passes.
//
// The step also takes each `//lym:seam <unit>#<Type>` test of tier0 or tier1 that the change concerns.
// The change concerns it when it edits a Go file in the directory `<unit>` names.
// So a new struct field that code in another package leaves unfilled fails the change's own gate.
// A `--gate card` call without `--guards` takes none:
// a plan may leave the test to a later card, and the `--gate batch` call runs it.
// An `--all` call takes none either, and neither does a `--gate` key of scope `all` without `--diff`.
//
// A guard test's tier is the lowest that its file's functions name in an opening `tiergate.Require` call.
// The network module's form of that call is `tiercheck.Require`.
// A file with no such call has the tier its `tierN` build tag names, and `tier0` when it names none.
// There is one run per tier that holds guard tests, in ascending order.
// Each run is the tier's command with the group's packages as `{targets}`;
// `-run '^(<names>)$'` follows any words from `--`, so the guard's own pattern wins.
// A group is skipped when the call ran its tier, or a tier covering it, whole.
// A group whose tier the green record holds green carries.
// The guard scan needs a tier of the `go` row.
// A module with no guard test runs no guard step and logs so.
//
// # Watched tests
//
// A top-level test marked `//lym:watch <pattern>...` guards only the files its patterns name.
// An example is a cross-compile that matters only when a `_linux.go` file changes.
// Under the `go` scoper, a narrowed computed or `--base` share and a `--card` scope skip such a test
// when no changed file matches a pattern and its own file did not change.
// A `--card` scope reads its changes as the diff from the merge base with the parent branch,
// and skips none without one.
// A listed tier's run gets `-skip '^(<names>)$'` after the words from `--`, and the guard step leaves such a test out.
// A call whose words after `--` carry a filter flag, and a tier whose command holds no `{args}`, get no skip.
// A call of the `finalize` key skips such a test in the tiers it runs whole too, over the diff from that merge base.
// For a landing batch that is the diff of the whole batch.
// It skips none without a base, or when a Go module's packages cannot be listed.
// Every other whole scope skips nothing, and neither do the listed tiers' runs over explicit targets.
// `-skip` matches by name in every package of the run.
// So the run skips no name that a test it has to run shares in another package, and the watched test then runs too.
//
// # Held tests
//
// A top-level test marked `//lym:only <key>...` runs only in a `--gate` call whose key the marker names,
// so a slow whole-repository check runs at the gate key that needs it and leaves the others.
// Under the `go` scoper, every `--gate` call reads the markers of its guard step's module.
// A call holds back each marked test whose marker does not name its key, under every scope form.
// Each listed tier's run gets it in its `-skip` after the words from `--`, beside the watched tests.
// A stderr line names it, and the guard step leaves it out.
// A marked test that shares its name with one the call has to run in another package is not held back,
// and a stderr line says so.
// A call whose words after `--` carry a filter flag, and a tier whose command holds no `{args}`, hold nothing back.
// A call without `--gate` holds nothing back, so a hand run reaches every test.
// A directory with no `go.mod` holds nothing back.
// A module whose packages cannot be listed holds nothing back, except that a call of a key of scope `marked` is refused.
//
// A key of scope `marked` runs no package in its listed tiers, under any flag or tier setting.
// Its guard step runs every test marked for the key under the tier of its file, as it runs guard tests.
// The key's tiers play no part in this, so no hub sets them to reach its marked tests, except for a manual tier:
// its marked tests run only when the key lists that tier or a tier that covers it.
// Explicit targets narrow the call to the marked tests in the packages they name, each still under its file's tier.
// A target names a package by its path relative to the scanned module.
// A path that names nothing there is read from the worktree root, as for a listed run.
// A target ending in `/...` names that package and the packages below it.
// A narrowed call names on stderr the tests it keeps, and each target whose package holds none of them.
// The guard step's `-run` replaces a `-run` among the words after `--`, and a narrowed call's line then says so.
// The scope needs a tier of the `go` row.
// The template's `gateslot.UpkeepGateKey` is such a key.
package gatecli
