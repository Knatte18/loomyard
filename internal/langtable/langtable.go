// langtable.go declares the table's rows and kinds, parses the table file and loads the shipped one.

package langtable

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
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
)

// scopeKindNames are the scope kinds' names in the table file, indexed by kind.
var scopeKindNames = []string{"whole", "go-packages", "dotnet-projects", "python-test-files"}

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
)

// redFirstKindNames are the red-first kinds' names in the table file, indexed by kind.
var redFirstKindNames = []string{"none", "go-overlay", "dotnet-checkout"}

// ExtrasKind names the gate steps a language adds to every gate call.
type ExtrasKind int

// The gate extras kinds a row may name.
const (
	// ExtrasNone adds no step.
	ExtrasNone ExtrasKind = iota
	// ExtrasGo adds Go's steps:
	// the guard step, the `//lym:only` markers, the carry-over of a green package entry and the tmux tier's prebuild.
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

// ScopeKinds returns every scope kind, so a registry can check that it covers each.
func ScopeKinds() []ScopeKind {
	return kindsOf[ScopeKind](scopeKindNames)
}

// RedFirstKinds returns every red-first kind, so a registry can check that it covers each.
func RedFirstKinds() []RedFirstKind {
	return kindsOf[RedFirstKind](redFirstKindNames)
}

// ExtrasKinds returns every gate extras kind, so a registry can check that it covers each.
func ExtrasKinds() []ExtrasKind {
	return kindsOf[ExtrasKind](extrasKindNames)
}

// BuildCacheKinds returns every build cache kind, so a registry can check that it covers each.
func BuildCacheKinds() []BuildCacheKind {
	return kindsOf[BuildCacheKind](buildCacheKindNames)
}

// String returns the kind's name in the table file.
func (k ScopeKind) String() string { return scopeKindNames[k] }

// String returns the kind's name in the table file.
func (k RedFirstKind) String() string { return redFirstKindNames[k] }

// String returns the kind's name in the table file.
func (k ExtrasKind) String() string { return extrasKindNames[k] }

// String returns the kind's name in the table file.
func (k BuildCacheKind) String() string { return buildCacheKindNames[k] }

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
}

// Files are the facts about one language's files.
type Files struct {
	// SourceExtensions are the extensions of the language's source files; no two rows share one.
	SourceExtensions []string `yaml:"source_extensions"`
	// FixtureDirs are the names of directories whose files tests read by path.
	FixtureDirs []string `yaml:"fixture_dirs"`
	// ToolPaths are the names of the directories the language's tools leave that no test reads, such as a venv or a cache.
	ToolPaths []string `yaml:"tool_paths"`
	// ShellGuardExtensions are the extensions of the files the shell guard refuses a shell write to.
	ShellGuardExtensions []string `yaml:"shell_guard_extensions"`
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
	// The red-first check does not read it yet.
	RedFirstSharedBuild bool
	// FarmLanguage names the language of a farm run of the hub, as the farm's wire protocol spells it.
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

// Table is lym's language table, its rows in file order.
type Table struct {
	rows []Row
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
	Languages []rowFile `yaml:"languages"`
}

// rowFile is one row as it is spelled, its kinds still names.
type rowFile struct {
	Name  string   `yaml:"name"`
	Files Files    `yaml:"files"`
	Gate  gateFile `yaml:"gate"`
}

// gateFile is a row's gate facts as they are spelled, its kinds still names.
type gateFile struct {
	Scope               string     `yaml:"scope"`
	OwnAsDiff           bool       `yaml:"own_as_diff"`
	CardAsDiff          bool       `yaml:"card_as_diff"`
	TestUnit            string     `yaml:"test_unit"`
	RedFirst            string     `yaml:"red_first"`
	RedFirstSharedBuild bool       `yaml:"red_first_shared_build"`
	FarmLanguage        string     `yaml:"farm_language"`
	BuildCache          string     `yaml:"build_cache"`
	Extras              string     `yaml:"extras"`
	Narrowing           *Narrowing `yaml:"narrowing"`
}

// extensionPattern is the shape of every extension a row names: a dot, then lowercase letters and digits.
// The shell guard joins the extensions into a regular expression, so no other character may appear.
var extensionPattern = regexp.MustCompile(`^\.[a-z0-9]+$`)

// Parse reads a table file.
// It refuses an unknown key, a row with no name, two rows of one name and a kind its concern does not declare.
// It also refuses a source extension two rows share and an extension not of a dot and lowercase letters and digits.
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
	table := Table{rows: make([]Row, 0, len(file.Languages))}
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
	extensions := slices.Concat(spelled.Files.SourceExtensions, spelled.Files.ShellGuardExtensions, spelled.Files.BuildConfig.Extensions)
	if spelled.Gate.Narrowing != nil {
		extensions = append(extensions, spelled.Gate.Narrowing.Extension)
	}
	for _, extension := range extensions {
		if !extensionPattern.MatchString(extension) {
			return Row{}, refusal("extension %q; want a dot followed by lowercase letters and digits", extension)
		}
	}
	scope, err := kindNamed[ScopeKind]("scope", scopeKindNames, spelled.Gate.Scope)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	redFirst, err := kindNamed[RedFirstKind]("red_first", redFirstKindNames, spelled.Gate.RedFirst)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	buildCache, err := kindNamed[BuildCacheKind]("build_cache", buildCacheKindNames, spelled.Gate.BuildCache)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	extras, err := kindNamed[ExtrasKind]("extras", extrasKindNames, spelled.Gate.Extras)
	if err != nil {
		return Row{}, refusal("%w", err)
	}
	return Row{
		Name:  spelled.Name,
		Files: spelled.Files,
		Gate: Gate{
			Scope: scope, OwnAsDiff: spelled.Gate.OwnAsDiff, CardAsDiff: spelled.Gate.CardAsDiff, TestUnit: spelled.Gate.TestUnit,
			RedFirst: redFirst, RedFirstSharedBuild: spelled.Gate.RedFirstSharedBuild, FarmLanguage: spelled.Gate.FarmLanguage, BuildCache: buildCache, Extras: extras,
			Narrowing: spelled.Gate.Narrowing,
		},
	}, nil
}

// kindNamed returns the kind a row's gate fact named key names, from the names its concern declares.
func kindNamed[K ~int](key string, names []string, name string) (K, error) {
	index := slices.Index(names, name)
	if index < 0 {
		return 0, fmt.Errorf("its %s kind %q is no kind lym declares; want one of %s", key, name, strings.Join(names, ", "))
	}
	return K(index), nil
}
