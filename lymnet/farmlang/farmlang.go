// Package farmlang holds what a gate farm knows of a language, as plain data:
// the facts of one farm language and the names of the kinds of code those facts select.
// It also declares where each dependency kind's cache keeps a dependency's files.
// The facts are handed in, so the package reads no file.
package farmlang

import (
	"regexp"
	"slices"
	"strings"
)

// ToolchainKind names the code that reads a language's toolchain on the calling machine and sets it up for a farm run.
type ToolchainKind string

// The toolchain kinds a language's facts may name.
const (
	// ToolchainGoEnv is the Go toolchain `go env` describes.
	ToolchainGoEnv ToolchainKind = "go-env"
	// ToolchainDotnetSDK is a .NET SDK.
	ToolchainDotnetSDK ToolchainKind = "dotnet-sdk"
	// ToolchainUVPython is a uv-managed CPython install.
	ToolchainUVPython ToolchainKind = "uv-python"
	// ToolchainNodeDist is an official Node.js Linux distribution.
	ToolchainNodeDist ToolchainKind = "node-dist"
	// ToolchainRustup is a toolchain directory rustup installs.
	ToolchainRustup ToolchainKind = "rustup"
)

// DependencyKind names the code that finds the dependencies a worktree names, sends them and keeps them on a farm.
type DependencyKind string

// The dependency kinds a language's facts may name.
const (
	// DependenciesNone names no dependency.
	DependenciesNone DependencyKind = "none"
	// DependenciesGoSum names the module versions of the go.sum files of a worktree.
	DependenciesGoSum DependencyKind = "go-sum"
	// DependenciesNuGetLock names the NuGet packages of the lock and assets files of the projects a run reaches,
	// and those of their command-line tool references, with what the packages of a restore without a lock file depend on.
	// It also names project SDKs and the tools of tool manifests.
	// The packages of a build configuration or an MSBuild property a run names are among them.
	DependenciesNuGetLock DependencyKind = "nuget-lock"
	// DependenciesUVLock names the registry packages of a run's uv.lock.
	DependenciesUVLock DependencyKind = "uv-lock"
	// DependenciesNPMLock names the registry tarballs of a run's package-lock.json.
	DependenciesNPMLock DependencyKind = "npm-lock"
	// DependenciesCargoLock names the crates.io crates of a run's Cargo.lock.
	DependenciesCargoLock DependencyKind = "cargo-lock"
)

// ToolchainKinds returns every toolchain kind.
func ToolchainKinds() []ToolchainKind {
	return []ToolchainKind{ToolchainGoEnv, ToolchainDotnetSDK, ToolchainUVPython, ToolchainNodeDist, ToolchainRustup}
}

// DependencyKinds returns every dependency kind.
func DependencyKinds() []DependencyKind {
	return []DependencyKind{
		DependenciesNone, DependenciesGoSum, DependenciesNuGetLock,
		DependenciesUVLock, DependenciesNPMLock, DependenciesCargoLock,
	}
}

// Facts is what a farm keeps and sets for the runs of one language.
type Facts struct {
	// Name is the language's name, as the farm's wire protocol spells it.
	Name string
	// Toolchain is the code that reads the caller's toolchain and sets it up for a farm run.
	Toolchain ToolchainKind
	// Programs are the toolchain's programs a run finds on PATH;
	// the first is the one that reports its version.
	Programs []string
	// VersionPattern is the form of a toolchain version a farm keeps a distribution of.
	VersionPattern *regexp.Regexp
	// ProgramPath is the slash path of the first program inside a distribution of the toolchain.
	ProgramPath string
	// RunSettings are the environment entries set over every build and command of a farm run.
	// Settings fills in their placeholders.
	RunSettings []string
	// GoFlags are appended to GOFLAGS of every build and command of a farm run.
	GoFlags []string
	// Prebuilds reports whether a farm run may ask for its program under test to be built once, before its commands.
	Prebuilds bool
	// SystemPackages are the OS packages of the libraries the toolchain loads at run time.
	SystemPackages []string
	// Dependencies is the code that finds, sends and keeps the dependencies a worktree names.
	Dependencies DependencyKind
}

// The placeholders a run setting may hold.
const (
	homePlaceholder      = "{home}"
	tempPlaceholder      = "{temp}"
	rootPlaceholder      = "{root}"
	toolchainPlaceholder = "{toolchain}"
)

// Settings returns the run settings for one run, with their placeholders filled in.
// home and temp are the run's own directories,
// and root is the directory of the caches the run sees.
// toolchain is the toolchain program the run uses.
func (f Facts) Settings(home, temp, root, toolchain string) []string {
	filler := strings.NewReplacer(homePlaceholder, home, tempPlaceholder, temp, rootPlaceholder, root, toolchainPlaceholder, toolchain)
	settings := make([]string, len(f.RunSettings))
	for i, setting := range f.RunSettings {
		settings[i] = filler.Replace(setting)
	}
	return settings
}

// Table holds the facts of the languages a farm runs, in the order the caller lists them.
type Table []Facts

// Of returns the facts of the language named, and whether the table holds it.
func (t Table) Of(language string) (Facts, bool) {
	i := slices.IndexFunc(t, func(facts Facts) bool { return facts.Name == language })
	if i < 0 {
		return Facts{}, false
	}
	return t[i], true
}
