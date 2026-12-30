// scopekind_integration_test.go derives the scope of hubs that hold a tier of every shipped row.
// Each shipped row is in turn the language of tier0, and the only language of a hub whose tiers count every row's tests.
// It is a Tier 1 test: it makes git repositories and spawns git and go.

package gatecli

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// languageChange is one changed file of a repository that holds code of every language.
type languageChange struct {
	path string
	// owner names the row the file is source of; empty for a file of no row.
	owner string
	// input names the row whose tiers declare the file as a further input; empty for none.
	input string
	inert bool
	// read means a test may read the file although the hub's patterns call it inert.
	read bool
	// named means it is read only where the hub has a language whose code names it.
	named bool
}

// changesOfEveryLanguage returns an inert file, files that a test may read all the same and a file of no row.
// It also returns two source files of every row that names some.
// The second of the two is a further input of the tiers of another row.
func changesOfEveryLanguage() []languageChange {
	rows := slices.DeleteFunc(langtable.Shipped().Rows(), func(row langtable.Row) bool { return len(row.Files.SourceExtensions) == 0 })
	changes := []languageChange{
		{path: "area/note.md", inert: true}, {path: "area/schema.sql"},
		{path: "lib/tests/table.md", read: true}, {path: "lib/shown.md", read: true, named: true},
		{path: "spec/tests/table.md", read: true},
	}
	for i, row := range rows {
		file, reader := "/code"+row.Files.SourceExtensions[0], rows[(i+1)%len(rows)].Name
		changes = append(changes,
			languageChange{path: "area/" + row.Name + file, owner: row.Name},
			languageChange{path: "inputs/" + reader + file, owner: row.Name, input: reader})
	}
	return changes
}

// filesNamingAText returns lib/shown.md and one source file of every row that names some, each naming that text.
func filesNamingAText() map[string]string {
	files := map[string]string{"lib/shown.md": "shown\n"}
	for _, row := range langtable.Shipped().Rows() {
		if len(row.Files.SourceExtensions) > 0 {
			files["lib/names"+row.Files.SourceExtensions[0]] = "read(\"./shown.md\")\n"
		}
	}
	files["lib/names.go"] = "package lib\n\nimport _ \"embed\"\n\n//go:embed *.md\nvar shown string\n"
	// One names the text from the root of the worktree, as a test run from there reads it.
	files["lib/names.py"] = "read(\"lib/shown.md\")\n"
	return files
}

func TestComputeScope_JudgesAChangePerLanguageInAHubOfEveryRow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	var checks sync.WaitGroup
	defer checks.Wait()
	checks.Go(func() { checkTiersInFolders(t) })
	checks.Go(func() { checkSharesOfAllTargets(t) })
	for _, change := range changesOfEveryLanguage() {
		root := plankit.Repo(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "lib/lib.go": "package lib\n"})
		plankit.WriteTree(t, root, filesNamingAText())
		gitkit.Git(t, root, "init", "-q")
		gitkit.Git(t, root, "add", "-A")
		gitkit.Git(t, root, "commit", "-q", "-m", "seed the module")
		base := gitkit.RevParse(t, root, "HEAD")
		plankit.WriteTree(t, root, map[string]string{change.path: "package code\n"})
		checks.Go(func() {
			for _, hub := range langtable.Shipped().Names() {
				listed, others := hubBesideEveryRow(hub)
				checkChangePerLanguage(t, hub, listed, others, root, base, change)
				alone, counting := hubCountingEveryRow(hub)
				checkChangePerLanguage(t, hub, alone, counting, root, base, change)
			}
		})
	}
}

// checkTiersInFolders checks which tiers a change runs in a hub whose tiers each run in a folder of the worktree.
// It checks the tiers a call that names none adds to tier0 too.
// It may run on any goroutine of the test.
func checkTiersInFolders(t *testing.T) {
	t.Helper()
	cfg := gateslot.Config{Languages: langtable.Shipped(), LanguageEntries: map[string]gateslot.LanguageEntry{}, Tiers: map[string]gateslot.Tier{}}
	for number, at := range []struct{ language, dir string }{
		{"go", "go/api"}, {"dotnet", "cs"}, {"python", "py"}, {"python", "py"}, {"dotnet", "mixed"}, {"python", "mixed"},
		{"dotnet", "app"}, {"python", "ws/a"}, {"python", "ws/b"}, {"python", "pkg/a"}, {"python", "pkg/b"},
	} {
		row, _ := cfg.Languages.Lookup(at.language)
		tier := tierOfRow(row)
		tier.Scoper, tier.Dir, tier.SharedBuild = at.language, at.dir, false
		cfg.Tiers[tierName(number)] = tier
		cfg.LanguageEntries[at.language] = gateslot.LanguageEntry{}
	}
	root := plankit.Repo(t, map[string]string{
		"go/api/go.mod":          "module example.com/api\n\ngo 1.21\n",
		"go/api/api.go":          "package api\n",
		"py/test_shape.py":       "TABLE = ROOT / \"cs\" / \"table.json\"\n",
		"app/App.csproj":         "<ProjectReference Include=\"..\\cs\\Cs.csproj\" />\n",
		"app/InputTests.cs":      "class InputTests { string input = Path.Combine(\"..\", \"py\", \"in\", name); }\n",
		"cs/Cs.csproj":           "<Project />\n",
		"mixed/Mixed.csproj":     "<Project />\n",
		"ws/pyproject.toml":      "[tool.uv.workspace]\nmembers = [\"*\"]\n",
		"ws/a/test_a.py":         "import b\n",
		"mixed/test_lengths.py":  "for i in range(2): pass\n",
		"mixed/LengthTests.cs":   "class LengthTests { int[] all = numbers[1..]; }\n",
		"mixed/Directory.md":     "see ../cs\n",
		"cs/ShapeTests/Tests.cs": "class ShapeTests { }\n",
		"pkg/__init__.py":        "",
		"pkg/a/test_a.py":        "from ..b import thing\n",
		"pkg/b/thing.py":         "thing = 1\n",
	})
	// The python tier in py declares a file of the cs folder that nothing in py names.
	declaring := cfg.Tiers[tierName(2)]
	declaring.InputPaths = []string{"cs/limits.json", "cs/tests/*.md"}
	cfg.Tiers[tierName(2)] = declaring
	gitkit.Git(t, root, "init", "-q")
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "seed the folders")
	cfg.InertPaths = []string{"*.md"}
	all := cfg.TierNumbers()
	for _, tt := range []struct {
		change string
		// ran are the tiers the change gives something to run, and added those a call that names no tier adds.
		ran, added []int
	}{
		{"mixed/Length.cs", []int{4}, []int{4}},
		{"mixed/lengths.py", []int{5}, []int{5}},
		{"mixed/data/metres.json", []int{4, 5}, []int{4, 5}},
		{"mixed/Mixed.props", []int{4, 5}, []int{4, 5}},
		{"go/api/new.go", []int{0}, nil},
		{"cs/Shape.cs", []int{1, 6}, []int{1, 6}},
		{"cs/table.json", []int{1, 2, 3, 6}, []int{1, 2, 6}},
		{"py/shape.py", []int{2, 3}, []int{2}},
		{"py/in/one.json", []int{2, 3, 6}, []int{2, 6}},
		{"ws/b/b.py", []int{7, 8}, []int{7, 8}},
		{"pkg/b/b.py", []int{9, 10}, []int{9, 10}},
		{"cs/limits.json", []int{1, 2, 6}, []int{1, 2, 6}},
		{"cs/tests/limits.md", []int{1, 2, 6}, []int{1, 2, 6}},
		{"shared/Common.cs", []int{1, 4, 6}, []int{1, 4, 6}},
		{"shared/__pycache__/common.py", nil, []int{2, 5, 7, 8, 9, 10}},
		{"schema.json", all, nil},
	} {
		plankit.WriteTree(t, root, map[string]string{tt.change: "class Changed { }\n"})
		var stderr bytes.Buffer
		sc, err := computeScope(t.Context(), cfg, nil, root, testRequest{tiers: all, base: "HEAD", stderr: &stderr}, nil)
		if err != nil {
			t.Errorf("computeScope(%s) error = %v; want nil", tt.change, err)
			return
		}
		var ran []int
		for _, number := range all {
			if share := sc.forTier(number); share.whole || share.noTests || len(share.modules) > 0 {
				ran = append(ran, number)
			}
		}
		if !slices.Equal(ran, tt.ran) {
			t.Errorf("a change of %s gives tiers %v something to run; want %v; stderr %s", tt.change, ran, tt.ran, stderr.String())
		}
		if added := touchedTiers(cfg, root, []string{tt.change}); !slices.Equal(added, tt.added) {
			t.Errorf("touchedTiers(%s) = %v; want %v", tt.change, added, tt.added)
		}
		gitkit.Git(t, root, "clean", "-fdq")
	}
}

// checkSharesOfAllTargets checks what a change gives the tiers of a hub:
// python and typescript tiers of one folder that differ in their all_targets, and a dotnet tier with a test filter.
// It may run on any goroutine of the test.
func checkSharesOfAllTargets(t *testing.T) {
	t.Helper()
	cfg := gateslot.Config{Languages: langtable.Shipped(), LanguageEntries: map[string]gateslot.LanguageEntry{}, Tiers: map[string]gateslot.Tier{}}
	for number, of := range []struct{ language, allTargets string }{
		{"python", "tests/unit"}, {"python", "tests/integration tests/many"}, {"python", "docs"}, {"typescript", "SRC"}, {"dotnet", "all"},
	} {
		row, _ := cfg.Languages.Lookup(of.language)
		tier := tierOfRow(row)
		tier.Scoper, tier.AllTargets = of.language, of.allTargets
		cfg.Tiers[tierName(number)] = tier
		cfg.LanguageEntries[of.language] = gateslot.LanguageEntry{}
	}
	dotnet := cfg.Tiers[tierName(4)]
	dotnet.Dir, dotnet.Command, dotnet.Filter = "cs", "run {targets} {filter} {args}", "TestCategory!=Slow"
	cfg.Tiers[tierName(4)] = dotnet
	files := map[string]string{
		"cs/Lib/Lib.csproj":                 "<Project />",
		"cs/Lib/Circle.cs":                  "namespace Lib; public class Circle { }",
		"cs/Lib/Square.cs":                  "namespace Lib; public class Square { }",
		"cs/Lib/Unused.cs":                  "namespace Lib; public class Unused { }",
		"cs/Lib.Tests/Lib.Tests.csproj":     "<Project />",
		"cs/Lib.Tests/CircleTests.cs":       "[TestFixture] class CircleTests { [Test] public void M() { new Circle(); } }",
		"cs/Lib.Tests/SquareTests.cs":       "[TestFixture] class SquareTests { [Test, Category(\"Slow\")] public void M() { new Square(); } }",
		"app/__init__.py":                   "",
		"app/db.py":                         "",
		"app/core.py":                       "",
		"tests/unit/test_db.py":             "from app import db\n",
		"tests/integration/test_live_db.py": "from app import db\n",
		"scripts/test_connection.py":        "from app import db\n",
		"src/halve.ts":                      "",
		"src/idle.ts":                       "",
		"src/halve.test.ts":                 "import { halve } from \"./halve\";\n",
		"e2e/halve.spec.ts":                 "import { halve } from \"../src/halve\";\n",
	}
	// Linux starts no process with an argument of 128 KiB, and the paths of these files are longer together.
	for i := range 400 {
		files[fmt.Sprintf("tests/many/%s/test_%s_%d.py", strings.Repeat("d", 200), strings.Repeat("f", 180), i)] = "from app import core\n"
	}
	root := plankit.Repo(t, files)
	gitkit.Git(t, root, "init", "-q")
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "seed the tests")
	all := cfg.TierNumbers()
	for _, tt := range []struct {
		changes []string
		// want is what each tier runs: its targets, whole, no test for the files named or nothing.
		// Targets are followed by the files the tier runs no test for.
		want []string
	}{
		{[]string{"app/db.py"}, []string{"tests/unit/test_db.py", "tests/integration/test_live_db.py", "no test for app/db.py", "nothing", "nothing"}},
		{[]string{"app/core.py"}, []string{"no test for app/core.py", "whole", "no test for app/core.py", "nothing", "nothing"}},
		{[]string{"src/halve.ts"}, []string{"nothing", "nothing", "nothing", "src/halve.test.ts", "nothing"}},
		{[]string{"src/idle.ts"}, []string{"nothing", "nothing", "nothing", "no test for src/idle.ts", "nothing"}},
		{[]string{"cs/Lib/Unused.cs"}, []string{"nothing", "nothing", "nothing", "nothing", "no test for cs/Lib/Unused.cs"}},
		{[]string{"cs/Lib/Circle.cs", "cs/Lib/Square.cs"}, []string{"nothing", "nothing", "nothing", "nothing", "Lib.Tests/Lib.Tests.csproj, no test for cs/Lib/Square.cs"}},
	} {
		for _, change := range tt.changes {
			content := "changed = 1\n"
			if name, isCSharp := strings.CutSuffix(path.Base(change), ".cs"); isCSharp {
				content = "namespace Lib; public class " + name + " { int Changed; }\n"
			}
			plankit.WriteTree(t, root, map[string]string{change: content})
		}
		sc, err := computeScope(t.Context(), cfg, nil, root, testRequest{tiers: all, base: "HEAD"}, nil)
		if err != nil {
			t.Errorf("computeScope(%s) error = %v; want nil", tt.changes, err)
			return
		}
		for i, number := range all {
			share, got := sc.forTier(number), "nothing"
			switch {
			case share.whole:
				got = "whole"
			case share.noTests:
				got = "no test for " + strings.Join(share.unselected, " ")
			case len(share.modules) > 0:
				got = renderTargetList(share.modules[0].targets, " ", "targets")
				if len(share.unselected) > 0 {
					got += ", no test for " + strings.Join(share.unselected, " ")
				}
			}
			if got != tt.want[i] {
				t.Errorf("a change of %s gives %s with all_targets %q %s to run; want %s",
					tt.changes, tierName(number), cfg.Tiers[tierName(number)].AllTargets, got, tt.want[i])
			}
		}
		gitkit.Git(t, root, "checkout", "-q", "--", ".")
	}
}

// checkChangePerLanguage checks the shares change gives tier0, of the row named hub, and the tiers others of cfg.
// The worktree at root holds the change since base.
// It may run on any goroutine of the test.
func checkChangePerLanguage(t *testing.T, hub string, cfg gateslot.Config, others []int, root, base string, change languageChange) {
	t.Helper()
	cfg.InertPaths = []string{"*.md"}
	for key, tier := range cfg.Tiers {
		tier.InputPaths = []string{"inputs/" + cfg.LanguageOf(tier).Name + "/*"}
		cfg.Tiers[key] = tier
	}
	var stderr bytes.Buffer
	request := testRequest{tiers: append([]int{0}, others...), base: base, stderr: &stderr}
	sc, err := computeScope(t.Context(), cfg, nil, root, request, nil)
	if err != nil {
		t.Errorf("computeScope(a %s hub, %s) error = %v; want nil", hub, change.path, err)
		return
	}
	if change.named && !slices.ContainsFunc(cfg.HubLanguageRows(), func(row langtable.Row) bool { return len(row.Files.SourceExtensions) > 0 }) {
		change.inert, change.read = true, false
	}
	if got := allInertSince(t.Context(), cfg, root, base); got != change.inert {
		t.Errorf("allInertSince(a %s hub, %s) = %t; want %t", hub, change.path, got, change.inert)
	}
	for _, number := range request.tiers {
		tier, share := cfg.Tiers[tierName(number)], sc.forTier(number)
		row, miscounted := cfg.LanguageOf(tier), cfg.CountsAnotherLanguage(tier)
		runsNothing := !share.whole && len(share.modules) == 0
		switch {
		case change.inert:
			if !runsNothing {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want nothing to run for an inert file", hub, tierName(number), row.Name, share, change.path)
			}
		case change.read:
			if runsNothing {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want it to run for a file a test may read", hub, tierName(number), row.Name, share, change.path)
			}
		case miscounted, change.owner == "", change.input == row.Name, len(row.Files.SourceExtensions) == 0:
			if !share.whole {
				t.Errorf("a %s hub's %s of the %s row with counter %s gets %+v for %s; want it whole", hub, tierName(number), row.Name, tier.Counter, share, change.path)
			}
		case !slices.Contains(cfg.HubLanguages(), change.owner):
			// Each row places a file of a language the hub does not list by its own rules.
		case change.owner != row.Name:
			if !runsNothing {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want nothing to run for a %s file", hub, tierName(number), row.Name, share, change.path, change.owner)
			}
		default:
			if runsNothing && !share.noTests {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want its own file to select tests or say it selected none", hub, tierName(number), row.Name, share, change.path)
			}
		}
		if line := tierName(number) + " takes no targets of the " + hub + " row"; strings.Contains(stderr.String(), line) != miscounted {
			t.Errorf("a %s hub's stderr = %q; want it to hold %q: %t", hub, stderr.String(), line, miscounted)
		}
	}
}
