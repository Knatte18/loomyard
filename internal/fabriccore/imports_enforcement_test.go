// imports_enforcement_test.go enforces that fabric's three packages import nothing above fabric.
// It covers their test files and the closure of their production imports.

package fabriccore

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	enginePackage   = "internal/fabricengine"
	hubforgePackage = "internal/hubforge"
	kitPrefix       = "internal/testkit/"
)

// fabricPackages are the packages the import rule binds.
var fabricPackages = []string{enginePackage, "internal/fabriccore", "internal/fabriclayout"}

// cutModules are the modules above fabric that fabric reaches through seams alone.
var cutModules = []string{"internal/shedengine", "internal/shedrun", "internal/stencilstore", "internal/vscode"}

// aboveFabric returns the packages above fabric:
// every module of cut, and every package outside fabric whose import closure holds the engine or a module of cut.
func aboveFabric(graph map[string][]string, fabric, cut []string) map[string]bool {
	above := map[string]bool{}
	for _, module := range cut {
		above[module] = true
	}
	for pkg := range graph {
		if slices.Contains(fabric, pkg) {
			continue
		}
		closure := scankit.Closure(graph, pkg)
		if closure[enginePackage] || slices.ContainsFunc(cut, func(module string) bool { return closure[module] }) {
			above[pkg] = true
		}
	}
	return above
}

// barredTestImports returns a `file: import` line, sorted by file, for each test import fabric's tests may not hold.
// Such an import is above fabric and is neither hubforge nor a kit whose only imports above fabric are hubforge.
func barredTestImports(graph map[string][]string, imports map[string][]string, above map[string]bool) []string {
	aboveBesidesHubforge := func(pkg string) bool { return above[pkg] && pkg != hubforgePackage }
	var barred []string
	for _, file := range slices.Sorted(maps.Keys(imports)) {
		for _, imported := range imports[file] {
			admittedKit := strings.HasPrefix(imported, kitPrefix) && !slices.ContainsFunc(graph[imported], aboveBesidesHubforge)
			if aboveBesidesHubforge(imported) && !admittedKit {
				barred = append(barred, file+": "+imported)
			}
		}
	}
	return barred
}

// importPath returns a shortest chain of imports from one package to another, both included, or nil when there is none.
func importPath(graph map[string][]string, from, to string) []string {
	importer := map[string]string{from: ""}
	queue := []string{from}
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		if pkg == to {
			var chain []string
			for step := to; step != ""; step = importer[step] {
				chain = append(chain, step)
			}
			slices.Reverse(chain)
			return chain
		}
		for _, imported := range graph[pkg] {
			if _, seen := importer[imported]; !seen {
				importer[imported] = pkg
				queue = append(queue, imported)
			}
		}
	}
	return nil
}

// requireProductionImports fails the test when graph holds no import of a fabric package, as a broken walk would.
func requireProductionImports(t *testing.T, graph map[string][]string) {
	t.Helper()
	count := 0
	for _, pkg := range fabricPackages {
		count += len(graph[pkg])
	}
	scankit.RequireFloor(t, count, 1, "production imports of fabric's packages")
}

func TestAboveFabric(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	graph := map[string][]string{
		"internal/fabricengine":     {"internal/fabriclayout", "internal/lymcwd"},
		"internal/fabriccore":       {"internal/fabriclayout"},
		"internal/fabriclayout":     nil,
		"internal/lymcwd":           nil,
		"internal/fabriccli":        {"internal/fabricengine"},
		"internal/boardengine":      {"internal/fabricengine"},
		"internal/helper":           {"internal/shedrun"},
		"internal/indirect":         {"internal/helper"},
		"internal/hubforge":         {"internal/fabriccli"},
		"internal/testkit/pairkit":  {"internal/hubforge", "internal/lymcwd"},
		"internal/testkit/boardkit": {"internal/boardengine", "internal/hubforge"},
	}
	above := aboveFabric(graph, fabricPackages, cutModules)

	t.Run("Above", func(t *testing.T) {
		t.Parallel()
		want := map[string]bool{
			"internal/shedengine":       true,
			"internal/shedrun":          true,
			"internal/stencilstore":     true,
			"internal/vscode":           true,
			"internal/fabriccli":        true,
			"internal/boardengine":      true,
			"internal/helper":           true,
			"internal/indirect":         true,
			"internal/hubforge":         true,
			"internal/testkit/pairkit":  true,
			"internal/testkit/boardkit": true,
		}
		if !reflect.DeepEqual(above, want) {
			t.Errorf("aboveFabric() = %v; want %v", above, want)
		}
	})

	t.Run("BarredTestImports", func(t *testing.T) {
		t.Parallel()
		imports := map[string][]string{
			"b_test.go": {"internal/boardengine", "internal/shedrun"},
			"a_test.go": {"internal/hubforge", "internal/testkit/pairkit", "internal/testkit/boardkit", "internal/lymcwd", "internal/fabricengine"},
		}
		want := []string{
			"a_test.go: internal/testkit/boardkit",
			"b_test.go: internal/boardengine",
			"b_test.go: internal/shedrun",
		}
		if got := barredTestImports(graph, imports, above); !reflect.DeepEqual(got, want) {
			t.Errorf("barredTestImports() = %v; want %v", got, want)
		}
	})

	t.Run("ImportPath", func(t *testing.T) {
		t.Parallel()
		reaching := map[string][]string{
			"internal/fabricengine": {"internal/fabriclayout", "internal/helper"},
			"internal/helper":       {"internal/shedrun"},
		}
		want := []string{"internal/fabricengine", "internal/helper", "internal/shedrun"}
		if got := importPath(reaching, "internal/fabricengine", "internal/shedrun"); !reflect.DeepEqual(got, want) {
			t.Errorf("importPath() = %v; want %v", got, want)
		}
		if got := importPath(reaching, "internal/helper", "internal/fabriclayout"); got != nil {
			t.Errorf("importPath() to an unreached package = %v; want nil", got)
		}
	})
}

//lym:guard
func TestFabricTests_ImportNothingAboveFabric(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	graph := scankit.ImportGraph(t)
	requireProductionImports(t, graph)
	above := aboveFabric(graph, fabricPackages, cutModules)
	for _, pkg := range fabricPackages {
		imports := scankit.TestFileImports(t, pkg)
		scankit.RequireFloor(t, len(imports), 1, "test files of "+pkg)
		for _, barred := range barredTestImports(graph, imports, above) {
			t.Errorf("%s is above fabric -- rewrite the test over fabric's own options, snapshot or git state, or move it to the package of the module it pins", barred)
		}
	}
}

//lym:guard
func TestFabricProduction_ImportsNothingAboveFabric(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	graph := scankit.ImportGraph(t)
	requireProductionImports(t, graph)
	above := aboveFabric(graph, fabricPackages, cutModules)
	for _, pkg := range slices.Sorted(maps.Keys(scankit.Closure(graph, fabricPackages...))) {
		if !above[pkg] {
			continue
		}
		reason := "is a cut module"
		if !slices.Contains(cutModules, pkg) {
			closure := scankit.Closure(graph, pkg)
			reached := slices.DeleteFunc(slices.Clone(cutModules), func(module string) bool { return !closure[module] })
			reason = "imports the cut modules " + strings.Join(reached, ", ")
		}
		var chain []string
		for _, root := range fabricPackages {
			if chain = importPath(graph, root, pkg); chain != nil {
				break
			}
		}
		t.Errorf("%s is above fabric and %s, reached through %s -- supply what fabric needs of it through a seam in fabric's own vocabulary", pkg, reason, strings.Join(chain, " -> "))
	}
}
