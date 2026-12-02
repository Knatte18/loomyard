// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new rule test goes to internal/fabriccore instead of building repositories here.

package fabricengine_test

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

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
// A rule is tested as a table row in internal/fabriccore, which builds no repository,
// so a new engine test of a rule raises the count and fails the cap.
const builderCallCap = 1975

// builderPackages are the import paths whose exported functions build or drive real repositories.
var builderPackages = []string{
	"github.com/Knatte18/loomyard/internal/hubforge",
	"github.com/Knatte18/loomyard/internal/gitkit",
}

// nonBuilderFunction is the one builder-package function that only sets the process's git environment.
const nonBuilderFunction = "HermeticGitEnv"

// builderCalls returns how many calls src, a Go file named filename, makes to functions of the packages builders imports.
func builderCalls(filename string, src []byte, builders []string) (int, error) {
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, err
	}
	localNames := map[string]bool{}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !slices.Contains(builders, importPath) {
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
		if pkg, ok := selector.X.(*ast.Ident); ok && localNames[pkg.Name] && selector.Sel.Name != nonBuilderFunction {
			count++
		}
		return true
	})
	return count, nil
}

func TestBuilderCalls(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	builders := []string{"example.com/repos", "example.com/fixtures"}
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"NoBuilderImport", `package p
import "example.com/other"
func f() { other.Build(); other.Build() }`, 0},
		{"CountsEachBuilderPackage", `package p
import (
	"example.com/fixtures"
	"example.com/repos"
)
func f() { repos.Copy(fixtures.Read()); fixtures.Run() }`, 3},
		{"SkipsTheEnvironmentSetup", `package p
import "example.com/fixtures"
func f() { fixtures.HermeticGitEnv(); fixtures.Run() }`, 1},
		{"FollowsAnImportAlias", `package p
import forge "example.com/repos"
func f() { forge.Copy(); repos.Copy() }`, 1},
		{"SkipsAReferenceThatIsNoCall", `package p
import "example.com/fixtures"
var run = fixtures.Run`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := builderCalls(tt.name+".go", []byte(tt.src), builders)
			if err != nil {
				t.Fatalf("builderCalls() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("builderCalls() = %d; want %d", got, tt.want)
			}
		})
	}
}

func TestEngineTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type fileCount struct {
		file  string
		calls int
	}
	var counts []fileCount
	total := 0
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/fabricengine"}, Filter: scankit.Test, Shallow: true}, func(f *scankit.File) {
		calls, err := builderCalls(f.Rel, f.Data, builderPackages)
		if err != nil {
			t.Errorf("parse %s: %v", f.Rel, err)
			return
		}
		counts = append(counts, fileCount{f.Rel, calls})
		total += calls
	})
	scankit.RequireFloor(t, scanned, 1, "test files of internal/fabricengine")
	scankit.RequireFloor(t, total, 1, "fixture builder calls in internal/fabricengine's tests")
	if total <= builderCallCap {
		return
	}
	slices.SortFunc(counts, func(a, b fileCount) int { return cmp.Compare(b.calls, a.calls) })
	var heaviest []string
	for _, count := range counts[:min(len(counts), 5)] {
		heaviest = append(heaviest, fmt.Sprintf("%s (%d)", count.file, count.calls))
	}
	t.Errorf("internal/fabricengine's tests make %d fixture builder calls, over the cap of %d; heaviest files: %s -- "+
		"test a rule as a table row in internal/fabriccore, or extend the engine's existing test of the action kind or flow shape",
		total, builderCallCap, strings.Join(heaviest, ", "))
}
