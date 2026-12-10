// buildercalls.go counts a package's test-file call sites into the repository fixture builders.
// It fails a test when they pass the package's cap.

package scankit

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fixtureBuilderPackages are the import paths whose exported functions build or drive real repositories.
var fixtureBuilderPackages = []string{
	"github.com/Knatte18/loomyard/internal/hubforge",
	"github.com/Knatte18/loomyard/internal/gitkit",
}

// fixtureBuilderExempt names the builder-package functions that only set the process's git environment.
var fixtureBuilderExempt = []string{"HermeticGitEnv"}

// callSites returns how many calls src, a Go file named filename, makes to functions of the packages importPaths names.
// A call of a function exempt names is left out.
// It counts call sites in the source, so a loop over one site counts once.
func callSites(filename string, src []byte, importPaths, exempt []string) (int, error) {
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, err
	}
	localNames := map[string]bool{}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !slices.Contains(importPaths, importPath) {
			continue
		}
		name := importPath[strings.LastIndex(importPath, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		localNames[name] = true
	}
	count := 0
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := selector.X.(*ast.Ident); ok && localNames[pkg.Name] && !slices.Contains(exempt, selector.Sel.Name) {
			count++
		}
		return true
	})
	return count, nil
}

// RequireFixtureBuilderCap fails t when the test files directly inside dir hold too many builder call sites.
// dir is module-relative, and a builder call site is a call into internal/hubforge or internal/gitkit;
// the test files fail when they hold more such sites together than limit.
// A call of gitkit.HermeticGitEnv, which only sets the process's git environment, is left out.
// It counts call sites, not calls at run time, so a loop over one site and a helper many tests call each count once.
// The failure names the count, the cap and the heaviest files, followed by advice.
func RequireFixtureBuilderCap(t testing.TB, dir string, limit int, advice string) {
	t.Helper()
	type fileCount struct {
		file  string
		calls int
	}
	var counts []fileCount
	total := 0
	scanned := Walk(t, Options{Roots: []string{dir}, Filter: Test, Shallow: true}, func(f *File) {
		calls, err := callSites(f.Rel, f.Data, fixtureBuilderPackages, fixtureBuilderExempt)
		if err != nil {
			t.Errorf("parse %s: %v", f.Rel, err)
			return
		}
		counts = append(counts, fileCount{f.Rel, calls})
		total += calls
	})
	RequireFloor(t, scanned, 1, "test files of "+dir)
	RequireFloor(t, total, 1, "fixture builder calls in "+dir+"'s tests")
	if total <= limit {
		return
	}
	slices.SortFunc(counts, func(a, b fileCount) int { return cmp.Compare(b.calls, a.calls) })
	var heaviest []string
	for _, count := range counts[:min(len(counts), 5)] {
		heaviest = append(heaviest, fmt.Sprintf("%s (%d)", count.file, count.calls))
	}
	t.Errorf("%s's tests make %d fixture builder calls, over the cap of %d; heaviest files: %s -- %s",
		dir, total, limit, strings.Join(heaviest, ", "), advice)
}
