// scope_test.go covers ScopeGuard against fake deltas, never a real quarry.Repo:
// ScopeGuard's contract is a pure comparison over an already-computed answer.

package planglyph

import (
	"cmp"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

func TestScopeGuard_SymbolCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	sym := func(id, file string) quarry.Symbol { return quarry.Symbol{ID: id, File: file} }
	created := func(s quarry.Symbol) quarry.DeltaAnswer { return quarry.DeltaAnswer{Created: []quarry.Symbol{s}} }
	modified := func(beforeFile, afterFile string) quarry.DeltaAnswer {
		return quarry.DeltaAnswer{Modified: []quarry.ModifiedSymbol{{
			ID:     "sub#Foo",
			Before: []quarry.SymbolLocation{{File: beforeFile}},
			After:  []quarry.Symbol{sym("sub#Foo", afterFile)},
		}}}
	}
	renamed := func(fromFile, toFile string) quarry.DeltaAnswer {
		return quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: sym("sub#Foo", fromFile), To: sym("sub#Bar", toFile)}}}
	}

	// changed is a symbol of file modified in the given dimensions.
	changed := func(id, file string, dimensions ...quarry.ChangedDimension) quarry.ModifiedSymbol {
		return quarry.ModifiedSymbol{ID: id, Changed: dimensions, Before: []quarry.SymbolLocation{{File: file}}, After: []quarry.Symbol{sym(id, file)}}
	}
	const body, signature = quarry.ChangedBody, quarry.ChangedSignature
	partial := quarry.Symbol{ID: "Shop#Order", File: "b.cs", Partial: true}

	for _, tc := range []struct {
		name string
		// language is the plan's language, "go" when empty.
		language string
		targets  []string
		delta    quarry.DeltaAnswer
		want     []string
	}{
		{
			name:     "the types around a targeted member are left out when only their bodies changed",
			language: "python",
			targets:  []string{"shop#Shop.Cart.add"},
			delta: quarry.DeltaAnswer{Modified: []quarry.ModifiedSymbol{
				changed("shop#Shop", "shop.py", body), changed("shop#Shop.Cart", "shop.py", body), changed("shop#Shop.Cart.add", "shop.py", body),
			}},
		},
		{
			name:     "a class around a targeted member is reported when its head changed",
			language: "typescript",
			targets:  []string{"src/shop.ts#Cart.add"},
			delta: quarry.DeltaAnswer{Modified: []quarry.ModifiedSymbol{
				changed("src/shop.ts#Cart", "src/shop.ts", body, signature), changed("src/shop.ts#Cart.add", "src/shop.ts", body),
			}},
			want: []string{"src/shop.ts"},
		},
		{
			name:     "another changed member of the type is reported by itself",
			language: "csharp",
			targets:  []string{"Shop#Order.Total()"},
			delta: quarry.DeltaAnswer{
				Modified: []quarry.ModifiedSymbol{changed("Shop#Order", "type.cs", body), changed("Shop#Order.Total()", "type.cs", body)},
				Deleted:  []quarry.Symbol{sym("Shop#Order.Tax()", "tax.cs")},
			},
			want: []string{"tax.cs"},
		},
		{
			name:     "a class whose body changed with no changed member is reported",
			language: "python",
			targets:  []string{"shop#Cart.add"},
			delta:    quarry.DeltaAnswer{Modified: []quarry.ModifiedSymbol{changed("shop#Cart", "shop.py", body)}},
			want:     []string{"shop.py"},
		},
		{
			name:     "a partial class that a member's new file adds a part to is left out",
			language: "csharp",
			targets:  []string{"plan:Shop#Order.Total()"},
			delta:    quarry.DeltaAnswer{Created: []quarry.Symbol{partial, sym("Shop#Order.Total()", "b.cs")}},
		},
		{
			name:     "a partial class's other edited file is reported beside the targeted member's",
			language: "csharp",
			targets:  []string{"Shop#Order.Total()"},
			delta: quarry.DeltaAnswer{
				Modified: []quarry.ModifiedSymbol{
					{
						ID: "Shop#Order", Changed: []quarry.ChangedDimension{body},
						Before: []quarry.SymbolLocation{{File: "a.cs"}, {File: "b.cs"}},
						After:  []quarry.Symbol{{ID: "Shop#Order", File: "a.cs", Partial: true}, partial},
					},
					changed("Shop#Order.Total()", "a.cs", body),
				},
				Files: []quarry.DeltaFile{{Path: "a.cs"}, {Path: "b.cs"}},
			},
			want: []string{"b.cs"},
		},
		{
			name:     "a new class around a targeted member is reported",
			language: "csharp",
			targets:  []string{"plan:Shop#Order.Total()"},
			delta:    quarry.DeltaAnswer{Created: []quarry.Symbol{sym("Shop#Order", "b.cs"), sym("Shop#Order.Total()", "b.cs")}},
			want:     []string{"b.cs"},
		},
		{name: "member glyph covers itself", targets: []string{"sub#Foo"}, delta: created(sym("sub#Foo", "sub/a.go"))},
		{name: "member glyph never covers its package's other members", targets: []string{"sub#Foo"}, delta: created(sym("sub#Bar", "sub/b.go")), want: []string{"sub/b.go"}},
		{name: "member handle covers the symbol it stands for", targets: []string{"plan:sub#Foo"}, delta: created(sym("sub#Foo", "sub/a.go"))},
		{name: "file self glyph covers a symbol in its file", targets: []string{"sub/a.go#"}, delta: created(sym("sub#Foo", "sub/a.go"))},
		{name: "plain file path covers a symbol in its file", targets: []string{"sub/a.go"}, delta: created(sym("sub#Foo", "sub/a.go"))},
		{name: "file target never covers another file", targets: []string{"sub/a.go#"}, delta: created(sym("sub#Bar", "sub/b.go")), want: []string{"sub/b.go"}},
		{name: "package self glyph covers a modified symbol in its directory", targets: []string{"sub#"}, delta: modified("sub/a.go", "sub/a.go")},
		{name: "directory path covers a deleted symbol in its directory", targets: []string{"sub"}, delta: quarry.DeltaAnswer{Deleted: []quarry.Symbol{sym("sub#Gone", "sub/c.go")}}},
		{name: "package self glyph never covers a subdirectory", targets: []string{"sub#"}, delta: created(sym("sub/inner#Foo", "sub/inner/a.go")), want: []string{"sub/inner/a.go"}},
		{name: "directory path never covers a subdirectory", targets: []string{"sub"}, delta: created(sym("sub/inner#Foo", "sub/inner/a.go")), want: []string{"sub/inner/a.go"}},
		{name: "modified symbol moved out of a file target stays reported", targets: []string{"sub/a.go#"}, delta: modified("sub/a.go", "sub/b.go"), want: []string{"sub/b.go"}},
		{name: "modified symbol moved into a file target stays reported", targets: []string{"sub/a.go#"}, delta: modified("sub/b.go", "sub/a.go"), want: []string{"sub/a.go"}},
		{name: "modified symbol with both files targeted is covered", targets: []string{"sub/a.go#", "sub/b.go#"}, delta: modified("sub/a.go", "sub/b.go")},
		{name: "renamed pair leaving a file target is reported", targets: []string{"sub/a.go#"}, delta: renamed("sub/a.go", "sub/b.go"), want: []string{"sub/b.go"}},
		{name: "renamed pair entering a file target is reported", targets: []string{"sub/a.go#"}, delta: renamed("sub/b.go", "sub/a.go"), want: []string{"sub/a.go"}},
		{name: "renamed pair inside a package target is covered", targets: []string{"sub#"}, delta: renamed("sub/a.go", "sub/b.go")},
		{name: "file-unit member glyph never covers the file's other symbols", targets: []string{"sub/a.go#Foo"}, delta: created(sym("sub#Bar", "sub/a.go")), want: []string{"sub/a.go"}},
		{name: "member handle never covers its package's other members", targets: []string{"plan:sub#Foo"}, delta: created(sym("sub#Bar", "sub/a.go")), want: []string{"sub/a.go"}},
		{name: "deleted symbol outside the target is reported", targets: []string{"sub#Foo"}, delta: quarry.DeltaAnswer{Deleted: []quarry.Symbol{sym("sub#Gone", "sub/c.go")}}, want: []string{"sub/c.go"}},
		{name: "modified symbol outside the target is reported", targets: []string{"sub#Bar"}, delta: modified("sub/d.go", "sub/d.go"), want: []string{"sub/d.go"}},
		{name: "empty delta reports nothing", targets: []string{"sub#Foo"}},
		// Quarry removes an exact-tier pair's symbols from Created and Deleted, so only the pair itself names a rename.
		{name: "renamed pair with neither side declared is reported", targets: []string{"sub#Other"}, delta: renamed("sub/e.go", "sub/e.go"), want: []string{"sub/e.go"}},
		{name: "renamed pair with its old side declared is covered", targets: []string{"sub#Foo"}, delta: renamed("sub/e.go", "sub/e.go")},
		{name: "renamed pair with its new side declared is covered", targets: []string{"sub#Bar"}, delta: renamed("sub/e.go", "sub/e.go")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tc.targets}}

			var got []string
			for _, f := range ScopeGuard(&planparser.Plan{Language: cmp.Or(tc.language, "go")}, cards, quarry.GitDeltaAnswer{DeltaAnswer: tc.delta}) {
				if f.Check != "scope-outside-plan" || f.Severity != SeverityInformational {
					t.Errorf("finding = %+v; want an informational scope-outside-plan", f)
				}
				got = append(got, f.File)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ScopeGuard files = %v; want %v", got, tc.want)
			}
		})
	}
}

func TestScopeGuard_FileLevelCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tc := range []struct {
		name string
		// language is the plan's language, "go" when empty.
		language string
		targets  []string
		created  []quarry.Symbol
		path     string
		want     []string
	}{
		{name: "import-only change in a target's package", targets: []string{"sub#Foo"}, path: "sub/a.go"},
		{name: "import-only change in a subdirectory of a target's package", targets: []string{"sub#Foo"}, path: "sub/inner/a.go", want: []string{"sub/inner/a.go"}},
		{name: "external test file of an external test package target", targets: []string{"sub_test#TestFoo"}, path: "sub/a_test.go"},
		{name: "file equal to a file target", targets: []string{"docs/notes.md"}, path: "docs/notes.md"},
		{name: "other file beside a file target", targets: []string{"docs/notes.md"}, path: "docs/other.md", want: []string{"docs/other.md"}},
		{name: "non-Go file in a package target's directory", targets: []string{"sub#"}, path: "sub/README.md"},
		{name: "file in another package", targets: []string{"sub#Foo"}, path: "other/x.go", want: []string{"other/x.go"}},
		{name: "plan handle covers its package", targets: []string{"plan:sub#Bar"}, path: "sub/new.go"},
		{name: "dot-free namespace self glyph is a package directory under go", language: "go", targets: []string{"Glyphchain#"}, path: "Glyphchain/notes.txt"},
		{name: "namespace self glyph covers no file under csharp", language: "csharp", targets: []string{"Glyphchain#"}, path: "Glyphchain/notes.txt", want: []string{"Glyphchain/notes.txt"}},
		{
			name:    "file with an out-of-target symbol gets only the symbol finding",
			targets: []string{"other#Z"},
			created: []quarry.Symbol{{ID: "sub#Bar", File: "sub/b.go"}},
			path:    "sub/b.go",
			want:    []string{"sub/b.go"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tc.targets}}
			delta := quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{
				Created: tc.created,
				Files:   []quarry.DeltaFile{{Path: tc.path, Disposition: quarry.DispositionError}},
			}}

			var got []string
			for _, f := range ScopeGuard(&planparser.Plan{Language: tc.language}, cards, delta) {
				got = append(got, f.File)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ScopeGuard files = %v; want %v", got, tc.want)
			}
		})
	}
}
