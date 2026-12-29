// boardsession_test.go enforces that only internal/hubboard sets a session's name on a board.
// A check left unset refuses nothing.
// So a board with the name alone passes writes that `lym board upsert` refuses.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardSessionAllowlist names the package directories permitted to set a session's name on a board.
var boardSessionAllowlist = []scankit.Entry{
	{Key: "internal/hubboard/", Why: "opens the board for a session, with every check of the session's writes"},
}

const (
	// boardEnginePath is the import path of the package that declares the board's config.
	boardEnginePath = "github.com/Knatte18/loomyard/internal/boardengine"
	// boardSessionField is the config field that names the session.
	boardSessionField = "StrandName"
)

// boardSessionMinScannedFiles is the floor on production files the walk must visit.
// Below this floor the check fails rather than passing on a near-empty scan.
const boardSessionMinScannedFiles = 200

// boardSessionFindings returns one message per place in file that sets a session's name on a board's config.
// That is an assignment to a StrandName field, or a boardengine.Config literal that gives the field.
// Each message carries the place's position, from fset, under the file name rel.
// A file that does not import boardengine has no finding.
// The scan reads no types: it takes every StrandName assigned in a file that imports boardengine for the config's.
func boardSessionFindings(rel string, fset *token.FileSet, file *ast.File) []string {
	engineName := ""
	for _, imported := range file.Imports {
		if strings.Trim(imported.Path.Value, `"`) != boardEnginePath {
			continue
		}
		engineName = path.Base(boardEnginePath)
		if imported.Name != nil {
			engineName = imported.Name.Name
		}
	}
	if engineName == "" {
		return nil
	}
	var findings []string
	report := func(at token.Pos) {
		position := fset.Position(at)
		position.Filename = rel
		findings = append(findings, fmt.Sprintf("%s: sets a session's name on a board", position))
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for _, target := range node.Lhs {
				if selector, ok := target.(*ast.SelectorExpr); ok && selector.Sel.Name == boardSessionField {
					report(target.Pos())
				}
			}
		case *ast.CompositeLit:
			literal, ok := node.Type.(*ast.SelectorExpr)
			if !ok || literal.Sel.Name != "Config" {
				return true
			}
			if pkg, ok := literal.X.(*ast.Ident); !ok || pkg.Name != engineName {
				return true
			}
			for _, element := range node.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := pair.Key.(*ast.Ident); ok && key.Name == boardSessionField {
					report(pair.Pos())
				}
			}
		}
		return true
	})
	return findings
}

//lym:guard
//lym:only darn-guards finalize
func TestBoardSession_OnlyHubboardNamesTheSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const engineImport = "import \"" + boardEnginePath + "\"\n"
	for src, want := range map[string]int{
		engineImport + "func f(c *boardengine.Config) { c.StrandName, c.HubShortname = \"ab:orch\", \"ab\" }\n": 1,
		engineImport + "var c = boardengine.Config{StrandName: \"ab:orch\"}\n":                                  1,
		engineImport + "var c = boardengine.Config{HubShortname: \"ab\"}\nvar name = c.StrandName\n":            0,
		"type run struct{ StrandName string }\nfunc f(r *run) { r.StrandName = \"ab:orch\" }\n":                 0,
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "p.go", "package p\n\n"+src, scankit.SharedMode)
		if err != nil {
			t.Fatal(err)
		}
		if findings := boardSessionFindings("p.go", fset, file); len(findings) != want {
			t.Errorf("findings = %q; want %d in:\n%s", findings, want, src)
		}
	}

	allow := scankit.NewAllowlist(boardSessionAllowlist)
	var failures []string
	scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
		findings := boardSessionFindings(f.Rel, f.FileSet(), f.AST(t, scankit.SharedMode))
		if len(findings) > 0 && !allow.Allowed(f.Rel) {
			failures = append(failures, findings...)
		}
	})
	scankit.RequireFloor(t, scanned, boardSessionMinScannedFiles, "board session guard")
	allow.RequireNoStale(t)
	if len(failures) > 0 {
		t.Errorf("only internal/hubboard sets a session's name on a board; open the board with hubboard.OpenSession, which adds every check of the session's writes:\n%s",
			strings.Join(failures, "\n"))
	}
}
