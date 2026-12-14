// alphabetscan_enforcement_test.go enforces PATTERN-language-table's glyph alphabet rule.
// No production Go file outside the alphabet registry and the plan kinds names a quarry glyph alphabet other than Go.

package planglyph_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/glyph"
)

// glyphImportPath is the import path of quarry's glyph package, which declares the alphabet constants.
const glyphImportPath = "github.com/Knatte18/quarry/glyph"

// minScannedAlphabetFiles is the fewest production Go files the alphabet scan must read to be other than vacuous.
const minScannedAlphabetFiles = 500

// scannedAlphabets maps the name of each of quarry's alphabet constants the scan flags to the alphabet it names.
// The Go constant stays out: quarry spells every path in the Go unit alphabet whatever the language.
var scannedAlphabets = map[string]glyph.Language{
	"CSharp":     glyph.CSharp,
	"Python":     glyph.Python,
	"TypeScript": glyph.TypeScript,
	"Rust":       glyph.Rust,
}

// alphabetExemptions are the files that may name a scanned alphabet constant.
var alphabetExemptions = []scankit.Entry{
	{Key: "internal/planglyph/alphabet.go", Why: "the glyph alphabet registry"},
	{Key: "internal/planparser/plankind.go", Why: "the plan kind registry and the csharp kind's minted-id parse"},
}

// alphabetReference is one place naming a scanned alphabet constant.
type alphabetReference struct {
	pos      token.Pos
	constant string
}

// alphabetReferences returns every place in file that names a scanned alphabet constant of quarry's glyph package.
// It matches the package under every name file imports it by.
// Under a dot import every unselected identifier spelled like such a constant counts, a declared or keyed one too:
// the parse alone cannot tell them apart, and a false report is safer than a missed reference.
func alphabetReferences(file *ast.File) []alphabetReference {
	locals := map[string]bool{}
	for _, spec := range file.Imports {
		if importPath, err := strconv.Unquote(spec.Path.Value); err != nil || importPath != glyphImportPath {
			continue
		}
		local := "glyph"
		if spec.Name != nil {
			local = spec.Name.Name
		}
		locals[local] = true
	}
	if len(locals) == 0 {
		return nil
	}
	var found []alphabetReference
	record := func(pos token.Pos, name string) {
		if _, scanned := scannedAlphabets[name]; scanned {
			found = append(found, alphabetReference{pos, name})
		}
	}
	// A selected name belongs to what it is selected from, so a dot import does not supply it.
	selected := map[*ast.Ident]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.SelectorExpr:
			selected[node.Sel] = true
			if pkg, ok := node.X.(*ast.Ident); ok && locals[pkg.Name] {
				record(node.Pos(), node.Sel.Name)
			}
		case *ast.Ident:
			if locals["."] && !selected[node] {
				record(node.Pos(), node.Name)
			}
		}
		return true
	})
	return found
}

// TestGlyphAlphabets_StayInTheAlphabetRegistryAndPlanKinds fails on a production file naming a glyph alphabet but Go.
// A file the exemptions name may.
// Such a reference is a language branch the next alphabet cannot reach.
//
//lym:guard
func TestGlyphAlphabets_StayInTheAlphabetRegistryAndPlanKinds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("EveryRowAlphabetButGoIsScanned", func(t *testing.T) {
		t.Parallel()
		for _, row := range langtable.Shipped().Rows() {
			alphabet := glyph.Language(row.Plan.GlyphAlphabet)
			if alphabet == "" || alphabet == glyph.Go {
				continue
			}
			scanned := false
			for _, language := range scannedAlphabets {
				scanned = scanned || language == alphabet
			}
			if !scanned {
				t.Errorf("language row %q names the glyph alphabet %q, which scannedAlphabets lacks", row.Name, alphabet)
			}
		}
	})

	t.Run("Detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			source string
			want   []string
		}{
			{"TheCSharpConstant", "import \"" + glyphImportPath + "\"\n\nvar _ = glyph.CSharp\n", []string{"CSharp"}},
			{"AnAliasedImport", "import q \"" + glyphImportPath + "\"\n\nvar _ = q.Python\n", []string{"Python"}},
			{"ADotImport", "import . \"" + glyphImportPath + "\"\n\nvar _, _ = CSharp, other.Python\n", []string{"CSharp"}},
			{"TwoNamesForOneImport", "import (\n\ta \"" + glyphImportPath + "\"\n\tb \"" + glyphImportPath + "\"\n)\n\nvar _, _ = a.CSharp, b.Python\n", []string{"CSharp", "Python"}},
			{"TheGoConstant", "import \"" + glyphImportPath + "\"\n\nvar _ = glyph.Go\n", nil},
			{"AnotherPackageNamedGlyph", "import \"example.com/glyph\"\n\nvar _ = glyph.CSharp\n", nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				file, err := parser.ParseFile(token.NewFileSet(), "p.go", "package p\n\n"+tt.source, parser.SkipObjectResolution)
				if err != nil {
					t.Fatalf("parse the snippet: %v", err)
				}
				var got []string
				for _, found := range alphabetReferences(file) {
					got = append(got, found.constant)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("alphabetReferences(%q) = %q; want %q", tt.source, got, tt.want)
				}
			})
		}
	})

	exempt := scankit.NewAllowlist(alphabetExemptions)
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"cmd", "internal"}}, func(f *scankit.File) {
		for _, found := range alphabetReferences(f.AST(t, parser.SkipObjectResolution)) {
			if exempt.Allowed(f.Rel) {
				continue
			}
			t.Errorf("%s:%d: names the glyph alphabet constant glyph.%s; move the branch behind the plan kind that owns it or the alphabet registry",
				f.Rel, f.FileSet().Position(found.pos).Line, found.constant)
		}
	})
	exempt.RequireNoStale(t)
	scankit.RequireFloor(t, scanned, minScannedAlphabetFiles, "production Go files under cmd/ and internal/")
}
