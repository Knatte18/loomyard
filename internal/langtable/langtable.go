// langtable.go declares the table's rows and kinds, parses the table file and loads the shipped one.

package langtable

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// shippedFile is the language table lym ships.
//
//go:embed languages.yaml
var shippedFile []byte

// ScopeKind names the code that turns a diff or a plan's cards into the targets a narrowed gate tier runs.
type ScopeKind int

// The scope kinds a row may name.
// The zero kind narrows nothing, so a gate config built with no row runs every tier whole.
const (
	// ScopeWhole narrows nothing: every scoped form runs whole, bar a diff of inert paths alone, which runs nothing.
	ScopeWhole ScopeKind = iota
	// ScopeGoPackages narrows to the Go packages a change's import graph reaches.
	ScopeGoPackages
	// ScopeDotnetProjects narrows to the .NET test projects and test classes a change reaches.
	ScopeDotnetProjects
	// ScopePythonTestFiles narrows to the pytest test files a change's imports reach.
	ScopePythonTestFiles
	// ScopeTypeScriptTestFiles narrows to the vitest test files a change's imports reach.
	ScopeTypeScriptTestFiles
	// ScopeRustCrates narrows to the Cargo workspace members a change touches and the members depending on them.
	ScopeRustCrates
)

// scopeKindNames are the scope kinds' names in the table file, indexed by kind.
var scopeKindNames = []string{"whole", "go-packages", "dotnet-projects", "python-test-files", "typescript-test-files", "rust-crates"}

// RedFirstKind names the code that runs a diff's changed tests on the diff's base.
type RedFirstKind int

// The red-first kinds a row may name.
const (
	// RedFirstNone cannot judge a language's tests on the base, so the check passes unjudged.
	RedFirstNone RedFirstKind = iota
	// RedFirstGoOverlay runs the tests in the worktree, under a build overlay of the base's production files.
	RedFirstGoOverlay
	// RedFirstDotnetCheckout runs the tests in a checkout of the base.
	// There the changed test files keep their working-tree text.
	RedFirstDotnetCheckout
	// RedFirstPythonCheckout runs the tests by node id in a checkout of the base.
	// It judges them from the JUnit file of each tier run.
	// There the changed test-side files keep their working-tree text, and the worktree's virtual environment is linked in.
	RedFirstPythonCheckout
	// RedFirstTypeScriptCheckout runs the changed test files in a checkout of the base, once per vitest tier.
	// It judges each file from the JUnit file of each tier run.
	// There the changed test-side files keep their working-tree text, and the worktree's node_modules is linked in.
	RedFirstTypeScriptCheckout
)

// redFirstKindNames are the red-first kinds' names in the table file, indexed by kind.
var redFirstKindNames = []string{"none", "go-overlay", "dotnet-checkout", "python-checkout", "typescript-checkout"}

// ExtrasKind names the gate steps a language adds to every gate call.
type ExtrasKind int

// The gate extras kinds a row may name.
const (
	// ExtrasNone adds no step.
	ExtrasNone ExtrasKind = iota
	// ExtrasGo adds Go's steps: the guard step, the `//lym:only` markers and the comment lint.
	// It also adds the carry-over of a green package entry and the tmux tier's prebuild.
	// A tier run's `-trimpath` line and started line come with it too.
	ExtrasGo
)

// extrasKindNames are the gate extras kinds' names in the table file, indexed by kind.
var extrasKindNames = []string{"none", "go"}

// BuildCacheKind names the code that finds and trims a language's shared build cache.
type BuildCacheKind int

// The build cache kinds a row may name.
const (
	// BuildCacheNone keeps no build cache to trim.
	BuildCacheNone BuildCacheKind = iota
	// BuildCacheGo is the go command's build cache.
	BuildCacheGo
)

// buildCacheKindNames are the build cache kinds' names in the table file, indexed by kind.
var buildCacheKindNames = []string{"none", "go"}

// ToolchainKind names the code that reads a farm language's toolchain on the hub and sets it up for a farm run.
type ToolchainKind int

// The toolchain kinds a farm block may name.
// A farm block always names one, so no kind stands for none.
const (
	// ToolchainGoEnv is the Go toolchain `go env` describes, with its build cache in the farm's RAM root.
	ToolchainGoEnv ToolchainKind = iota
	// ToolchainDotnetSDK is a .NET SDK, of which a distribution sent to a farm keeps the one SDK the hub uses.
	ToolchainDotnetSDK
	// ToolchainUVPython is a uv-managed CPython install: the one whose interpreter uv finds in a worktree.
	// A distribution sent to a farm carries the caller's uv in its bin directory.
	ToolchainUVPython
	// ToolchainNodeDist is an official Node.js Linux distribution, laid out as nodejs.org's tarball:
	// the root two levels above the resolved `node` program.
	// A distribution sent to a farm keeps `node` and npm alone.
	ToolchainNodeDist
	// ToolchainRustup is a toolchain directory rustup installs: the sysroot `rustc --print sysroot` names in a worktree.
	// A distribution sent to a farm carries the caller's cargo-nextest in its bin directory.
	ToolchainRustup
)

// toolchainKindNames are the toolchain kinds' names in the table file, indexed by kind.
var toolchainKindNames = []string{"go-env", "dotnet-sdk", "uv-python", "node-dist", "rustup"}

// DependencyKind names the code that finds the dependencies a worktree names, sends them and keeps them on a farm.
type DependencyKind int

// The dependency kinds a farm block may name.
const (
	// DependenciesNone names no dependency, and a farm keeps no dependency cache for the language.
	DependenciesNone DependencyKind = iota
	// DependenciesGoSum names the module versions of the go.sum of each module of the worktree, kept in a Go module cache.
	DependenciesGoSum
	// DependenciesNuGetLock names the NuGet packages of the worktree's lock and assets files.
	// A farm keeps them in a global packages folder.
	DependenciesNuGetLock
	// DependenciesUVLock names the registry packages of the worktree's uv.lock that an install on a farm reaches.
	// A farm keeps their wheels in a flat wheel directory.
	DependenciesUVLock
	// DependenciesNPMLock names the registry tarballs of the worktree's package-lock.json that an install on a farm takes.
	// A farm keeps them by digest in an npm cache's content directory, which each run's own npm cache links to.
	DependenciesNPMLock
	// DependenciesCargoLock names the crates.io crates of the worktree's Cargo.lock.
	// A farm keeps them unpacked as a cargo directory source, which each run's cargo reads in place of crates.io.
	DependenciesCargoLock
)

// dependencyKindNames are the dependency kinds' names in the table file, indexed by kind.
var dependencyKindNames = []string{"none", "go-sum", "nuget-lock", "uv-lock", "npm-lock", "cargo-lock"}

// PlanKind names the plan-language code a language's plans turn on:
// its plan checks, beside the checks every glyph alphabet shares, and the card-target seeding a test scoper reads.
type PlanKind int

// The plan kinds a row may name.
// The zero kind runs no language's own check, so a row with no plan group names it.
const (
	// PlanNone runs no plan check of a language's own.
	PlanNone PlanKind = iota
	// PlanGo runs the checks that read Go source or the Go toolchain, the method signature check among them.
	PlanGo
	// PlanCSharp rebinds a re-signed C# member to the glyph it is minted, and a re-sign draws a batch boundary.
	PlanCSharp
	// PlanPython seeds a test scoper from the Python files and modules a card names, and runs no plan check of its own.
	PlanPython
)

// planKindNames are the plan kinds' names in the table file, indexed by kind.
var planKindNames = []string{"none", "go", "csharp", "python"}

// FormatterKind names the code that rewrites a language's source file to its canonical formatting.
type FormatterKind int

// The formatter kinds a row may name.
// The zero kind ships no formatter, so a row with no plan group names it.
const (
	// FormatterNone ships no formatter for the language.
	FormatterNone FormatterKind = iota
	// FormatterGoFormat rewrites a Go source file in-process to its go/format form.
	FormatterGoFormat
	// FormatterRuffFormat rewrites Python source files with `ruff format` from the environment of each file's project.
	FormatterRuffFormat
	// FormatterNodePackage rewrites source files with the formatter the worktree's package manifest declares:
	// prettier, else Biome's formatter, else none.
	FormatterNodePackage
	// FormatterDotnetWhitespace rewrites C# source files with `dotnet format whitespace`, which changes only whitespace.
	FormatterDotnetWhitespace
	// FormatterRustfmt rewrites Rust source files with the `rustfmt` on PATH, in each file's crate edition.
	FormatterRustfmt
)

// formatterKindNames are the formatter kinds' names in the table file, indexed by kind.
var formatterKindNames = []string{"none", "go-format", "ruff-format", "node-package", "dotnet-whitespace", "rustfmt"}

// ImportRemoverKind names the code that removes the unused imports of a language's source file.
type ImportRemoverKind int

// The import remover kinds a row may name.
// The zero kind removes nothing, so a row with no plan group names it.
const (
	// ImportRemoverNone leaves every import of the language.
	ImportRemoverNone ImportRemoverKind = iota
	// ImportRemoverDotnetStyle removes the using directives `dotnet format style` reports as unnecessary.
	ImportRemoverDotnetStyle
)

// importRemoverKindNames are the import remover kinds' names in the table file, indexed by kind.
var importRemoverKindNames = []string{"none", "dotnet-style"}

// ScopeKinds returns every scope kind: the names a row may spell, and the kinds a registry must cover.
func ScopeKinds() []ScopeKind {
	return kindsOf[ScopeKind](scopeKindNames)
}

// RedFirstKinds returns every red-first kind: the names a row may spell, and the kinds a registry must cover.
func RedFirstKinds() []RedFirstKind {
	return kindsOf[RedFirstKind](redFirstKindNames)
}

// ExtrasKinds returns every gate extras kind: the names a row may spell, and the kinds a registry must cover.
func ExtrasKinds() []ExtrasKind {
	return kindsOf[ExtrasKind](extrasKindNames)
}

// BuildCacheKinds returns every build cache kind: the names a row may spell, and the kinds a registry must cover.
func BuildCacheKinds() []BuildCacheKind {
	return kindsOf[BuildCacheKind](buildCacheKindNames)
}

// ToolchainKinds returns every toolchain kind: the names a farm block may spell, and the kinds a registry must cover.
func ToolchainKinds() []ToolchainKind {
	return kindsOf[ToolchainKind](toolchainKindNames)
}

// DependencyKinds returns every dependency kind: the names a farm block may spell, and the kinds a registry must cover.
func DependencyKinds() []DependencyKind {
	return kindsOf[DependencyKind](dependencyKindNames)
}

// PlanKinds returns every plan kind: the names a row may spell, and the kinds a registry must cover.
func PlanKinds() []PlanKind {
	return kindsOf[PlanKind](planKindNames)
}

// FormatterKinds returns every formatter kind: the names a row may spell, and the kinds a registry must cover.
func FormatterKinds() []FormatterKind {
	return kindsOf[FormatterKind](formatterKindNames)
}

// ImportRemoverKinds returns every import remover kind: the names a row may spell, and the kinds a registry must cover.
func ImportRemoverKinds() []ImportRemoverKind {
	return kindsOf[ImportRemoverKind](importRemoverKindNames)
}

// String returns the kind's name in the table file.
func (k ScopeKind) String() string { return scopeKindNames[k] }

// String returns the kind's name in the table file.
func (k RedFirstKind) String() string { return redFirstKindNames[k] }

// String returns the kind's name in the table file.
func (k ExtrasKind) String() string { return extrasKindNames[k] }

// String returns the kind's name in the table file.
func (k BuildCacheKind) String() string { return buildCacheKindNames[k] }

// String returns the kind's name in the table file.
func (k ToolchainKind) String() string { return toolchainKindNames[k] }

// String returns the kind's name in the table file.
func (k DependencyKind) String() string { return dependencyKindNames[k] }

// String returns the kind's name in the table file.
func (k PlanKind) String() string { return planKindNames[k] }

// String returns the kind's name in the table file.
func (k FormatterKind) String() string { return formatterKindNames[k] }

// String returns the kind's name in the table file.
func (k ImportRemoverKind) String() string { return importRemoverKindNames[k] }

// kindsOf returns one kind per name, in the order of names.
func kindsOf[K ~int](names []string) []K {
	kinds := make([]K, len(names))
	for i := range names {
		kinds[i] = K(i)
	}
	return kinds
}

// Row is one language: the facts lym reads about its files and its gate, and the adapter kinds behind them.
type Row struct {
	// Name is the row's name, the value of gate.scoper that picks it.
	Name string
	// Files are the facts about the language's files.
	Files Files
	// Gate are the facts about the language's gate.
	Gate Gate
	// Plan are the facts about the language's plans.
	Plan Plan
	// Session are the facts about the language's agent sessions.
	Session Session
	// Farm is the farm block the language's farm runs use: the row's own, or that of the row it names.
	// It is nil for a language no farm runs.
	Farm *Farm
	// Preset is the hub config a new hub of the language starts from; nil for a language with none.
	Preset Preset
	// Machine is the programs a machine needs for a hub of the language; nil for a row that states none.
	Machine *Machine
}

// Session are the facts about the agent sessions of a hub of one language.
type Session struct {
	// Settings map the name of each environment variable every agent session of the hub exports to its value.
	// They guard what a session runs before the gate's build has prepared its worktree.
	// One such is a package runner that would fetch a package the project does not hold.
	// A value that opens with ~/ names a path under the home directory of the session's user.
	// It is nil for a language whose sessions export none.
	Settings map[string]string
}

// Farm is a farm language's block: what a farm keeps and sets for the runs of the language.
type Farm struct {
	// Toolchain is the code that reads the hub's toolchain and sets it up for a farm run.
	Toolchain ToolchainKind
	// Programs are the toolchain's programs a run finds on PATH; the first is the one that reports its version.
	Programs []string
	// VersionPattern is the form of a toolchain version a farm keeps a distribution of.
	VersionPattern *regexp.Regexp
	// ProgramPath is the slash path of the first program inside a distribution of the toolchain.
	ProgramPath string
	// RunSettings are the environment entries the language sets over every build and command of a farm run.
	// A run fills in their placeholders.
	RunSettings []string
	// GoFlags are appended to GOFLAGS of every build and command of a farm run.
	GoFlags []string
	// Prebuilds reports whether a farm run of the language may ask for its program under test to be built once.
	// That build runs before the run's commands.
	Prebuilds bool
	// SystemPackages are the OS packages of the libraries the toolchain loads at run time.
	// The farm machine installs them in its distribution for a hub whose farm runs the language.
	// The root step is the peer setup script that `lym peer start` writes and prints there.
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

// placeholderPattern matches each placeholder of a run setting.
var placeholderPattern = regexp.MustCompile(`\{[^{}]*\}`)

// Files are the facts about one language's files.
type Files struct {
	// SourceExtensions are the extensions of the language's source files; no two rows share one.
	SourceExtensions []string `yaml:"source_extensions"`
	// RunnerExtensions are the extensions of the other files the language's test runners run, such as a .js test file.
	RunnerExtensions []string `yaml:"runner_extensions"`
	// FixtureDirs are the names of directories whose files tests read by path.
	FixtureDirs []string `yaml:"fixture_dirs"`
	// ToolPaths are the names of the directories the language's tools leave that no test reads, such as a venv or a cache.
	ToolPaths []string `yaml:"tool_paths"`
	// ShellGuardExtensions are the extensions of the files the shell guard refuses a shell write to.
	ShellGuardExtensions []string `yaml:"shell_guard_extensions"`
	// ScriptInterpreters are the commands that run a script of the language, such as python3.
	// The shell guard refuses them to a run session of a hub of any other language.
	ScriptInterpreters []string `yaml:"script_interpreters"`
	// BuildConfig are the build configuration files a landing's merge fixer may not change.
	BuildConfig BuildConfig `yaml:"build_config"`
}

// BuildConfig names a language's build configuration files.
type BuildConfig struct {
	// BaseNames are the base names of the files, such as go.mod.
	BaseNames []string `yaml:"base_names"`
	// Extensions are the extensions of the files, such as .csproj.
	Extensions []string `yaml:"extensions"`
}

// Gate are the facts about one language's gate.
type Gate struct {
	// Scope is the code that narrows a computed, base or card scope.
	Scope ScopeKind
	// OwnAsDiff makes a gate key of scope own run as scope diff.
	// It is set for a scope kind that cannot narrow to the changed units alone.
	OwnAsDiff bool
	// CardAsDiff makes a --card call run the diff scope and say so on stderr.
	// It is set for a scope kind that reads no plan cards.
	CardAsDiff bool
	// TestUnit names what a narrowed share selects, as in "the scope selected no test class".
	// It is empty for a scope kind that never reports a share with no test.
	TestUnit string
	// RedFirst is the code that runs the diff's changed tests on the diff's base.
	RedFirst RedFirstKind
	// RedFirstSharedBuild records that the language's tests run from built output,
	// so a red-first check needs the hub's shared build first.
	// A row that leaves it false runs no shared build in the checkout of the base.
	RedFirstSharedBuild bool
	// FarmLanguage names the language of a farm run of the hub, as the farm's wire protocol spells it:
	// the name of the row whose farm block the row's runs use.
	// It is empty for a language whose runs the farm does not take.
	FarmLanguage string
	// BuildCache is the code that finds and trims the language's shared build cache.
	BuildCache BuildCacheKind
	// Extras are the gate steps the language adds.
	Extras ExtrasKind
	// Narrowing names the files a gate narrowed to the scope is trusted over; nil trusts it over no change.
	Narrowing *Narrowing
}

// Narrowing names the source files whose tests a gate narrowed to a language's scope reaches.
type Narrowing struct {
	// Extension is the extension of the source files.
	Extension string `yaml:"extension"`
	// FixtureDir is the name of a directory whose files tests read by path, outside what the scope reaches.
	FixtureDir string `yaml:"fixture_dir"`
}

// Plan are the facts about one language's plans.
// Each is absent for a language whose plans have none.
type Plan struct {
	// GlyphAlphabet is quarry's name for the alphabet a plan of the language parses its refs in.
	// A plan's language may name the row by it.
	// It is empty for a language whose plans carry no glyph, so their glyph checks are off.
	GlyphAlphabet string
	// TestFiles name the language's test files.
	TestFiles TestFiles
	// Kind is the plan-language code a plan of the language turns on.
	Kind PlanKind
	// Formatter is the code that rewrites a source file of the language to its canonical formatting.
	Formatter FormatterKind
	// ImportRemover is the code that removes the unused imports of a source file of the language.
	ImportRemover ImportRemoverKind
	// Comments is the code that tells the comments of a source file of the language from its code.
	Comments CommentKind
}

// TestFiles name a language's test files by their base names and the directories that hold them.
type TestFiles struct {
	// NamePrefixes are prefixes of a test file's base name, such as test_.
	// A source file of the language so named is a test file.
	NamePrefixes []string `yaml:"name_prefixes"`
	// NameSuffixes are suffixes of a test file's base name, such as _test.go.
	NameSuffixes []string `yaml:"name_suffixes"`
	// DirSuffixes are suffixes of a directory name: a source file of the language under such a directory is a test file.
	DirSuffixes []string `yaml:"dir_suffixes"`
}

// DeclaresTestFiles reports whether the row names any test-file pattern.
func (r Row) DeclaresTestFiles() bool {
	files := r.Plan.TestFiles
	return len(files.NamePrefixes) > 0 || len(files.NameSuffixes) > 0 || len(files.DirSuffixes) > 0
}

// IsTestFile reports whether p, a slash-separated repository-relative path, is a test file of the row's language.
// Such a file's base name ends in a name suffix.
// A file with one of the row's source extensions whose base name opens with a name prefix is one too.
// So is such a file under a directory whose name ends in a directory suffix.
// A row that names no pattern reads every path as a test file.
// A cap built on it then over-covers rather than lets a test edit through.
func (r Row) IsTestFile(p string) bool {
	if !r.DeclaresTestFiles() || r.NamesTestFile(p) {
		return true
	}
	if !slices.Contains(r.Files.SourceExtensions, path.Ext(p)) {
		return false
	}
	return slices.ContainsFunc(strings.Split(path.Dir(p), "/"), func(dir string) bool { return hasSuffixIn(dir, r.Plan.TestFiles.DirSuffixes) })
}

// NamesTestFile reports whether the base name of p, a slash-separated path, names a test file of the row's language.
// It does when the base name ends in a name suffix.
// It does too when p has one of the row's source extensions and its base name opens with a name prefix.
// The directories that hold p count for nothing, so a test runner's own name rule reads the same.
// A row that names no pattern names no file.
func (r Row) NamesTestFile(p string) bool {
	base := path.Base(p)
	if hasSuffixIn(base, r.Plan.TestFiles.NameSuffixes) {
		return true
	}
	return slices.Contains(r.Files.SourceExtensions, path.Ext(p)) &&
		slices.ContainsFunc(r.Plan.TestFiles.NamePrefixes, func(prefix string) bool { return strings.HasPrefix(base, prefix) })
}

// IsCodeFile reports whether p, a slash-separated repository-relative path, has a source or runner extension of the row.
// A file under one of the row's fixture or tool directories is none.
func (r Row) IsCodeFile(p string) bool {
	return slices.Contains(slices.Concat(r.Files.SourceExtensions, r.Files.RunnerExtensions), path.Ext(p)) &&
		!slices.ContainsFunc(strings.Split(path.Dir(p), "/"), func(dir string) bool {
			return slices.Contains(r.Files.FixtureDirs, dir) || slices.Contains(r.Files.ToolPaths, dir)
		})
}

// hasSuffixIn reports whether name ends in one of suffixes.
func hasSuffixIn(name string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

// Table is lym's language table, its rows in file order.
type Table struct {
	rows []Row
	// unrowedScriptInterpreters are the script interpreters of the languages no row holds.
	unrowedScriptInterpreters []string
}

// UnrowedScriptInterpreters returns the commands that run a script of a language no row holds, in file order.
func (t Table) UnrowedScriptInterpreters() []string {
	return slices.Clone(t.unrowedScriptInterpreters)
}

// AbsentPlanLanguage is the language a plan with no language names.
const AbsentPlanLanguage = "go"

// PlanRow returns the row a plan's language names, and whether one does.
// A plan names a row by the row's name or by its glyph alphabet's name, and an empty language names AbsentPlanLanguage.
func (t Table) PlanRow(language string) (Row, bool) {
	if language == "" {
		language = AbsentPlanLanguage
	}
	index := slices.IndexFunc(t.rows, func(row Row) bool { return row.Name == language || row.Plan.GlyphAlphabet == language })
	if index < 0 {
		return Row{}, false
	}
	return t.rows[index], true
}

// PlanLanguages returns every name a plan's language may give, in file order:
// each row's name, followed by its glyph alphabet's name when that differs.
func (t Table) PlanLanguages() []string {
	var names []string
	for _, row := range t.rows {
		names = append(names, row.Name)
		if row.Plan.GlyphAlphabet != "" && row.Plan.GlyphAlphabet != row.Name {
			names = append(names, row.Plan.GlyphAlphabet)
		}
	}
	return names
}

// RowOfSourceExtension returns the row whose source extensions hold extension, and whether one does.
func (t Table) RowOfSourceExtension(extension string) (Row, bool) {
	index := slices.IndexFunc(t.rows, func(row Row) bool { return slices.Contains(row.Files.SourceExtensions, extension) })
	if index < 0 {
		return Row{}, false
	}
	return t.rows[index], true
}

// IsAnyTestFile reports whether p, a slash-separated repository-relative path, is a test file of any row.
// Only a row that names test-file patterns counts; a row that names none adds nothing.
func (t Table) IsAnyTestFile(p string) bool {
	return slices.ContainsFunc(t.rows, func(row Row) bool { return row.DeclaresTestFiles() && row.IsTestFile(p) })
}

// FixtureDirsOf returns the fixture directories of every row whose scope kind is kind, in file order.
func (t Table) FixtureDirsOf(kind ScopeKind) []string {
	var dirs []string
	for _, row := range t.rows {
		if row.Gate.Scope == kind {
			dirs = append(dirs, row.Files.FixtureDirs...)
		}
	}
	return dirs
}

// Rows returns the table's rows in file order.
func (t Table) Rows() []Row {
	return slices.Clone(t.rows)
}

// Lookup returns the row named name, and whether the table holds one.
func (t Table) Lookup(name string) (Row, bool) {
	index := slices.IndexFunc(t.rows, func(row Row) bool { return row.Name == name })
	if index < 0 {
		return Row{}, false
	}
	return t.rows[index], true
}

// Names returns the rows' names in file order.
func (t Table) Names() []string {
	names := make([]string, len(t.rows))
	for i, row := range t.rows {
		names[i] = row.Name
	}
	return names
}

// FarmLanguages returns the names of the rows that own a farm block, in file order: the languages a farm runs.
func (t Table) FarmLanguages() []string {
	var names []string
	for _, row := range t.rows {
		if row.ownsFarm() {
			names = append(names, row.Name)
		}
	}
	return names
}

// FarmOf returns the farm block of the row named language, and whether that row owns one.
func (t Table) FarmOf(language string) (Farm, bool) {
	row, ok := t.Lookup(language)
	if !ok || !row.ownsFarm() {
		return Farm{}, false
	}
	return *row.Farm, true
}

// ownsFarm reports whether the row's farm block is its own rather than another row's.
func (r Row) ownsFarm() bool {
	return r.Farm != nil && r.Gate.FarmLanguage == r.Name
}

// SourceExtensionsOf returns the source extensions of every row whose scope kind is kind, in file order.
func (t Table) SourceExtensionsOf(kind ScopeKind) []string {
	var extensions []string
	for _, row := range t.rows {
		if row.Gate.Scope == kind {
			extensions = append(extensions, row.Files.SourceExtensions...)
		}
	}
	return extensions
}

// Shipped returns the table lym ships, parsed once.
// It panics on a shipped file that does not parse, which a test of this package catches before release.
var Shipped = sync.OnceValue(func() Table {
	table, err := Parse(shippedFile)
	if err != nil {
		panic("langtable: the shipped language table does not parse: " + err.Error())
	}
	return table
})

// tableFile is the table file as it is spelled.
type tableFile struct {
	Languages                 []rowFile `yaml:"languages"`
	UnrowedScriptInterpreters []string  `yaml:"unrowed_script_interpreters"`
}

// rowFile is one row as it is spelled, its kinds still names.
type rowFile struct {
	Name  string   `yaml:"name"`
	Files Files    `yaml:"files"`
	Gate  gateFile `yaml:"gate"`
	// Plan is the row's plan group, absent for a language whose plans have no fact of their own.
	Plan planFile `yaml:"plan"`
	// Session is the row's session group, absent for a language whose sessions export no setting.
	Session sessionFile `yaml:"session"`
	// Farm is the row's own farm block.
	Farm *farmFile `yaml:"farm"`
	// FarmFrom names the row whose farm block the row's runs use.
	FarmFrom string `yaml:"farm_from"`
	// Preset is the row's preset, absent for a language with none.
	Preset yaml.Node `yaml:"preset"`
	// Machine is the row's machine block, absent for a row that states none and empty for a language that needs no program.
	Machine *[]machineProgramFile `yaml:"machine"`
}

// sessionFile is a row's session facts as they are spelled, each setting a NAME=value entry.
type sessionFile struct {
	Settings []string `yaml:"settings"`
}

// farmFile is a farm block as it is spelled, its kinds still names.
type farmFile struct {
	Toolchain      string   `yaml:"toolchain"`
	Programs       []string `yaml:"programs"`
	VersionPattern string   `yaml:"version_pattern"`
	ProgramPath    string   `yaml:"program_path"`
	RunSettings    []string `yaml:"run_settings"`
	GoFlags        []string `yaml:"go_flags"`
	Prebuilds      bool     `yaml:"prebuilds"`
	SystemPackages []string `yaml:"system_packages"`
	Dependencies   string   `yaml:"dependencies"`
}

// gateFile is a row's gate facts as they are spelled, its kinds still names.
type gateFile struct {
	Scope               string     `yaml:"scope"`
	OwnAsDiff           bool       `yaml:"own_as_diff"`
	CardAsDiff          bool       `yaml:"card_as_diff"`
	TestUnit            string     `yaml:"test_unit"`
	RedFirst            string     `yaml:"red_first"`
	RedFirstSharedBuild bool       `yaml:"red_first_shared_build"`
	BuildCache          string     `yaml:"build_cache"`
	Extras              string     `yaml:"extras"`
	Narrowing           *Narrowing `yaml:"narrowing"`
}

// planFile is a row's plan facts as they are spelled, its kinds still names and each kind absent for none.
type planFile struct {
	GlyphAlphabet string    `yaml:"glyph_alphabet"`
	TestFiles     TestFiles `yaml:"test_files"`
	Kind          string    `yaml:"kind"`
	Formatter     string    `yaml:"formatter"`
	ImportRemover string    `yaml:"import_remover"`
	Comments      string    `yaml:"comments"`
}

// extensionPattern is the shape of every extension a row names: a dot, then lowercase letters and digits.
// The shell guard joins the extensions into a regular expression, so no other character may appear.
var extensionPattern = regexp.MustCompile(`^\.[a-z0-9]+$`)

// interpreterPattern is the shape of every script interpreter a row names:
// a lowercase letter, then lowercase letters, digits and dashes.
// The shell guard names the interpreters in a regular expression and in its deny text, so no other character may appear.
var interpreterPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Parse reads a table file.
// It refuses an unknown key, a row with no name, two rows of one name and a kind its concern does not declare.
// It also refuses a source extension two rows share and an extension not of a dot and lowercase letters and digits.
// It refuses a script interpreter not of a lowercase letter followed by lowercase letters, digits and dashes.
// That holds for a row's interpreters and the unrowed ones alike.
// It refuses a glyph alphabet name that equals another row's name or that two rows share.
// It refuses a row with both a farm block and a farm reference, and a farm reference to a row that owns no block.
// A block must name a program, a version pattern that compiles and a relative program path.
// Its run settings must be of the form NAME=value, with no placeholder but {home}, {temp}, {root} and {toolchain}.
// A row's session settings must be of the form NAME=value too, each name once.
// A row's preset must map module names to dotted keys and their values, each name once.
// A row's machine block, which a row may leave out, must name each program's docs and a route or the fact it requires.
// Its probe_env entries must be of the form NAME=value too.
func Parse(data []byte) (Table, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file tableFile
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return Table{}, fmt.Errorf("language table: %w", err)
	}
	var laterDocument tableFile
	if err := decoder.Decode(&laterDocument); !errors.Is(err, io.EOF) {
		return Table{}, errors.New("language table: more than one YAML document; want one")
	}
	if len(file.Languages) == 0 {
		return Table{}, errors.New("language table: no row; want one row per language under languages")
	}
	for _, interpreter := range file.UnrowedScriptInterpreters {
		if !interpreterPattern.MatchString(interpreter) {
			return Table{}, fmt.Errorf("language table: unrowed script interpreter %q; want a lowercase letter followed by lowercase letters, digits and dashes", interpreter)
		}
	}
	table := Table{rows: make([]Row, 0, len(file.Languages)), unrowedScriptInterpreters: file.UnrowedScriptInterpreters}
	sourceOwners := map[string]string{}
	for _, spelled := range file.Languages {
		row, err := parseRow(spelled)
		if err != nil {
			return Table{}, err
		}
		if _, taken := table.Lookup(row.Name); taken {
			return Table{}, fmt.Errorf("language table: row %q appears twice; want one row per name", row.Name)
		}
		for _, extension := range row.Files.SourceExtensions {
			if owner, shared := sourceOwners[extension]; shared {
				return Table{}, fmt.Errorf("language table: rows %q and %q both name the source extension %s; want each source extension in one row", owner, row.Name, extension)
			}
			sourceOwners[extension] = row.Name
		}
		table.rows = append(table.rows, row)
	}
	if err := checkGlyphAlphabets(table.rows); err != nil {
		return Table{}, err
	}
	// A reference resolves once every row is read, so it may name a row further down the file.
	for i, spelled := range file.Languages {
		if spelled.FarmFrom == "" {
			continue
		}
		owner, ok := table.Lookup(spelled.FarmFrom)
		if !ok || !owner.ownsFarm() {
			return Table{}, fmt.Errorf("language table: row %q: its farm_from names %q, which is no row with a farm block of its own; "+
				"want the name of a row that owns a farm block", spelled.Name, spelled.FarmFrom)
		}
		table.rows[i].Farm = owner.Farm
		table.rows[i].Gate.FarmLanguage = owner.Name
	}
	return table, nil
}

// parseRow checks one spelled row and resolves its kind names.
func parseRow(spelled rowFile) (Row, error) {
	if strings.TrimSpace(spelled.Name) == "" {
		return Row{}, errors.New("language table: a row has no name; want each row to name its language")
	}
	refusal := func(format string, args ...any) error {
		return fmt.Errorf("language table: row %q: "+format, append([]any{spelled.Name}, args...)...)
	}
	extensions := slices.Concat(spelled.Files.SourceExtensions, spelled.Files.RunnerExtensions, spelled.Files.ShellGuardExtensions, spelled.Files.BuildConfig.Extensions)
	if spelled.Gate.Narrowing != nil {
		extensions = append(extensions, spelled.Gate.Narrowing.Extension)
	}
	for _, extension := range extensions {
		if !extensionPattern.MatchString(extension) {
			return Row{}, refusal("extension %q; want a dot followed by lowercase letters and digits", extension)
		}
	}
	for _, interpreter := range spelled.Files.ScriptInterpreters {
		if !interpreterPattern.MatchString(interpreter) {
			return Row{}, refusal("script interpreter %q; want a lowercase letter followed by lowercase letters, digits and dashes", interpreter)
		}
	}
	scope, err := kindNamed("scope", ScopeKinds(), spelled.Gate.Scope)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	redFirst, err := kindNamed("red_first", RedFirstKinds(), spelled.Gate.RedFirst)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	buildCache, err := kindNamed("build_cache", BuildCacheKinds(), spelled.Gate.BuildCache)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	extras, err := kindNamed("extras", ExtrasKinds(), spelled.Gate.Extras)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	plan, err := parsePlan(spelled.Plan)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	session, err := parseSession(spelled.Session)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	preset, err := parsePreset(spelled.Preset)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	machine, err := parseMachine(spelled.Machine)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	row := Row{
		Name:  spelled.Name,
		Files: spelled.Files,
		Gate: Gate{
			Scope: scope, OwnAsDiff: spelled.Gate.OwnAsDiff, CardAsDiff: spelled.Gate.CardAsDiff, TestUnit: spelled.Gate.TestUnit,
			RedFirst: redFirst, RedFirstSharedBuild: spelled.Gate.RedFirstSharedBuild, BuildCache: buildCache, Extras: extras,
			Narrowing: spelled.Gate.Narrowing,
		},
		Plan:    plan,
		Session: session,
		Preset:  preset,
		Machine: machine,
	}
	if spelled.Farm == nil {
		return row, nil
	}
	if spelled.FarmFrom != "" {
		return Row{}, refusal("it has a farm block and names the farm_from %q; want one of the two", spelled.FarmFrom)
	}
	farm, err := parseFarm(*spelled.Farm)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	row.Farm, row.Gate.FarmLanguage = &farm, spelled.Name
	return row, nil
}

// parsePlan resolves a row's plan kind names, reading an absent kind as none.
func parsePlan(spelled planFile) (Plan, error) {
	orNone := func(name string) string {
		if name == "" {
			return planKindNames[PlanNone]
		}
		return name
	}
	kind, err := kindNamed("plan", PlanKinds(), orNone(spelled.Kind))
	if err != nil {
		return Plan{}, err
	}
	formatter, err := kindNamed("formatter", FormatterKinds(), orNone(spelled.Formatter))
	if err != nil {
		return Plan{}, err
	}
	importRemover, err := kindNamed("import_remover", ImportRemoverKinds(), orNone(spelled.ImportRemover))
	if err != nil {
		return Plan{}, err
	}
	comments, err := kindNamed("comments", CommentKinds(), orNone(spelled.Comments))
	if err != nil {
		return Plan{}, err
	}
	return Plan{GlyphAlphabet: spelled.GlyphAlphabet, TestFiles: spelled.TestFiles, Kind: kind, Formatter: formatter, ImportRemover: importRemover, Comments: comments}, nil
}

// parseSession resolves a row's session settings into variable names and values.
// An entry that is not NAME=value, and a name given twice, are refused.
func parseSession(spelled sessionFile) (Session, error) {
	if len(spelled.Settings) == 0 {
		return Session{}, nil
	}
	settings := make(map[string]string, len(spelled.Settings))
	for _, setting := range spelled.Settings {
		name, value, ok := strings.Cut(setting, "=")
		if !ok || name == "" {
			return Session{}, fmt.Errorf("its session setting %q; want NAME=value", setting)
		}
		if _, repeated := settings[name]; repeated {
			return Session{}, fmt.Errorf("its session settings name %s twice; want each variable once", name)
		}
		settings[name] = value
	}
	return Session{Settings: settings}, nil
}

// checkGlyphAlphabets refuses a glyph alphabet name that equals another row's name or that two rows share.
// A plan's language names a row by either name, so each name must pick one row.
func checkGlyphAlphabets(rows []Row) error {
	alphabetOwners := map[string]string{}
	for _, row := range rows {
		alphabet := row.Plan.GlyphAlphabet
		if alphabet == "" {
			continue
		}
		if owner, shared := alphabetOwners[alphabet]; shared {
			return fmt.Errorf("language table: rows %q and %q both name the glyph alphabet %q; want each glyph alphabet in one row", owner, row.Name, alphabet)
		}
		alphabetOwners[alphabet] = row.Name
		if slices.ContainsFunc(rows, func(other Row) bool { return other.Name == alphabet && other.Name != row.Name }) {
			return fmt.Errorf("language table: row %q: its glyph alphabet %q is another row's name; want a glyph alphabet no other row is named", row.Name, alphabet)
		}
	}
	return nil
}

// parseFarm checks a row's own farm block and resolves its kind names.
func parseFarm(spelled farmFile) (Farm, error) {
	toolchain, err := kindNamed("farm toolchain", ToolchainKinds(), spelled.Toolchain)
	if err != nil {
		return Farm{}, err
	}
	dependencies, err := kindNamed("farm dependencies", DependencyKinds(), spelled.Dependencies)
	if err != nil {
		return Farm{}, err
	}
	if len(spelled.Programs) == 0 || slices.Contains(spelled.Programs, "") {
		return Farm{}, fmt.Errorf("its farm programs are %q; want at least one program name and no empty one", spelled.Programs)
	}
	if spelled.VersionPattern == "" {
		return Farm{}, fmt.Errorf("its farm version_pattern is empty; want a regular expression of a toolchain version")
	}
	versionPattern, err := regexp.Compile(spelled.VersionPattern)
	if err != nil {
		return Farm{}, fmt.Errorf("its farm version_pattern %q does not compile (%v); want a regular expression of a toolchain version", spelled.VersionPattern, err)
	}
	if !fs.ValidPath(spelled.ProgramPath) || spelled.ProgramPath == "." {
		return Farm{}, fmt.Errorf("its farm program_path %q; want a slash path inside a distribution", spelled.ProgramPath)
	}
	known := []string{homePlaceholder, tempPlaceholder, rootPlaceholder, toolchainPlaceholder}
	for _, setting := range spelled.RunSettings {
		if name, _, ok := strings.Cut(setting, "="); !ok || name == "" {
			return Farm{}, fmt.Errorf("its farm run setting %q; want NAME=value", setting)
		}
		for _, placeholder := range placeholderPattern.FindAllString(setting, -1) {
			if !slices.Contains(known, placeholder) {
				return Farm{}, fmt.Errorf("its farm run setting %q holds the placeholder %s; want only %s", setting, placeholder, strings.Join(known, ", "))
			}
		}
	}
	return Farm{
		Toolchain: toolchain, Programs: spelled.Programs, VersionPattern: versionPattern, ProgramPath: spelled.ProgramPath,
		RunSettings: spelled.RunSettings, GoFlags: spelled.GoFlags, Prebuilds: spelled.Prebuilds,
		SystemPackages: spelled.SystemPackages, Dependencies: dependencies,
	}, nil
}

// kindNamed returns the kind a row's gate fact named key names, from the kinds its concern declares.
func kindNamed[K interface {
	~int
	fmt.Stringer
}](key string, kinds []K, name string) (K, error) {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		if kind.String() == name {
			return kind, nil
		}
		names[i] = kind.String()
	}
	return 0, fmt.Errorf("its %s kind %q is no kind lym declares; want one of %s", key, name, strings.Join(names, ", "))
}
