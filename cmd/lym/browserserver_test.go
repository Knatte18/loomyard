// browserserver_test.go guards that no production package but internal/hubview starts an HTTP server.

package main

import (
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

// browserServerDir is the one package directory that may start an HTTP server.
const browserServerDir = "internal/hubview/"

// netHTTPPath is the import path whose server constructors the scan looks for.
const netHTTPPath = "net/http"

// netHTTPServerNames are the names of `net/http` that make or run a server.
var netHTTPServerNames = []string{"Server", "Serve", "ServeTLS", "ListenAndServe", "ListenAndServeTLS"}

// netHTTPServerUses reports each use of a server name of the `net/http` import in file, as "line N: http.Name".
// It follows the import under whatever name the file gives it, and finds nothing in a file that does not import it.
func netHTTPServerUses(fset *token.FileSet, file *ast.File) []string {
	var local string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != netHTTPPath {
			continue
		}
		local = "http"
		if spec.Name != nil {
			local = spec.Name.Name
		}
	}
	if local == "" || local == "_" || local == "." {
		return nil
	}
	var uses []string
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if !ok || receiver.Name != local || !slices.Contains(netHTTPServerNames, selector.Sel.Name) {
			return true
		}
		uses = append(uses, fmt.Sprintf("line %d: %s.%s", fset.Position(selector.Pos()).Line, local, selector.Sel.Name))
		return true
	})
	return uses
}

// TestBrowserServer_OnlyTheHubViewStartsOne walks the production Go files under the source roots and tools.
// A use of a `net/http` server name outside internal/hubview fails and names the file and the line.
// A use inside it must exist, so a scan that stops seeing servers fails too.
//
//lym:guard
//lym:only darn-guards finalize
func TestBrowserServer_OnlyTheHubViewStartsOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			source string
			want   []string
		}{
			{"ServerLiteral", "package p\nimport \"net/http\"\nvar s = &http.Server{}\n", []string{"line 3: http.Server"}},
			{"CallUnderAlias", "package p\nimport nh \"net/http\"\nfunc f() { nh.ListenAndServe(\":0\", nil) }\n", []string{"line 3: nh.ListenAndServe"}},
			{"ClientCall", "package p\nimport \"net/http\"\nfunc f() { http.Get(\"x\") }\n", nil},
			{"ServeOnAnotherType", "package p\nimport \"net/http\"\nvar _ = http.StatusOK\nfunc f(m mux) { m.Serve() }\n", nil},
			{"NoImport", "package p\nvar s = http.Server{}\n", nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, "planted.go", tt.source, 0)
				if err != nil {
					t.Fatalf("parse planted source: %v", err)
				}
				got := netHTTPServerUses(fset, file)
				if !slices.Equal(got, tt.want) {
					t.Errorf("netHTTPServerUses(%s) = %v; want %v", tt.name, got, tt.want)
				}
			})
		}
	})

	var failures []string
	insideUses := 0
	scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots("tools")}, func(f *scankit.File) {
		uses := netHTTPServerUses(f.FileSet(), f.AST(t, scankit.SharedMode))
		if strings.HasPrefix(f.Rel, browserServerDir) {
			insideUses += len(uses)
			return
		}
		for _, use := range uses {
			failures = append(failures, fmt.Sprintf(
				"%s: %s -- only internal/hubview starts an HTTP server; serve the page through `lym view` instead", f.Rel, use))
		}
	})

	scankit.RequireFloor(t, scanned, 20, "browser server guard")
	if insideUses == 0 {
		t.Errorf("the scan found no `net/http` server use under %s; it no longer sees servers", browserServerDir)
	}
	if len(failures) > 0 {
		t.Errorf("a second browser server is started; the package doc of internal/hubview holds the rule:\n%s", strings.Join(failures, "\n"))
	}
}
