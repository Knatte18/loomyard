// scoper.go holds the scoper table: one row per gate.scoper value, with every choice that differs by language.

package gateslot

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// The scoper names the gate.scoper key takes.
const (
	// ScoperGo maps a scope to Go packages.
	ScoperGo = "go"
	// ScoperNone maps no scope to targets, for a repository with no language of its own to scope by.
	ScoperNone = "none"
	// ScoperDotnet maps a scope to .NET projects.
	ScoperDotnet = "dotnet"
	// ScoperPython maps a scope to pytest test files.
	ScoperPython = "python"
)

// ScopeDerivation is how a scoper turns a diff or a plan's cards into the targets a narrowed tier runs.
type ScopeDerivation int

// The derivations a scoper row names.
const (
	// ScopeWhole narrows nothing: every scoped form runs whole, bar a diff of inert paths alone, which runs nothing.
	ScopeWhole ScopeDerivation = iota
	// ScopeGoPackages narrows to the Go packages a change's import graph reaches.
	ScopeGoPackages
	// ScopeDotnetProjects narrows to the .NET test projects and test classes a change reaches.
	ScopeDotnetProjects
	// ScopePythonTestFiles narrows to the pytest test files a change's imports reach.
	ScopePythonTestFiles
)

// RedFirstMode is how `lym gate red-first` runs the changed tests of a scoper on the diff's base.
type RedFirstMode int

// The ways a scoper's changed tests run on the diff's base.
const (
	// RedFirstUnsupported is a scoper the check cannot judge tests for.
	RedFirstUnsupported RedFirstMode = iota
	// RedFirstOverlay runs the tests in the worktree, under a build overlay of the base's production files.
	RedFirstOverlay
	// RedFirstCheckout runs the tests in a checkout of the base, where the changed test files keep their working-tree text.
	RedFirstCheckout
)

// BuildCache names a language's shared build cache, which the hub's upkeep trims.
type BuildCache string

// The build caches a scoper row names.
const (
	// NoBuildCache is a scoper whose language keeps no build cache to trim.
	NoBuildCache BuildCache = ""
	// GoBuildCache is the go command's build cache.
	GoBuildCache BuildCache = "go"
)

// ScoperRow is one gate.scoper value and every choice that depends on it.
// A site that differs by the hub's language reads the row and never compares scoper names.
type ScoperRow struct {
	// Name is the gate.scoper value.
	Name string
	// Scope is how a computed, base or card scope narrows its tiers.
	Scope ScopeDerivation
	// OwnAsDiff makes a gate key of scope own run as scope diff.
	// It is set for a derivation that cannot narrow to the changed units alone.
	OwnAsDiff bool
	// CardAsDiff makes a --card call run the diff scope and say so on stderr.
	// It is set for a derivation that reads no plan cards.
	CardAsDiff bool
	// TestUnit names what a narrowed share selects, as in "the scope selected no test class".
	// It is empty for a derivation that never reports a share with no test.
	TestUnit string
	// RedFirst is how `lym gate red-first` reads, runs and judges the changed tests on the diff's base.
	RedFirst RedFirstMode
	// RedFirstSharedBuild means the red-first check runs the hub's shared build before the changed tests.
	// A language whose tests run from built output sets it.
	RedFirstSharedBuild bool
	// FarmLanguage is the language of the hub's farm runs; empty keeps every tier run on this machine.
	FarmLanguage farmwire.Language
	// BuildCache is the build cache the hub's upkeep trims.
	BuildCache BuildCache
	// GoExtras means the scoper takes Go's extras:
	// the guard step, the `//lym:only` markers, the carry-over of a green package entry and the tmux tier's prebuild.
	GoExtras bool
	// narrowingSource names the source files a gate narrowed to the scoper's import graph is trusted over;
	// nil trusts it over no change.
	narrowingSource *narrowingSource
}

// narrowingSource names the source files whose tests a scoper's import graph reaches.
type narrowingSource struct {
	// extension is the file extension of the scoper's source files.
	extension string
	// fixtureDir is the name of a directory whose files tests read by path, outside the import graph.
	fixtureDir string
}

// scoperRows is the scoper table, in the order a refusal lists the names.
var scoperRows = []ScoperRow{
	{
		Name: ScoperGo, Scope: ScopeGoPackages, RedFirst: RedFirstOverlay, FarmLanguage: farmwire.LanguageGo,
		BuildCache: GoBuildCache, GoExtras: true, narrowingSource: &narrowingSource{extension: ".go", fixtureDir: "testdata"},
	},
	{Name: ScoperNone, Scope: ScopeWhole, OwnAsDiff: true, RedFirst: RedFirstUnsupported, FarmLanguage: farmwire.LanguageGo},
	{
		Name: ScoperDotnet, Scope: ScopeDotnetProjects, OwnAsDiff: true, TestUnit: "test class",
		RedFirst: RedFirstCheckout, RedFirstSharedBuild: true, FarmLanguage: farmwire.LanguageDotnet,
	},
	{Name: ScoperPython, Scope: ScopePythonTestFiles, OwnAsDiff: true, CardAsDiff: true, TestUnit: "test file", RedFirst: RedFirstUnsupported},
}

// LookupScoper returns the row of the scoper named name, and whether the table holds one.
func LookupScoper(name string) (ScoperRow, bool) {
	index := slices.IndexFunc(scoperRows, func(row ScoperRow) bool { return row.Name == name })
	if index < 0 {
		return ScoperRow{}, false
	}
	return scoperRows[index], true
}

// scoperNameList returns the table's names as one English list, such as "go, none or dotnet".
func scoperNameList() string {
	names := make([]string, len(scoperRows))
	for i, row := range scoperRows {
		names[i] = row.Name
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// ScoperRow returns the row of the config's scoper.
// A loaded config always names a row; a hand-built config naming none gets the zero row, which narrows nothing.
func (c Config) ScoperRow() ScoperRow {
	row, _ := LookupScoper(c.Scoper)
	return row
}

// RedFirstMode returns how the red-first check runs the config's scoper's changed tests on the diff's base.
func (c Config) RedFirstMode() RedFirstMode {
	return c.ScoperRow().RedFirst
}

// docsDir is the worktree-relative directory of prose that no test reads.
const docsDir = "docs/"

// NarrowingTrusted reports whether a gate narrowed to the scoper's import graph may judge a change of paths.
// The paths are worktree-relative with forward slashes.
// It holds when every path lies under docs/ or is a source file of the scoper outside a fixture directory.
// Any other file may be read by a test the import graph does not reach from the change.
// Such a file is a template, a skill, a config file or a module file, and a narrowed gate could miss it.
// A scoper with no narrowing source is never trusted.
func (c Config) NarrowingTrusted(paths []string) bool {
	source := c.ScoperRow().narrowingSource
	if source == nil {
		return false
	}
	for _, changed := range paths {
		if strings.HasPrefix(changed, docsDir) {
			continue
		}
		if path.Ext(changed) != source.extension || slices.Contains(strings.Split(path.Dir(changed), "/"), source.fixtureDir) {
			return false
		}
	}
	return true
}
