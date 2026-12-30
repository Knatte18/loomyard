// derive_test.go covers the derivation of a change's test files over fixture trees on disk.

package pythonimpact

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ignoreChanges leaves out which changed file selects which test, which no language decides.
var ignoreChanges = cmpopts.IgnoreFields(Scope{}, "Changes")

func TestDeriveChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// changed are the worktree-relative paths the diff lists, deleted ones included.
		changed []string
		want    Scope
	}{
		{
			name:    "ChangedModule_SelectsDirectAndTypeCheckingImporters",
			changed: []string{"app/src/shapes/circle.py"},
			want:    Scope{Files: circleTests},
		},
		{
			name:    "RelativeImportInFunction_AndTransitiveImporters",
			changed: []string{"app/src/shapes/util.py"},
			want:    Scope{Files: []string{"tests/test_area.py", "tests/test_circle.py", "tests/test_square.py"}},
		},
		{
			name:    "FromImportReachesSubmodule",
			changed: []string{"app/src/shapes/square.py"},
			want:    Scope{Files: []string{"tests/test_square.py"}},
		},
		{
			name:    "FlatLayout_ResolvesShortAndWorktreeDottedNames",
			changed: []string{"app/flat/calc.py"},
			want:    Scope{Files: []string{"flat/test_calc.py", "flat/test_dotted.py"}},
		},
		{
			name:    "TierDirPackage_SelectsTestsImportingItByNameRelativelyOrThroughAll",
			changed: []string{"app/__init__.py"},
			// test_square reaches it through a relative import in the module it imports.
			// test_solids reaches it through the submodules its package names in __all__.
			want: Scope{Files: []string{"flat/test_dotted.py", "flat/test_solids.py", "test_star.py", "tests/test_square.py"}},
		},
		{
			name:    "StarImportReachesSubmoduleOfAll",
			changed: []string{"app/src/solids/cube.py"},
			want:    Scope{Files: []string{"flat/test_solids.py"}},
		},
		{
			name:    "StarImportReachesSubmoduleAddedToAll",
			changed: []string{"app/src/solids/prism.py"},
			want:    Scope{Files: []string{"flat/test_solids.py"}},
		},
		{
			name:    "LazyImport_IsRead",
			changed: []string{"app/src/shapes/cone.py"},
			want:    Scope{Files: []string{"flat/test_lazy.py", "flat/test_lazy_from.py"}},
		},
		{
			name:    "ChangedConftest_SelectsTestsBelowIt",
			changed: []string{"app/tests/conftest.py"},
			want:    Scope{Files: conftestTests},
		},
		{
			name:    "PytestPluginsModule_SelectsTestsBelowItsConftest",
			changed: []string{"app/fixtures/db.py"},
			want:    Scope{Files: conftestTests},
		},
		{
			name:    "DeletedModule_SelectsTestsStillImportingIt",
			changed: []string{"app/src/shapes/gone.py"},
			want:    Scope{Files: []string{"tests/test_gone.py"}},
		},
		{
			name:    "ImportAfterQuoteInFormatSpec_IsRead",
			changed: []string{"app/src/shapes/label.py"},
			want:    Scope{Files: []string{"tests/test_format.py"}},
		},
		{
			name:    "ChangedTestFile_SelectsItself",
			changed: []string{"app/tests/unit/plain_test.py"},
			want:    Scope{Files: []string{"tests/unit/plain_test.py"}},
		},
		{
			name:    "NoTestReaches_NoTestFile",
			changed: []string{"app/src/shapes/lonely.py"},
			want:    Scope{NoTestFile: true},
		},
		{
			name: "ToolOutput_LeavesScopeAsItWas",
			changed: []string{
				"app/src/shapes/circle.py",
				"app/.venv/lib/test_venv.py",
				"app/env/pyvenv.cfg",
				"app/env/lib/test_env.py",
				"app/src/shapes/__pycache__/circle.cpython-312.pyc",
				"app/.pytest_cache/v/cache/lastfailed",
				"app/src/shapes/stale.pyc",
			},
			want: Scope{Files: circleTests},
		},
		{
			name:    "InertOnly_EmptyScope",
			changed: []string{"docs/readme.md"},
			want:    Scope{},
		},
		{
			name:    "NoChange_EmptyScope",
			changed: nil,
			want:    Scope{},
		},
		{
			name:    "PyprojectChange_Whole",
			changed: []string{"app/src/shapes/circle.py", "app/pyproject.toml"},
			want:    Scope{Whole: true, Fallback: "app/pyproject.toml is neither inert nor a .py file"},
		},
		{
			name:    "UvLockChange_Whole",
			changed: []string{"app/uv.lock"},
			want:    Scope{Whole: true, Fallback: "app/uv.lock is neither inert nor a .py file"},
		},
		{
			name:    "PyFileOutsideDir_Whole",
			changed: []string{"outside.py"},
			want:    Scope{Whole: true, Fallback: "outside.py lies outside app"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := plankit.Repo(t, pyTree())
			got := deriveChanges(worktree, treeDir, tt.changed, pythonRow, isMarkdown)
			if diff := cmp.Diff(tt.want, got, ignoreChanges); diff != "" {
				t.Errorf("deriveChanges(%q) mismatch (-want +got):\n%s", tt.changed, diff)
			}
		})
	}
}

func TestDeriveCards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	worktree := plankit.Repo(t, pyTree())
	tests := []struct {
		name  string
		seeds []planparser.Seed
		want  Scope
	}{
		{
			name:  "FileSeed_SelectsImporters",
			seeds: []planparser.Seed{{Ref: "app/src/shapes/circle.py#", File: "app/src/shapes/circle.py"}},
			want:  Scope{Files: circleTests},
		},
		{
			name:  "ModuleSeed_NamesTheModulesFile",
			seeds: []planparser.Seed{{Ref: "shapes.circle#Circle", Names: []string{"shapes.circle"}}},
			want:  Scope{Files: circleTests},
		},
		{
			name:  "AbsentFileSeed_SelectsTestsStillImportingIt",
			seeds: []planparser.Seed{{Ref: "app/src/shapes/gone.py", File: "app/src/shapes/gone.py"}},
			want:  Scope{Files: []string{"tests/test_gone.py"}},
		},
		{
			name:  "SeedNoTestReaches_NoTestFile",
			seeds: []planparser.Seed{{Ref: "shapes.lonely#Y", Names: []string{"shapes.lonely"}}},
			want:  Scope{NoTestFile: true},
		},
		{
			name:  "InertSeedOnly_EmptyScope",
			seeds: []planparser.Seed{{Ref: "docs/readme.md", File: "docs/readme.md"}},
			want:  Scope{},
		},
		{
			name: "NoSeed_EmptyScope",
			want: Scope{},
		},
		{
			name:  "NonPythonFileSeed_Whole",
			seeds: []planparser.Seed{{Ref: "app/pyproject.toml", File: "app/pyproject.toml"}},
			want:  Scope{Whole: true, Fallback: "app/pyproject.toml is neither inert nor a .py file"},
		},
		{
			name:  "FileSeedOutsideDir_Whole",
			seeds: []planparser.Seed{{Ref: "outside.py", File: "outside.py"}},
			want:  Scope{Whole: true, Fallback: "outside.py lies outside app"},
		},
		{
			name:  "ModuleNoFileSpells_Whole",
			seeds: []planparser.Seed{{Ref: "shapes.missing#", Names: []string{"shapes.missing"}}},
			want:  Scope{Whole: true, Fallback: "module shapes.missing names no .py file under app"},
		},
		{
			name:  "SeedNamingNothing_Whole",
			seeds: []planparser.Seed{{Ref: "app/src/"}},
			want:  Scope{Whole: true, Fallback: "app/src/ names neither a file nor a module"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := deriveCards(context.Background(), worktree, treeDir, tt.seeds, noneTracked, pythonRow, isMarkdown)
			if err != nil {
				t.Fatalf("deriveCards(%+v) error = %v; want nil", tt.seeds, err)
			}
			if diff := cmp.Diff(tt.want, got, ignoreChanges); diff != "" {
				t.Errorf("deriveCards(%+v) mismatch (-want +got):\n%s", tt.seeds, diff)
			}
		})
	}
}
