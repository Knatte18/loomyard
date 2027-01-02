// literalscan_enforcement_test.go enforces that language facts stand in the table alone:
// no production Go file outside the table and the code behind its kinds holds a file-name literal of a language row.

package langtable_test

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
)

// minScannedLiteralFiles is the fewest production Go files the literal scan must read to be other than vacuous.
const minScannedLiteralFiles = 500

// literalExemptions are the places a row's file-name literal may stay.
// A key ending in "/" exempts a directory, a key holding "#" one function of a file, and any other key one file.
var literalExemptions = []scankit.Entry{
	{Key: "internal/gatecli/redfirst.go", Why: "the red-first kind registry and the go-overlay kind"},
	{Key: "internal/gatecli/redfirstreach.go", Why: "the changed-test reads of the go-overlay red-first kind"},
	{Key: "internal/gatecli/redfirstdotnet.go", Why: "the dotnet-checkout red-first kind"},
	{Key: "internal/gatecli/dotnetscope.go", Why: "the dotnet-projects scope kind"},
	{Key: "internal/gatecli/gomodule.go", Why: "the Go module reads of the go-packages scope and go-overlay red-first kinds"},
	{Key: "internal/gatecli/cardtiers.go", Why: "the card tag tiers of the go-packages scope kind"},
	{Key: "internal/gatecli/only.go", Why: "the //lym:only markers of the go gate extras kind"},
	{Key: "lymnet/farmcaller/dependencies.go", Why: "the go-sum and nuget-lock dependency kinds"},
	{Key: "lymnet/farmcaller/modules.go", Why: "the go.mod read of the go-sum dependency kind"},
	{Key: "lymnet/farmcaller/nugetprojects.go", Why: "the solution and project file reads of the nuget-lock dependency kind"},
	{Key: "lymnet/farmcaller/npmlock.go", Why: "the npm-lock dependency kind"},
	{Key: "lymnet/farmcaller/cargolock.go", Why: "the cargo-lock dependency kind"},
	{Key: "lymnet/farmlang/layout.go", Why: "the dependency kind registry"},
	{Key: "internal/planparser/targetdirs.go", Why: "the Go target directory reads of the go plan kind"},
	{Key: "internal/planparser/nestedmodules.go", Why: "the nested Go module check of the go plan kind"},
	{Key: "internal/planparser/verifypackage.go", Why: "the verify-package check of the go plan kind"},
	{Key: "internal/sourceformat/nodepackage.go", Why: "the package manifest read of the node-package formatter kind"},
	{Key: "internal/sourceformat/rustfmt.go", Why: "the manifest search of the rustfmt formatter kind"},
	{Key: "internal/planglyph/buildenv.go", Why: "the build environment reference check of the go plan kind"},
	{Key: "internal/planglyph/callercoverage.go", Why: "the caller coverage reference check of the go plan kind"},
	{Key: "internal/planglyph/deleteorder.go", Why: "the delete order reference check of the go plan kind"},
	{Key: "internal/planglyph/typesload.go", Why: "the Go types load of the go plan kind"},

	{Key: "internal/dotnetimpact/", Why: "implements the dotnet-projects scope kind"},
	{Key: "internal/pythonimpact/", Why: "implements the python-test-files scope kind"},
	{Key: "internal/rustimpact/", Why: "implements the rust-crates scope kind"},
	{Key: "internal/typescriptimpact/", Why: "implements the typescript-test-files scope kind"},
	{Key: "internal/impactset/", Why: "implements the go-packages scope kind, and the go.mod reads of the go kinds and the go-json tier counter"},

	{Key: "internal/golint/", Why: "implements the go lint step, which a hub names on a gate key and which runs a Go linter alone"},

	{Key: "internal/testkit/", Why: "test support"},

	{Key: "internal/testcover/", Why: "the per-test coverage of cmd/testtiming, which runs only on lym's own repository"},

	{Key: "internal/hubview/server.go", Why: "its .js is the content type key of a static file"},
}

// rowLiterals returns the source, runner, component and shell guard extensions of table's rows,
// and their build configuration base names and extensions.
// It leaves out the workspace, fix_cap and path_bound_build files.
func rowLiterals(table langtable.Table) []string {
	var literals []string
	for _, row := range table.Rows() {
		literals = append(literals, row.Files.SourceExtensions...)
		literals = append(literals, row.Files.RunnerExtensions...)
		literals = append(literals, row.Files.ComponentExtensions...)
		literals = append(literals, row.Files.ShellGuardExtensions...)
		literals = append(literals, row.Files.BuildConfig.BaseNames...)
		literals = append(literals, row.Files.BuildConfig.Extensions...)
	}
	return literals
}

// languageLiteral is one string literal equal to a row's file-name fact, with the function that holds it.
type languageLiteral struct {
	pos   token.Pos
	value string
	// function is the name of the function declaration that holds the literal, empty outside one.
	function string
}

// languageLiterals returns every string literal of file whose whole value is one of literals.
func languageLiterals(file *ast.File, literals []string) []languageLiteral {
	var found []languageLiteral
	for _, decl := range file.Decls {
		function := ""
		if funcDecl, ok := decl.(*ast.FuncDecl); ok {
			function = funcDecl.Name.Name
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(literal.Value); err == nil && slices.Contains(literals, value) {
				found = append(found, languageLiteral{literal.Pos(), value, function})
			}
			return true
		})
	}
	return found
}

//lym:guard
func TestLanguageLiterals_StayInTheTableAndItsAdapters(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	literals := rowLiterals(langtable.Shipped())

	t.Run("Detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			body string
			want []string
		}{
			{"ASourceExtension", `_ = strings.HasSuffix(name, ".go")`, []string{".go"}},
			{"ABuildConfigBaseName", `_ = filepath.Join(dir, "go.mod")`, []string{"go.mod"}},
			{"ABuildConfigExtensionInAList", `_ = []string{".csproj", ".fsproj"}`, []string{".csproj", ".fsproj"}},
			{"AShellGuardExtension", `_ = ext == ".sum"`, []string{".sum"}},
			{"ARawString", "_ = `.py`", []string{".py"}},
			{"ALiteralThatOnlyHoldsAnExtension", `_ = strings.HasSuffix(name, "_test.go")`, nil},
			{"ARowName", `_ = language == "dotnet"`, nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				source := "package p\n\nfunc f() {\n" + tt.body + "\n}\n"
				file, err := parser.ParseFile(token.NewFileSet(), "p.go", source, parser.SkipObjectResolution)
				if err != nil {
					t.Fatalf("parse the snippet: %v", err)
				}
				var got []string
				for _, found := range languageLiterals(file, literals) {
					if found.function != "f" {
						t.Errorf("languageLiterals(%q) function = %q; want f", tt.body, found.function)
					}
					got = append(got, found.value)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("languageLiterals(%q) = %q; want %q", tt.body, got, tt.want)
				}
			})
		}
	})

	// A row's file-name literal outside the exempt places is a language branch the next row cannot reach.
	exempt := scankit.NewAllowlist(literalExemptions)
	scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots()}, func(f *scankit.File) {
		file := f.AST(t, parser.SkipObjectResolution)
		for _, found := range languageLiterals(file, literals) {
			if exempt.Allowed(f.Rel) || found.function != "" && exempt.Allowed(f.Rel+"#"+found.function) {
				continue
			}
			t.Errorf("%s:%d: holds the language literal %q; read it from the language table's rows, or move the code behind a kind a row names",
				f.Rel, f.FileSet().Position(found.pos).Line, found.value)
		}
	})
	exempt.RequireNoStale(t)
	scankit.RequireFloor(t, scanned, minScannedLiteralFiles, "production Go files under the source roots")
}
