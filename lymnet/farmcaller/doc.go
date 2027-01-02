// doc.go carries the package-level doc comment for farmcaller.

// Package farmcaller is what the calling machine provides a farm with:
// its toolchain distributions, the dependency files its worktrees name and the data directories its runs list.
//
// # Data directories
//
// ReadDataDirs reads listed directories below the user's home into a DataDirs: each file's path, size and SHA-256.
// A lease request carries that list, and the grant answers with the digests of the contents the farm lacks.
// DataDirs writes those contents alone, and refuses a file that no longer has the content it was read with.
// A file the caller says stays home is left out and named.
// A link travels as a link, and only one that leads to something inside its directory does; any other refuses the read.
// Every read goes through the opened directory, so none follows a link out of it.
// An empty subdirectory does not travel.
//
// # Toolchains
//
// ProvisionChannel's channel sends a farm it is opened on a Provision.
// The Provision names this machine's toolchain of the hub's first farm language and the hub's packages.
// CallerToolchain reads that toolchain.
// Go's comes from `go env GOVERSION GOROOT`.
// Every go run of the hub side sets `GOTOOLCHAIN=local`, so a go.mod's `go` or `toolchain` line starts no other release,
// and the toolchain read names the go on PATH.
// .NET's comes from `dotnet --version` and the directory `dotnet --list-sdks` names for that SDK.
// It resolves in a directory the caller names, so a worktree's global.json decides the SDK it reports.
// Python's is a uv-managed CPython install, below the directory `uv python dir` prints.
// It is the install the interpreter `uv python find` prints resolves into.
// Its version is the interpreter's, `+uv` and uv's, so a change of either provisions again.
// An interpreter outside that directory, such as a system Python, is no toolchain a farm can be sent.
// A node-dist toolchain is the official Node.js distribution two levels above the node program on PATH, resolved.
// Its version is what `node --version` prints.
// A root of /usr or /usr/local, a root not laid out as the official tarball, or a version manager's shim is none.
// A rustup toolchain is the sysroot `rustc --print sysroot` prints in the directory, resolved.
// Its version is rustc's release, a pre-release's commit date after it, `+nextest` and cargo-nextest's version.
// A sysroot of /usr or /usr/local, or one that lacks bin/rustc, bin/cargo or lib/rustlib, is none.
// UnreadToolchainCause names a failed read and the way forward of the toolchain's kind:
// go or dotnet on PATH, an official Node tarball, nvm or fnm, rustup and cargo-nextest,
// or the .venv of a worktree or a folder of one, made by the hub's build step, whose command it names.
// The Provision names each toolchain with the digest of its distribution, read anew for each farm opened on.
// When the farm's Hello lacks that toolchain, this machine's distribution of it follows as a tar stream.
// A .NET distribution travels with that one SDK of its sdk directory's SDKs, and its installed workloads.
// Of the rest only the named entries of a .NET install travel, since the root may also hold the user's .NET state.
// A CPython install travels without its bytecode caches, with the uv on this machine's PATH in its bin directory.
// A Node distribution travels with bin/node and npm's package alone.
// Its bin/npm and bin/npx travel as scripts that run npm's own files with that node.
// A rustup toolchain travels without share and lib/rustlib/src, with the cargo-nextest on this machine's PATH in its bin.
// Every symbolic link in it is resolved, so a link's target content travels under the link's name.
// The Provision also names this machine's toolchains of the hub's other languages.
// Those are the languages of its tiers and the ones its runs need on PATH.
// The distribution of each one the Hello lacks follows in turn.
// A farm that names the languages it runs is sent no distribution of another, and no further toolchain of one is named.
// ToolchainCause tells a call, before it sends anything, that the farm takes no run of the toolchain the run resolves.
//
// # Dependencies
//
// Each worktree names its dependencies in the files of its language.
// WorktreeDependencies reads them, and a lease request carries them.
// A Go worktree names the module versions of the go.sum of each module of the worktree.
// The root needs no go.mod for that, and no module needs to refer to another.
// A .NET worktree names the NuGet packages of the projects a run's commands reach.
// Those are all its projects when the commands do not tell.
// It names the packages of the projects' packages.lock.json files.
// It also names those of the project.assets.json files a restore wrote into their obj directories.
// The packages of a project's DotNetCliToolReference items are among them, with those each tool's own restore resolved.
// A tool whose package this machine's folder lacks after a restore newer than its reference is left out.
// A targeting pack an assets file names for download is among them.
// So is the lowest version each package dependency of an assets file admits, if no lock file is beside its project.
// A restore with no lock file reads that version while it resolves, even when a higher one wins.
// It reads that version's dependencies too.
// So each package of such a restore brings the lowest version of each of its dependencies.
// Its .nuspec in the global packages folder names them, and one that folder lacks is left out:
// the restore on this machine did without it.
// The same holds for the restore of a tool reference, for which no lock file holds.
// A project's lock file is the one its restore result names, or else one of NuGet's own names beside the project.
// A package counts as held here in the global packages folder or a fallback folder of a restore result.
// The project SDKs that project files and global.json name, and the tools of dotnet-tools.json, are packages too.
// No restore result names those, so each is named where a packages folder of this machine holds it.
// UnrestoredError names the projects with no current restore result and no lock file that names all their packages,
// and those with an import only MSBuild can tell that have not been restored.
// A restore result is out of date once a file that decides the project's packages is newer.
// Those are the project file and the shared files in the project's directory or above it.
// A shared file is a Directory.Build.props, Directory.Build.targets, Directory.Packages.props or nuget.config.
// The files that the project file and the nearest of those build files import count too.
// Any other imported file whose path only MSBuild can tell is not read,
// so a project with such an import counts as restored only once a RestoreRecord holds it.
// A project SDK's import is no such import.
// A lock file names no targeting pack, so one for another framework than the SDK's own names not all.
// Nor does the lock file of a project whose build files name a PackageDownload.
// Nor does one that lacks a package the project references, or asks for another version of it.
// Only MSBuild can tell the fit of some lock files, as with a version a property gives.
// Such a lock file counts only for a project the record holds.
// So it does when it lacks a target framework that the build files write out.
// DependencySource's RestoreProjects restores them and fills the source's record.
// Its ErrRestoreElsewhere marks a restore whose result is not beside its project.
// Its ConfiguredDependencies names what the projects need under the MSBuild properties a run's commands set.
// The build configuration is one of those.
// ErrOnlyHere marks a run no farm can restore, such as one with a floating version and no lock file.
// A project with no lock file whose restore warned with NU1603 is another:
// no package source holds the lowest version it asks for, and a restore without that version asks a source for it.
// A run's uv.lock, package-lock.json or Cargo.lock is the one its tool takes in the directory of each command:
// that of the uv, npm or cargo workspace the directory belongs to, also when a member keeps an old lock of its own.
// For a directory of no workspace it is the nearest one there or above, up to the worktree's root.
// So a worktree may hold several of one language, and each run names the dependencies of its own.
// LockFiles names the lock files a run reads, so the caller can tell whether each is among the files it sends.
// The toolchain a uv.lock is read for is the one the caller resolves for the run.
// A Python run names the registry packages of its uv.lock files, of version 1, that an install on the farm reaches.
// The install starts from the lock's projects and follows each dependency edge whose marker holds on the farm.
// It starts from the development groups of a workspace root that is no project too.
// It follows every extra's and development group's edges of a lock's own project.
// Of any other package it follows the edges of the extras a followed edge asks for.
// A package's wheels travel under a marker per CPython.
// A farm that holds a package for one CPython is sent it again for another.
// A marker is judged for Linux, this machine's architecture and the CPython of that toolchain.
// `uv sync` and a `uv run` that syncs install from the addresses the lock names, never from the wheels sent.
// LocalCause refuses a run with either.
// A TypeScript run names the registry tarballs of its package-lock.json files, of lockfileVersion 2 or 3.
// Those are the entries of its packages map installed below a node_modules directory, at any depth.
// The root, the workspace packages, the links and what another package's tarball bundles are no such tarball.
// A package that the root or a workspace package bundles is one.
// Nor is an entry whose os, cpu or libc excludes the farm: Linux with glibc, on this machine's architecture.
// An npm dependency's version carries its tarball's SHA-512, by which the farm's npm cache keeps it.
// A Rust run names the crates.io crates of its Cargo.lock files, whose source is crates.io's git or sparse index.
// A package with no source, a workspace member or a path dependency, is none.
// LocalCause names why a worktree's dependencies cannot be sent to a farm, and the call keeps the run on its own machine.
// A dependency a run takes from a path outside the worktree is such a cause in every language.
// So is a Python package that comes from a local folder of wheels.
// A source that .cargo/config.toml names, and a go.work above the worktree, are not read.
// DependencySource writes the files of the dependencies a grant names as missing, from this machine's dependency cache.
// They form the stream that opens the run's data, one stream per language.
// For Go it runs `go mod download` first for those the module cache lacks.
// For .NET it reads each package from the global packages folder of the restore that names it.
// The restore result's packagesPath tells that folder, and projects of one solution may have different ones.
// A package no such folder holds comes from the folder `dotnet nuget locals global-packages --list` names.
// When that lacks it too, the projects are restored once more.
// For Python it fetches each fitting wheel this machine's wheel root lacks from the URL the lock names.
// The wheel root is the uv-lock kind's directory of the fetch root the source names.
// It checks each against the lock's SHA-256, and it writes the package's marker after its wheels.
// For TypeScript it fetches each tarball the npm-lock kind's directory lacks from the URL the lock names.
// It checks each against the lock's SHA-512.
// For Rust it fetches each crate the cargo-lock kind's directory lacks from crates.io's download URL.
// It checks the archive against the lock's SHA-256 and unpacks it there as a cargo directory source keeps a crate.
// The unpacked crate holds a checksum file naming the lock's checksum.
// A package travels whole, the files that mark it whole last, so a farm never fetches one from a feed.
package farmcaller
