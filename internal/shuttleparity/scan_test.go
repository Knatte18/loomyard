// scan_test.go scans production sources for launch-spec literals, seat tables and seats the parity tests do not reach.

package shuttleparity

import (
	"fmt"
	"go/ast"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// shuttleengineImportSuffix ends the import path of the package that declares Spec.
	shuttleengineImportSuffix = "/internal/shuttleengine"
	// seatengineImportSuffix ends the import path of the package that declares Table and Seat.
	seatengineImportSuffix = "/internal/seatengine"
	// unlistedSpecWayForward and unlistedSeatWayForward say how an unlisted literal of each kind is listed.
	unlistedSpecWayForward = "add the function to producers in internal/shuttleparity, or, for a probe, set no Prompt"
	unlistedSeatWayForward = "give a new table builder its own seatTables entry with Builder, Holders and Build, " +
		"so its seats reach the parity test, and add a helper that holds an existing builder's literal to that builder's Holders, " +
		"with a Build that reaches the seat it adds"
)

// unscannedDirs hold launch sites the parity tests do not compare:
// the orch's, whose spec names one engine, the shuttle CLI's, whose spec is hand-written or carries no role,
// and the test-support packages.
var unscannedDirs = []string{"internal/orchcli", "internal/orchengine", "internal/shuttlecli", "internal/testkit"}

// unlistedLiterals returns "file:line: <glyph>" for each unlisted literal of a production file under base.
// A literal is unlisted when listed does not hold its enclosing function's glyph.
// specs are the shuttleengine.Spec literals that set Prompt.
// seats are the seatengine.Table literals with an element and the seatengine.Seat literals that set Stencil.
// It also returns the count of files scanned.
// The scan is syntactic: it sees a literal of the package-qualified type, not a value filled field by field.
func unlistedLiterals(t *testing.T, base string, listed map[string]bool) (specs, seats []string, files int) {
	t.Helper()
	files = scankit.Walk(t, scankit.Options{Base: base}, func(f *scankit.File) {
		dir := path.Dir(f.Rel)
		if slices.ContainsFunc(unscannedDirs, func(skipped string) bool { return dir == skipped || strings.HasPrefix(dir, skipped+"/") }) {
			return
		}
		file := f.AST(t, 0)
		shuttle := importName(file, shuttleengineImportSuffix)
		seat := importName(file, seatengineImportSuffix)
		if shuttle == "" && seat == "" {
			return
		}
		for _, decl := range file.Decls {
			glyph := dir + "#" + declName(decl)
			if listed[glyph] {
				continue
			}
			ast.Inspect(decl, func(node ast.Node) bool {
				literal, ok := node.(*ast.CompositeLit)
				if !ok {
					return true
				}
				typeElidedElements(literal)
				selector, ok := literal.Type.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				qualifier, ok := selector.X.(*ast.Ident)
				if !ok {
					return true
				}
				found := fmt.Sprintf("%s:%d: %s", f.Rel, f.FileSet().Position(literal.Pos()).Line, glyph)
				switch name := selector.Sel.Name; {
				case qualifier.Name == shuttle && name == "Spec" && setsField(literal, "Prompt"):
					specs = append(specs, found)
				case qualifier.Name == seat && name == "Table" && len(literal.Elts) > 0,
					qualifier.Name == seat && name == "Seat" && setsField(literal, "Stencil"):
					seats = append(seats, found)
				}
				return true
			})
		}
	})
	return specs, seats, files
}

// typeElidedElements gives each element literal of a slice, array or map literal the type the element elides.
func typeElidedElements(literal *ast.CompositeLit) {
	var element ast.Expr
	switch container := literal.Type.(type) {
	case *ast.ArrayType:
		element = container.Elt
	case *ast.MapType:
		element = container.Value
	default:
		return
	}
	if pointer, ok := element.(*ast.StarExpr); ok {
		element = pointer.X
	}
	for _, value := range literal.Elts {
		if pair, ok := value.(*ast.KeyValueExpr); ok {
			value = pair.Value
		}
		if inner, ok := value.(*ast.CompositeLit); ok && inner.Type == nil {
			inner.Type = element
		}
	}
}

// importName returns the name file imports the package whose path ends in suffix under, or "".
func importName(file *ast.File, suffix string) string {
	for _, imp := range file.Imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		if !strings.HasSuffix(importPath, suffix) {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return path.Base(importPath)
	}
	return ""
}

// declName returns the glyph name of a function or method declaration, and "" for any other declaration.
func declName(decl ast.Decl) string {
	function, ok := decl.(*ast.FuncDecl)
	if !ok {
		return ""
	}
	if function.Recv == nil {
		return function.Name.Name
	}
	receiver := function.Recv.List[0].Type
	if pointer, ok := receiver.(*ast.StarExpr); ok {
		receiver = pointer.X
	}
	if generic, ok := receiver.(*ast.IndexExpr); ok {
		receiver = generic.X
	}
	return receiver.(*ast.Ident).Name + "." + function.Name.Name
}

// setsField reports whether literal sets the field named name by key.
func setsField(literal *ast.CompositeLit, name string) bool {
	return slices.ContainsFunc(literal.Elts, func(element ast.Expr) bool {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		key, ok := pair.Key.(*ast.Ident)
		return ok && key.Name == name
	})
}

// listedFunctions returns the glyphs whose literals the parity tests reach.
func listedFunctions() map[string]bool {
	listed := map[string]bool{
		// Each seat's spec, which the seat catalog covers.
		"internal/seatengine#seatSpec": true,
		// A MultiLLM row's seats come from an operator-written row config.
		"internal/shedrecipe#multiLLMEntry": true,
		"internal/shedrecipe#multiLLMSeat":  true,
	}
	// Only the entries' names are read, so the table needs no fixture.
	for _, entry := range producers(&parityFixture{}) {
		listed[entry.Function] = true
	}
	for _, entry := range seatTables {
		listed[entry.Builder] = true
		for _, holder := range entry.Holders {
			listed[holder] = true
		}
	}
	return listed
}

// TestLaunchSpecLiterals_AreListed pins that the parity tests reach every production literal the scan looks for.
// Those are launch-spec literals, seat tables and stencil-naming seats.
// It also pins that the scan reports a literal in a function they do not reach.
//
//lym:guard
func TestLaunchSpecLiterals_AreListed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const header = "package x\n\nimport (\n\t\"github.com/Knatte18/loomyard/internal/seatengine\"\n" +
		"\t\"github.com/Knatte18/loomyard/internal/shuttleengine\"\n)\n\n"
	// A body's first line is the file's line 8.
	const specInFunction = "func build() { _ = shuttleengine.Spec{Prompt: \"p\"} }"
	tests := []struct {
		name      string
		rel       string
		body      string
		listed    string
		wantSpecs []string
		wantSeats []string
	}{
		{name: "UnlistedSpec", rel: "internal/x/x.go", body: specInFunction, wantSpecs: []string{"internal/x/x.go:8: internal/x#build"}},
		{name: "ListedSpec", rel: "internal/x/x.go", body: specInFunction, listed: "internal/x#build"},
		{name: "SpecWithoutPrompt", rel: "internal/x/x.go", body: "func probe() { _ = shuttleengine.Spec{Role: \"r\"} }"},
		{name: "ShuttleCLI", rel: "internal/shuttlecli/x.go", body: specInFunction},
		{name: "Testkit", rel: "internal/testkit/shuttlefake/x.go", body: specInFunction},
		{name: "OrchCLI", rel: "internal/orchcli/x.go", body: specInFunction},
		{name: "OrchEngine", rel: "internal/orchengine/x.go", body: specInFunction},
		{
			name:      "UnlistedTable",
			rel:       "internal/x/x.go",
			body:      "func table() { _ = seatengine.Table{RolePrefix: \"r\"} }",
			wantSeats: []string{"internal/x/x.go:8: internal/x#table"},
		},
		{name: "EmptyTable", rel: "internal/x/x.go", body: "func table() { _ = seatengine.Table{} }"},
		{
			name:      "UnlistedPointerSeat",
			rel:       "internal/x/x.go",
			body:      "func seat() { _ = &seatengine.Seat{Stencil: \"s\"} }",
			wantSeats: []string{"internal/x/x.go:8: internal/x#seat"},
		},
		{
			name:      "UnlistedElidedSeat",
			rel:       "internal/x/x.go",
			body:      "func seats() { _ = []*seatengine.Seat{{Stencil: \"s\"}} }",
			wantSeats: []string{"internal/x/x.go:8: internal/x#seats"},
		},
		{name: "SeatWithoutStencil", rel: "internal/x/x.go", body: "func seat() { _ = seatengine.Seat{} }"},
		{
			name:      "Method",
			rel:       "internal/x/x.go",
			body:      "func (r *Row) build() { _ = shuttleengine.Spec{Prompt: \"p\"} }",
			wantSpecs: []string{"internal/x/x.go:8: internal/x#Row.build"},
		},
		{
			name:      "FunctionLiteral",
			rel:       "internal/x/x.go",
			body:      "func outer() { _ = func() { _ = shuttleengine.Spec{Prompt: \"p\"} } }",
			wantSpecs: []string{"internal/x/x.go:8: internal/x#outer"},
		},
		{
			name:   "ListedEnclosingFunction",
			rel:    "internal/x/x.go",
			body:   "func outer() { _ = func() { _ = shuttleengine.Spec{Prompt: \"p\"} } }",
			listed: "internal/x#outer",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			file := filepath.Join(base, filepath.FromSlash(tt.rel))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(header+tt.body+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			specs, seats, _ := unlistedLiterals(t, base, map[string]bool{tt.listed: true})

			if !slices.Equal(specs, tt.wantSpecs) || !slices.Equal(seats, tt.wantSeats) {
				t.Errorf("unlistedLiterals() = specs %q, seats %q; want specs %q, seats %q", specs, seats, tt.wantSpecs, tt.wantSeats)
			}
		})
	}

	t.Run("RealModule", func(t *testing.T) {
		t.Parallel()
		specs, seats, files := unlistedLiterals(t, scankit.Root(t), listedFunctions())
		scankit.RequireFloor(t, files, 1, "module-wide launch-spec scan")
		for _, literal := range specs {
			t.Errorf("unlisted launch-spec literal at %s; way forward: %s", literal, unlistedSpecWayForward)
		}
		for _, literal := range seats {
			t.Errorf("unlisted seat table or seat at %s; way forward: %s", literal, unlistedSeatWayForward)
		}
	})
}
