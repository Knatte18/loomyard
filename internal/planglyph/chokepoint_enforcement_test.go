// chokepoint_enforcement_test.go pins this package's (*quarry.Repo).Resolve calls to resolveTargets (repo.go)
// and its quarry.Name calls to nameDeclarations (handle.go), which own the length guards on these batched calls:
// a call anywhere else would bypass its guard.

package planglyph

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// planglyphScanMinFiles is the plausible floor for how many production .go files internal/planglyph holds;
// below it a scan has read the wrong directory.
const planglyphScanMinFiles = 5

// chokepointGuardedFuncs names the one function each pinned selector must be called from.
var chokepointGuardedFuncs = map[string]string{
	"Resolve": "resolveTargets",
	"Name":    "nameDeclarations",
}

// chokepointCallSitesIn returns a "<sel>: <enclosing func>" pair for each call in astFile's top-level function
// and method bodies whose selector matches a key of chokepointGuardedFuncs.
//
// Resolve matches on any receiver: a second Resolve call through a different variable or receiver expression
// would bypass the length guard just the same, so matching only a specific receiver type would miss it.
// Name matches only as quarry.Name, since Name is a package-level function, not a method,
// and its selector names the package unambiguously.
func chokepointCallSitesIn(astFile *ast.File) []string {
	var hits []string
	for _, decl := range astFile.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		enclosing := fn.Name.Name

		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}

			switch sel.Sel.Name {
			case "Resolve":
				hits = append(hits, "Resolve: "+enclosing)
			case "Name":
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "quarry" {
					hits = append(hits, "Name: "+enclosing)
				}
			}
			return true
		})
	}
	return hits
}

func TestChokepointCallSites_PinnedToTheirGuardedFunctions(t *testing.T) {
	// The test spawns no process, so it carries no build tag.
	tiergate.Require(t, 0)
	var failures []string

	// _test.go files are skipped: the invariant is about production wiring, not test helpers.
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/planglyph"}}, func(f *scankit.File) {
		for _, hit := range chokepointCallSitesIn(f.AST(t, 0)) {
			parts := strings.SplitN(hit, ": ", 2)
			sel, enclosing := parts[0], parts[1]
			if enclosing != chokepointGuardedFuncs[sel] {
				failures = append(failures, f.Rel+": "+hit)
			}
		}
	})
	scankit.RequireFloor(t, scanned, planglyphScanMinFiles, "planglyph chokepoint scan")

	if len(failures) > 0 {
		t.Errorf("planglyph chokepoint invariant violated: %v -- route a new resolve call through "+
			"resolveTargets and a new naming call through nameDeclarations, or move the coverage "+
			"guard with the call -- never add an unguarded batched quarry boundary", failures)
	}
}

//testtiming:keep a guard self-check: pins that the matcher catches a seeded out-of-place call for each pinned selector, which no covering test asserts
func TestChokepointCallSitesIn_SeededSelfTest(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func notResolveTargets(x *fakeRepo) {
	x.Resolve(nil)
}

func notNameDeclarations() {
	quarry.Name(nil)
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	got := chokepointCallSitesIn(astFile)
	want := map[string]bool{
		"Resolve: notResolveTargets": true,
		"Name: notNameDeclarations":  true,
	}
	if len(got) != len(want) {
		t.Fatalf("chokepointCallSitesIn(seeded fixture) = %v; want %d hit(s) matching %v", got, len(want), want)
	}
	for _, hit := range got {
		if !want[hit] {
			t.Errorf("chokepointCallSitesIn(seeded fixture) produced unexpected hit %q", hit)
		}
	}
}
