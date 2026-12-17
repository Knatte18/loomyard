// tolerantrecords_test.go enforces `PATTERN-tolerant-records`:
// no production file calls encoding/json's DisallowUnknownFields,
// so no reader of a Go-written JSON record refuses a key that a newer binary added.
// The scan sees the method name at a call site only; yaml.v3's KnownFields is outside it.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tolerantRecordsMinScannedFiles is the floor on production files the walk must visit.
// Below this floor the check fails rather than passing on a near-empty scan.
const tolerantRecordsMinScannedFiles = 200

// strictDecodeFindings returns one message per call to DisallowUnknownFields in file.
// Each message carries the call's position, from fset, under the file name rel.
// A comment or a string that names the method is never a finding.
func strictDecodeFindings(rel string, fset *token.FileSet, file *ast.File) []string {
	var findings []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "DisallowUnknownFields" {
			position := fset.Position(call.Pos())
			position.Filename = rel
			findings = append(findings, fmt.Sprintf("%s: calls DisallowUnknownFields", position))
		}
		return true
	})
	return findings
}

// TestTolerantRecords_NoStrictJSONDecode enforces `PATTERN-tolerant-records`.
//
//lym:guard
//lym:only darn-guards finalize
func TestTolerantRecords_NoStrictJSONDecode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			src  string
			want int
		}{
			{"strict decoder call", "func f(r io.Reader) { json.NewDecoder(r).DisallowUnknownFields() }\n", 1},
			{"named only in a comment", "// DisallowUnknownFields is not called here.\nfunc f() {}\n", 0},
			{"named only in a string", "var s = \"DisallowUnknownFields\"\n", 0},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, tt.name+".go", "package p\n\nimport (\n\t\"encoding/json\"\n\t\"io\"\n)\n\nvar _ = json.Valid\nvar _ io.Reader\n\n"+tt.src, scankit.SharedMode)
				if err != nil {
					t.Fatal(err)
				}
				findings := strictDecodeFindings(tt.name+".go", fset, file)
				if len(findings) != tt.want {
					t.Errorf("findings = %q; want %d", findings, tt.want)
				}
			})
		}
	})

	t.Run("production files decode records tolerantly", func(t *testing.T) {
		t.Parallel()
		var failures []string
		scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
			owner := "internal/state"
			if underNetworkModule(f.Rel) {
				owner = networkRecordsOwner
			}
			for _, finding := range strictDecodeFindings(f.Rel, f.FileSet(), f.AST(t, scankit.SharedMode)) {
				failures = append(failures, finding+"; decode tolerantly, and rewrite the record through "+owner)
			}
		})
		scankit.RequireFloor(t, scanned, tolerantRecordsMinScannedFiles, "tolerant-records guard")

		sort.Strings(failures)
		if len(failures) > 0 {
			t.Errorf("`PATTERN-tolerant-records` violated:\n%s", strings.Join(failures, "\n"))
		}
	})
}
