// Package impactset derives the packages a `lym gate test` run has to cover.
// It reads the diff between a base commit and the working tree.
// TestSupport finds the units of any language that serve tests alone, and NamesTests tells whether a path names tests.
// Declarations finds the declarations of test code that a test of any language reaches by name.
// NamedInSource tells whether the code of any language names a file by its path.
//
// DeriveTargets resolves no cwd.
// It diffs the base to the working tree, not to HEAD:
// tracked changes, staged or not, a rename counted at both paths, and the untracked files git does not ignore.
// Each ModuleTargets names a module directory, `.` for the root,
// and its module-relative package arguments in the order the graph lists them, test-less packages included.
// Targets also names the base it diffed from whenever that base was usable.
//
// The graph joins the packages of the root module with those of each nested module.
// Those are the modules the root go.mod replaces with a path inside it.
// So an import across a module boundary carries a change both ways round.
//
// DeriveTargets falls back to Whole, with the reason, when any of these holds:
// there is no `go.mod` at the worktree root;
// the base is empty, or is not an ancestor of HEAD;
// the root go.mod does not parse;
// the `go.mod` or `go.sum` of any module of the graph changed since the base;
// a changed file, by its new or its old path, is neither `.md` nor under a Go package directory,
// and the caller's PathRules pass it over neither as inert nor as source of another language;
// a changed `.md` file under no Go package directory is one the PathRules say a test may read,
// and they do not call it source of another language;
// or `go list` fails in any of those modules.
// A deleted file whose directory is not a package any more counts as a file outside a Go package directory.
// So does a file of a nested module the root does not replace with a local path, because no listing holds it.
//
// Otherwise the set is the packages the diff changed.
// It adds every package whose dependencies reach one of them, test imports included.
// The graph is built under the tier tags `tier0` through `tier3`.
// A change to the `cmd/lym` main package is invisible to the graph, because no test imports it.
// So the set also gets every package whose tests import `internal/testkit/lymbin`, which builds the binary;
// any other change reaches those packages through the import graph only.
// Targets.BinaryTests lists those packages, inside the set or not.
// TestsUseLymBinary answers the same question for one package directory, before any build.
// A diff touching only Markdown files yields no module and no package, bar the fallback above.
// Cancelling the context stops the derivation before its next git read and kills a stalled `go list`;
// a local git read already in flight runs to its end.
// No package listing lets a module's go.mod pick another Go release, and none rewrites go.mod or go.sum.
//
// A process keeps a module's listing until one of these files under the module's directory has another content:
// Go source, module and workspace files.
// The environment counts the same way.
// ModuleMainPackages alone always lists again.
// A listing in which a package failed to load is never kept.
// The markers of a test file are kept in the same way, so each content is parsed once for every kind of marker.
// Bound: a kept listing misses a change outside the module's directory, such as one to a go.work above it.
// It also misses one under a directory whose name opens with a dot or an underscore.
// Nor does it see a change to any other file that decides whether a package loads.
// A file that a `//go:embed` directive names is one.
//
// DeriveChangedTargets derives the same Targets with the set kept to the packages the diff changes.
// No package that reaches one of them joins, and a `cmd/lym` change adds no package that builds the binary.
// The one exception is a changed file that a `//go:embed` directive of its package names, such as a prompt template.
// Each package whose `_test.go` files name the variable that directive fills joins the set.
// Such a test pins the file's content.
// A test file names it through its import of the embedding package, by alias or by the import path's last element.
// The guard tests of the packages it leaves out land in Guards.
//
// DependentPackages widens a named set of a module's packages over the same graph and rules.
// It adds every package whose build or tests reach one of them, and keeps a named package the module does not hold yet.
// It stays inside that one module.
// DependentsAcrossModules widens per-module packages over one graph of the worktree's modules,
// so an importer in another module joins under its own module.
//
// Every top-level test marked `//lym:guard` runs by name in its own package, even outside the set.
// A repository-scanning test can fail on a change far from its package.
// The markers are looked for in the root module alone, where guard tests run.
// So a guard over a nested module's files lives in the root module, and that module's own scans run with their package.
// Guards holds, per directory, the `//lym:guard` tests of the packages outside the set, sorted by name.
// InsideGuards holds those of the packages inside it, which a run of another tier than theirs leaves out.
// Each GuardTest carries the tier of its file, as FileTier returns it.
//
// The markers are found in the `_test.go` files under every tag.
// Another `//lym:` line or a `//testtiming:keep` line between the marker and the func line does not displace the marker.
// A test carrying several markers stacks them as contiguous directive lines.
// DeriveTargets returns a guard, seam or watch scan failure as the *GuardScanError.
//
// A top-level test marked `//lym:watch <pattern>...` guards only the files its patterns name, such as a cross-compile.
// A narrowed set runs it only when a changed path matches one of its `path.Match` patterns or its own file changed.
// A pattern holding a `/` matches a worktree-relative path, and any other matches a path's base name.
// Targets.Unwatched names, per package inside the set, the watched tests the diff leaves alone.
// Guards leaves those tests out.
// A whole run has no such set, so its caller reads FindWatchedTests and UnwatchedTests when it is to skip them.
//
// A top-level test marked `//lym:only <key>...` runs only at the gate keys the marker names.
// FindOnlyTests and ModuleOnlyTests find such tests with their tier and keys; the caller decides what a key runs.
//
// FindSeamTests finds the tests marked `//lym:seam <unit>#<Type>`.
// That marker belongs to a test that reflects over a struct's fields.
// Whether a glyph names a struct is for the caller to judge.
// WithSeamGuards adds to the guard tests those of tier0 or tier1 that mark a struct of a package the change edits.
// Only an edited Go file counts.
// Such a test can fail on a field added to the struct although no file of its own package changed.
// Guards and InsideGuards hold those tests too.
//
// ModulePath reads the module path a directory's go.mod declares.
// HubModulePath reads it only for a hub whose language row narrows its gate to Go packages.
// So code that maps Go import paths to directories reads no go.mod on a hub of another language.
//
// A narrower run skips only packages the import graph shows unreachable.
// Whole runs catch what the graph cannot see, such as a test reading another package's files.
// A binary-driving test can reach a change only through a subcommand its own package does not import.
// A narrowed run omits that test, and a whole run still runs it.
package impactset
