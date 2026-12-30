// Package rustimpact derives the crates of a Cargo workspace that a `lym gate test` run over a Rust tier must cover.
// It is told absolute paths and resolves no cwd.
//
// The workspace and its members are those `cargo metadata --no-deps` lists in the tier's directory,
// with no registry read and no lock resolution.
// A member's dependencies on other members are its path dependencies of every kind, dev and build ones included,
// and every dependency that names a member without a path, as one redirected by `[patch]` does.
// A path dependency that is no member, such as a crate the workspace excludes, is read by `cargo metadata` of its own.
// A member that it depends on, directly or through other such crates, counts as a dependency of the member that uses it.
// Such a crate is never selected itself.
// A member owns the files under its manifest's directory.
// A member at the workspace root owns only the directories of its targets' source files,
// and a target file in the member's own directory, such as `build.rs`, alone.
// A file under several members belongs to the one whose directory lies deepest.
// Where a target of the root member lies inside another member, the files of its directory belong to both.
// A target's source file selects its member wherever it lies, along with the member whose directory holds it.
//
// DeriveDiff diffs a base to the working tree, untracked files included;
// DeriveCards takes the files a plan's card seeds name.
// Both drop the inert paths and those under one of the row's tool paths, such as cargo's `target`, at the root.
// They drop a source file of another language too, when no member owns it.
// A change left with no path is the empty scope, which needs no cargo.
// Otherwise the Scope's packages are the members that own a changed file.
// A changed member manifest may turn on features of other crates, so the members it depends on join too, transitively.
// So does every member that reaches a crate outside the workspace that one of these reaches.
// A changed file of such a crate that lies in a member also selects the members that reach the crate,
// and a changed manifest of the crate counts as theirs.
// Every member depending on one of them joins them, transitively.
// Its Targets are the cargo `--package=<name>@<version>` words that select them.
// PackagesAt gives the Scope of a path a caller names: the members that own it or a path below it, with no dependents.
// The Scope is Whole, with the reason, when:
// the base is empty or is not an ancestor of HEAD;
// a changed file is one of the row's build configuration files at the workspace root, such as `Cargo.lock`;
// a changed file lies in no member, such as a file of `.cargo` at a workspace root;
// a seed names no file;
// or a git read, cargo or the parse of its output fails.
//
// Bound: the scope selects crates, not tests, so it never reports a change that selects no test.
// A member that reads a file of another member by path, outside the dependency graph, is missed.
// A crate that `[patch]` redirects onto a path outside the workspace carries no dependency.
// A changed member manifest may turn on features of a registry crate,
// and another member that uses that crate, directly or not, is not selected for it.
// Cargo turns on only the features the selected members ask for,
// so a member that relies on a feature another one asks for may fail to compile when it is selected without that one.
// A module file beside a target source kept outside its member's directory goes to the member whose directory holds it.
// A member that shares both name and version with another package of the resolved graph makes cargo refuse the selection.
package rustimpact
