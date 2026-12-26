// targets_test.go drives the pure core of DeriveTargets over a hand-built package graph and changed-path list.

package impactset

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTargetsFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	guardsD := []GuardTest{{Name: "TestGuardD", Tier: 0}, {Name: "TestGuardD2", Tier: 1}}
	guards := map[string][]GuardTest{"internal/d": guardsD, "internal/a": {{Name: "TestGuardA", Tier: 1}}}
	root := func(packages ...string) []ModuleTargets {
		return []ModuleTargets{{Dir: ".", Packages: packages}}
	}
	fromA := func() []ModuleTargets {
		return root("./cmd/lym", "./internal/a", "./internal/b", "./internal/c", "./internal/tmuxonly")
	}

	binaryTests := []string{"internal/e"}
	graphWithoutLymbin := moduleGraph{byImportPath: map[string]pkg{}, byDir: map[string]pkg{}}
	for importPath, p := range testGraph().byImportPath {
		if p.Dir != lymbinDir {
			graphWithoutLymbin.byImportPath[importPath] = p
			graphWithoutLymbin.byDir[p.Dir] = p
		}
	}

	// The importing-builder graph is the test graph plus internal/f.
	// internal/f imports internal/a, and its tests build the binary.
	var withBuilderPackages []pkg
	for _, p := range testGraph().byImportPath {
		withBuilderPackages = append(withBuilderPackages, p)
	}
	withBuilderPackages = append(withBuilderPackages,
		pkg{ImportPath: "m/internal/f", Dir: "internal/f", Imports: []string{"m/internal/a"}, TestImports: []string{"m/internal/testkit/lymbin"}})
	graphWithImportingBuilder := newModuleGraph(withBuilderPackages)
	builtByEAndF := []string{"internal/e", "internal/f"}

	// The nested-module graph is the test graph plus package p of a module at nested, which internal/g imports.
	var nestedPackages []pkg
	for _, p := range testGraph().byImportPath {
		nestedPackages = append(nestedPackages, p)
	}
	nestedPackages = append(nestedPackages,
		pkg{ImportPath: "n/p", Dir: "nested/p", ModuleDir: "nested"},
		pkg{ImportPath: "m/internal/g", Dir: "internal/g", Imports: []string{"n/p"}})
	graphWithNestedModule := newModuleGraph(nestedPackages)

	endsIn := func(suffix string) func(rel string) bool {
		return func(rel string) bool { return strings.HasSuffix(rel, suffix) }
	}
	tests := []struct {
		name        string
		graph       *moduleGraph
		changed     []string
		rules       PathRules
		guards      map[string][]GuardTest
		watched     map[string][]WatchedTest
		changedOnly bool
		want        Targets
	}{
		{
			name:        "the changed-only set holds the changed package alone, and a dependent package's guards go to the guard list",
			changed:     []string{"internal/a/a.go"},
			guards:      map[string][]GuardTest{"internal/a": {{Name: "TestGuardA", Tier: 1}}, "internal/b": {{Name: "TestGuardB", Tier: 0}}},
			changedOnly: true,
			want: Targets{
				Modules:      root("./internal/a"),
				Guards:       map[string][]GuardTest{"internal/b": {{Name: "TestGuardB", Tier: 0}}},
				InsideGuards: map[string][]GuardTest{"internal/a": {{Name: "TestGuardA", Tier: 1}}},
				BinaryTests:  binaryTests,
			},
		},
		{
			name:        "the changed-only set of a cmd/lym change adds no package that builds the binary",
			changed:     []string{"cmd/lym/main.go"},
			changedOnly: true,
			want:        Targets{Modules: root("./cmd/lym"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:        "the changed-only set still falls back on a go.mod change",
			changed:     []string{"internal/a/a.go", "go.mod"},
			changedOnly: true,
			want:        Targets{Whole: true, Fallback: "go.mod changed"},
		},
		{
			name:    "one changed package yields it and its reverse dependencies, tmux and llm test imports included, and splits the guards at the set",
			changed: []string{"internal/a/a.go"},
			guards:  guards,
			want: Targets{
				Modules:      fromA(),
				Guards:       map[string][]GuardTest{"internal/d": guardsD},
				InsideGuards: map[string][]GuardTest{"internal/a": {{Name: "TestGuardA", Tier: 1}}},
				BinaryTests:  binaryTests,
			},
		},
		{
			name:    "a change to a dependency of cmd/lym leaves out a package that reaches it only through the binary",
			changed: []string{"internal/b/b.go"},
			want:    Targets{Modules: root("./cmd/lym", "./internal/b", "./internal/c"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a change to the cmd/lym main package pulls in every package that builds the binary",
			changed: []string{"cmd/lym/main.go"},
			want:    Targets{Modules: root("./cmd/lym", "./internal/e"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a changed package whose tests build the binary stays changed beside a cmd/lym change",
			changed: []string{"cmd/lym/main.go", "internal/e/e.go"},
			want:    Targets{Modules: root("./cmd/lym", "./internal/e"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a package reached by imports that also builds the binary is in the set once when cmd/lym changed too",
			graph:   &graphWithImportingBuilder,
			changed: []string{"internal/a/a.go", "cmd/lym/main.go"},
			want: Targets{
				Modules:     root("./cmd/lym", "./internal/a", "./internal/b", "./internal/c", "./internal/e", "./internal/f", "./internal/tmuxonly"),
				Guards:      map[string][]GuardTest{},
				BinaryTests: builtByEAndF,
			},
		},
		{
			name:    "a package reached by imports that also builds the binary is in the set while cmd/lym is unchanged",
			graph:   &graphWithImportingBuilder,
			changed: []string{"internal/a/a.go"},
			want: Targets{
				Modules:     root("./cmd/lym", "./internal/a", "./internal/b", "./internal/c", "./internal/f", "./internal/tmuxonly"),
				Guards:      map[string][]GuardTest{},
				BinaryTests: builtByEAndF,
			},
		},
		{
			name:    "a change to the cmd/lym main package over a module without the binary builder adds nothing",
			graph:   &graphWithoutLymbin,
			changed: []string{"cmd/lym/main.go"},
			want:    Targets{Modules: root("./cmd/lym"), Guards: map[string][]GuardTest{}},
		},
		{
			name:    "a change outside cmd/lym's dependencies leaves the binary-building packages out and keeps a test-less package",
			changed: []string{"internal/d/d.go"},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a rename between package directories puts both in the set",
			changed: []string{"internal/c/x.go", "internal/d/x.go"},
			want:    Targets{Modules: root("./internal/c", "./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a Markdown-only diff outside any package yields no module and every guard",
			changed: []string{"docs/overview.md"},
			guards:  guards,
			want: Targets{
				Guards: map[string][]GuardTest{
					"internal/a": {{Name: "TestGuardA", Tier: 1}},
					"internal/d": guardsD,
				},
				BinaryTests: binaryTests,
			},
		},
		{
			name:    "a guard name held by two outside packages is listed under each, once",
			changed: []string{"docs/overview.md"},
			guards:  map[string][]GuardTest{"internal/a": {{Name: "TestGuardX", Tier: 0}}, "internal/d": {{Name: "TestGuardX", Tier: 1}}},
			want:    Targets{Guards: map[string][]GuardTest{"internal/a": {{Name: "TestGuardX", Tier: 0}}, "internal/d": {{Name: "TestGuardX", Tier: 1}}}, BinaryTests: binaryTests},
		},
		{
			name:    "a non-Go file maps to its nearest enclosing package",
			changed: []string{"internal/d/testdata/x.yaml"},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "another language's file outside any package selects nothing beside a changed package",
			changed: []string{"web/app.ts", "internal/d/d.go"},
			rules:   PathRules{Foreign: endsIn(".ts")},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "another language's file under a package directory selects the package",
			changed: []string{"internal/d/testdata/app.ts"},
			rules:   PathRules{Foreign: endsIn(".ts")},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "an inert file under a package directory selects nothing",
			changed: []string{"internal/d/notes.txt"},
			rules:   PathRules{Inert: endsIn(".txt")},
			want:    Targets{Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a file outside any package that is not Markdown falls back",
			changed: []string{"contracts/recipe.yaml"},
			want:    Targets{Whole: true, Fallback: "contracts/recipe.yaml is neither a Markdown file nor under a Go package directory"},
		},
		{
			name:    "a deleted Go file whose directory is no longer a package falls back",
			changed: []string{"internal/gone/gone.go"},
			want:    Targets{Whole: true, Fallback: "internal/gone/gone.go is neither a Markdown file nor under a Go package directory"},
		},
		{
			name:    "a go.mod change falls back",
			changed: []string{"internal/a/a.go", "go.mod"},
			want:    Targets{Whole: true, Fallback: "go.mod changed"},
		},
		{
			name:    "a go.sum change falls back",
			changed: []string{"go.sum"},
			want:    Targets{Whole: true, Fallback: "go.sum changed"},
		},
		{
			name:    "a change to a nested module's package gives it and its root importer their module's targets",
			graph:   &graphWithNestedModule,
			changed: []string{"nested/p/p.go"},
			want: Targets{
				Modules:     []ModuleTargets{{Dir: ".", Packages: []string{"./internal/g"}}, {Dir: "nested", Packages: []string{"./p"}}},
				Guards:      map[string][]GuardTest{},
				BinaryTests: binaryTests,
			},
		},
		{
			name:    "a change to the root importer of a nested package gives the root alone",
			graph:   &graphWithNestedModule,
			changed: []string{"internal/g/g.go"},
			want:    Targets{Modules: root("./internal/g"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a nested module's go.sum change falls back",
			graph:   &graphWithNestedModule,
			changed: []string{"nested/go.sum"},
			want:    Targets{Whole: true, Fallback: "nested/go.sum changed"},
		},
		{
			name:    "a watched test in the set that no changed path matches is unwatched under its directory",
			changed: []string{"internal/d/d.go"},
			watched: map[string][]WatchedTest{"internal/d": {{Name: "TestW", File: "internal/d/d_test.go", Patterns: []string{"*.sql"}}}},
			want: Targets{
				Modules:     root("./internal/d"),
				Guards:      map[string][]GuardTest{},
				BinaryTests: binaryTests,
				Unwatched:   map[string][]string{"internal/d": {"TestW"}},
			},
		},
		{
			name:    "a watched test whose base-name pattern matches a changed path is not unwatched",
			changed: []string{"internal/d/d_linux.go"},
			watched: map[string][]WatchedTest{"internal/d": {{Name: "TestW", File: "internal/d/d_test.go", Patterns: []string{"*_linux.go"}}}},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "a watched test whose own file changed is not unwatched",
			changed: []string{"internal/d/d_test.go"},
			watched: map[string][]WatchedTest{"internal/d": {{Name: "TestW", File: "internal/d/d_test.go", Patterns: []string{"*.sql"}}}},
			want:    Targets{Modules: root("./internal/d"), Guards: map[string][]GuardTest{}, BinaryTests: binaryTests},
		},
		{
			name:    "an unwatched guard is dropped from the guards on either side of the set and a sibling guard stays",
			changed: []string{"internal/a/a.go"},
			guards:  guards,
			watched: map[string][]WatchedTest{
				"internal/d": {{Name: "TestGuardD2", File: "internal/d/d_test.go", Patterns: []string{"*.sql"}}},
				"internal/a": {{Name: "TestGuardA", File: "internal/a/a_test.go", Patterns: []string{"*.sql"}}},
			},
			want: Targets{
				Modules:     fromA(),
				Guards:      map[string][]GuardTest{"internal/d": {{Name: "TestGuardD", Tier: 0}}},
				BinaryTests: binaryTests,
				Unwatched:   map[string][]string{"internal/a": {"TestGuardA"}},
			},
		},
		{
			name:    "an unwatched test in a package outside the set is not listed as unwatched",
			changed: []string{"internal/a/a.go"},
			watched: map[string][]WatchedTest{"internal/d": {{Name: "TestW", File: "internal/d/d_test.go", Patterns: []string{"*.sql"}}}},
			want: Targets{
				Modules:     fromA(),
				Guards:      map[string][]GuardTest{},
				BinaryTests: binaryTests,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			graph := testGraph()
			if tt.graph != nil {
				graph = *tt.graph
			}
			if got := targetsFor(graph, tt.changed, tt.rules, nil, tt.guards, tt.watched, tt.changedOnly); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("targetsFor() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
