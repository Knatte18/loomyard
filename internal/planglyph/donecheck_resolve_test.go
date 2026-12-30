// donecheck_resolve_test.go covers DoneChecks against fixture repositories on disk.
// The fixtures are plain files; nothing here spawns git.

package planglyph

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDoneChecks_Verdicts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The parser loses After behind the null-conditional assignment.
	const halfRead = "namespace N;\n\npublic class A\n{\n    public string T = \"\";\n    public void Set(A p) { p?.T = \"a\"; }\n    public void After() { }\n}\n"
	const plain = "namespace N;\n\npublic class A\n{\n    public void After() { }\n}\n"
	deleteAfter := planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#A.After()"}}

	cases := []struct {
		name string
		// language is the plan's language, go when empty.
		language string
		files    map[string]string
		group    planparser.TargetGroup
		// wantChecks is the check of each expected finding, all on card 1-one; empty means no finding.
		wantChecks []string
		// wantDetail holds substrings of the first finding's detail.
		wantDetail []string
	}{
		{
			name:  "Create symbol landed",
			files: map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"sub#Foo"}},
		},
		{
			name:       "Create symbol missing",
			files:      map[string]string{"sub/a.go": "package sub\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"sub#Foo"}},
			wantChecks: []string{"create-not-done"},
			wantDetail: []string{"no declaration named Foo exists anywhere in the worktree"},
		},
		{
			// The finding names the unit's files and where the name was declared instead, so a misplaced declaration reads apart from a missing one.
			name: "Create symbol declared in another unit",
			files: map[string]string{
				"sub/a.go":   "package sub\n\nfunc Bar() {}\n",
				"other/b.go": "package other\n\nfunc Foo() {}\n",
			},
			group:      planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"sub#Foo"}},
			wantChecks: []string{"create-not-done"},
			wantDetail: []string{"quarry searched 1 file of unit sub; Foo is declared as other#Foo in other/b.go"},
		},
		{
			name: "Create test in external test package landed",
			files: map[string]string{
				"sub/a.go":      "package sub\n",
				"sub/a_test.go": "package sub_test\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n",
			},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"plan:sub_test#TestFoo"}},
		},
		{
			name: "Create package test landed in its external test package",
			files: map[string]string{
				"sub/a.go":      "package sub\n",
				"sub/a_test.go": "package sub_test\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n",
			},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"plan:sub#TestFoo"}},
		},
		{
			name: "Create external test landed in its package",
			files: map[string]string{
				"sub/a.go":      "package sub\n",
				"sub/a_test.go": "package sub\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n",
			},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"plan:sub_test#TestFoo"}},
		},
		{
			name: "Rename new side landed in the external test package",
			files: map[string]string{
				"sub/a.go":      "package sub\n",
				"sub/a_test.go": "package sub_test\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n",
			},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"sub#TestOld", "plan:sub#TestFoo"},
				Pairs: []planparser.MovePair{{Old: "sub#TestOld", New: "plan:sub#TestFoo"}},
			},
		},
		{
			name:  "Create root filename self glyph landed",
			files: map[string]string{"sub/a.go": "package sub\n", "LICENSE": "licence text\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"LICENSE#"}},
		},
		{
			// A path-shaped key that reached the done-check uncanonicalized is judged on disk.
			name:  "Create bare root filename landed",
			files: map[string]string{"sub/a.go": "package sub\n", "LICENSE": "licence text\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"LICENSE"}},
		},
		{
			// No glyph spells a path whose directory holds a space, so it is checked on disk.
			name:  "Create spaced path landed",
			files: map[string]string{"sub/a.go": "package sub\n", "tree/with space/Spaced.cs": "namespace Tree;\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"tree/with space/Spaced.cs"}},
		},
		{
			name:       "Create spaced path missing",
			files:      map[string]string{"sub/a.go": "package sub\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"tree/with space/Spaced.cs"}},
			wantChecks: []string{"create-not-done"},
			wantDetail: []string{`checked "tree/with space/Spaced.cs" on disk, since no glyph spells it, and nothing exists there`},
		},
		{
			name:  "Delete spaced path gone",
			files: map[string]string{"sub/a.go": "package sub\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"tree/with space/Spaced.cs"}},
		},
		{
			// A parent component that is now a regular file stats as not-a-directory, which reads as nothing existing there.
			name:  "Delete spaced path under a file parent gone",
			files: map[string]string{"sub/a.go": "package sub\n", "tree/with space": "now a file\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"tree/with space/Spaced.cs"}},
		},
		{
			name:       "Delete spaced path survives",
			files:      map[string]string{"sub/a.go": "package sub\n", "tree/with space/Spaced.cs": "namespace Tree;\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"tree/with space/Spaced.cs"}},
			wantChecks: []string{"delete-not-done"},
			wantDetail: []string{`checked "tree/with space/Spaced.cs" on disk, since no glyph spells it, and it exists`},
		},
		{
			name:  "Rename spaced path landed",
			files: map[string]string{"sub/a.go": "package sub\n", "tree/with space/New.cs": "namespace Tree;\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"tree/with space/Old.cs", "tree/with space/New.cs"},
				Pairs: []planparser.MovePair{{Old: "tree/with space/Old.cs", New: "tree/with space/New.cs"}},
			},
		},
		{
			name:  "Rename spaced path skipped",
			files: map[string]string{"sub/a.go": "package sub\n", "tree/with space/Old.cs": "namespace Tree;\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"tree/with space/Old.cs", "tree/with space/New.cs"},
				Pairs: []planparser.MovePair{{Old: "tree/with space/Old.cs", New: "tree/with space/New.cs"}},
			},
			wantChecks: []string{"rename-not-done", "rename-not-done"},
			wantDetail: []string{`checked "tree/with space/Old.cs" on disk, since no glyph spells it, and it exists`},
		},
		{
			// The canonical plan: handle resolves via its stripped expected-glyph half, not the literal token.
			name:  "Create handle stripped",
			files: map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"plan:sub#Foo"}},
		},
		{
			// A root .scratch/ draft is transient: its card may remove it once read.
			name:  "Create scratch draft removed",
			files: map[string]string{"sub/a.go": "package sub\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{".scratch/draft.md#"}},
		},
		{
			name:       "Create nested scratch file missing",
			files:      map[string]string{"sub/a.go": "package sub\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"sub/.scratch/draft.md#"}},
			wantChecks: []string{"create-not-done"},
		},
		{
			name:  "Delete symbol gone",
			files: map[string]string{"sub/a.go": "package sub\n"},
			group: planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"sub#Foo"}},
		},
		{
			name:       "Delete symbol survives",
			files:      map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"sub#Foo"}},
			wantChecks: []string{"delete-not-done"},
		},
		{
			// A validated plan's symbol rename always spells its new side as a canonical plan: handle.
			name:  "Rename landed",
			files: map[string]string{"sub/a.go": "package sub\n\nfunc Bar() {}\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"sub#Foo", "plan:sub#Bar"},
				Pairs: []planparser.MovePair{{Old: "sub#Foo", New: "plan:sub#Bar"}},
			},
		},
		{
			// A Rename never performed must report BOTH halves.
			name:  "Rename skipped",
			files: map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"sub#Foo", "plan:sub#Bar"},
				Pairs: []planparser.MovePair{{Old: "sub#Foo", New: "plan:sub#Bar"}},
			},
			wantChecks: []string{"rename-not-done", "rename-not-done"},
		},
		{
			// A file-rename pair has both sides as self glyphs.
			name:  "file Rename landed",
			files: map[string]string{"sub/b.go": "package sub\n\nfunc Foo() {}\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"sub/a.go#", "sub/b.go#"},
				Pairs: []planparser.MovePair{{Old: "sub/a.go#", New: "sub/b.go#"}},
			},
		},
		{
			name:       "Delete C# member survives in a file read in part",
			language:   "csharp",
			files:      map[string]string{"src/A.cs": halfRead},
			group:      deleteAfter,
			wantChecks: []string{"delete-not-done"},
			wantDetail: []string{"could not read src/A.cs whole"},
		},
		{
			name:       "Create C# member lost in a file read in part names the file",
			language:   "csharp",
			files:      map[string]string{"src/A.cs": halfRead},
			group:      planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"plan:N#A.After()"}},
			wantChecks: []string{"create-not-done"},
			wantDetail: []string{"could not read src/A.cs whole", "make the file readable"},
		},
		{
			name:     "Delete C# member survives after an extension block",
			language: "csharp",
			files: map[string]string{"src/E.cs": "namespace N;\n\npublic static class E\n{\n    extension(string s)\n    {\n        public bool Blank => s.Length == 0;\n    }\n\n" +
				"    public static int After(this string s) => s.Length;\n}\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#E.After(this string)"}},
			wantChecks: []string{"delete-not-done"},
		},
		{
			name:       "Delete C# member with a non-ASCII name survives in a Windows-1252 file",
			language:   "csharp",
			files:      map[string]string{"src/A.cs": "// caf\xe9\n" + strings.Replace(plain, "After", "Bel\xf8p", 1)},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#A.Beløp()"}},
			wantChecks: []string{"delete-not-done"},
		},
		{
			name:       "Delete C# primary constructor of a generic class survives in a Windows-1252 file",
			language:   "csharp",
			files:      map[string]string{"src/C.cs": "// caf\xe9\nnamespace N;\n\npublic class Cache<T>(int size) { }\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#Cache<>.Cache(int)"}},
			wantChecks: []string{"delete-not-done"},
		},
		{
			name:       "Delete C# member survives in a UTF-16 file",
			language:   "csharp",
			files:      map[string]string{"src/A.cs": "\xff\xfe" + strings.Join(strings.Split(plain, ""), "\x00") + "\x00"},
			group:      deleteAfter,
			wantChecks: []string{"delete-not-done"},
		},
		{
			name:       "Delete Python function survives in a Latin-1 file",
			language:   "python",
			files:      map[string]string{"shop.py": "# -*- coding: latin-1 -*-\n# caf\xe9\ndef after():\n    pass\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"shop#after"}},
			wantChecks: []string{"delete-not-done"},
		},
		{
			name:     "Rename C# old side survives in a file read in part",
			language: "csharp",
			files:    map[string]string{"src/A.cs": halfRead, "src/B.cs": "namespace N;\n\npublic partial class A\n{\n    public void Later() { }\n}\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"N#A.After()", "plan:N#A.Later()"},
				Pairs: []planparser.MovePair{{Old: "N#A.After()", New: "plan:N#A.Later()"}},
			},
			wantChecks: []string{"rename-not-done"},
		},
		{
			name:     "Delete C# member gone from a file read in part",
			language: "csharp",
			files:    map[string]string{"src/A.cs": strings.Replace(halfRead, "    public void After() { }\n", "", 1)},
			group:    deleteAfter,
		},
		{
			// The class itself still holds the constructor's name.
			name:     "Delete C# constructor gone from a file read in part",
			language: "csharp",
			files:    map[string]string{"src/A.cs": halfRead},
			group:    planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#A.A()"}},
		},
		{
			// The word `static` and the instance constructor stand in the file, but no static constructor does.
			name:     "Delete C# static constructor gone from a file read in part",
			language: "csharp",
			files:    map[string]string{"src/A.cs": strings.Replace(halfRead, "public void After() { }", "public A() { }\n    public static A Make() => new A();", 1)},
			group:    planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"N#A.static A()"}},
		},
		{
			name:       "Delete C# member in a former spelling survives",
			language:   "csharp",
			files:      map[string]string{"src/Box.cs": "namespace Shop;\n\npublic class Box\n{\n    public void Take(Single<int> value) { }\n}\n"},
			group:      planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"Shop#Box.Take(float<int>)"}},
			wantChecks: []string{"delete-not-done"},
			wantDetail: []string{"Shop#Box.Take(Single<int>)"},
		},
		{
			name:     "Rename C# old side in a former spelling survives",
			language: "csharp",
			files: map[string]string{"src/Box.cs": "namespace Shop;\n\npublic class Box\n{\n    public void Take(Single<int> value) { }\n" +
				"    public void Give() { }\n}\n"},
			group: planparser.TargetGroup{
				Type:  planparser.CardTypeRename,
				Refs:  []string{"Shop#Box.Take(float<int>)", "plan:Shop#Box.Give()"},
				Pairs: []planparser.MovePair{{Old: "Shop#Box.Take(float<int>)", New: "plan:Shop#Box.Give()"}},
			},
			wantChecks: []string{"rename-not-done"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeFixtureRepo(t, tc.files)
			cards := []planparser.Card{{
				Number: 1, Slug: "one",
				TargetGroups: []planparser.TargetGroup{tc.group},
			}}

			got, err := DoneChecks(&planparser.Plan{Language: tc.language}, cards, root)
			if err != nil {
				t.Fatalf("DoneChecks(...) returned error: %v", err)
			}
			if len(got) != len(tc.wantChecks) {
				t.Fatalf("DoneChecks(%s) = %+v; want %d finding(s) %v", tc.name, got, len(tc.wantChecks), tc.wantChecks)
			}
			for i, f := range got {
				if f.Check != tc.wantChecks[i] || f.Card != "1-one" {
					t.Errorf("finding %+v; want Check %s on card 1-one", f, tc.wantChecks[i])
				}
			}
			for _, want := range tc.wantDetail {
				if !strings.Contains(got[0].Detail, want) {
					t.Errorf("finding detail = %q; want it to contain %q", got[0].Detail, want)
				}
			}
		})
	}
}

func TestDoneChecks_QuarryUnavailable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	cards := []planparser.Card{{
		Number: 1, Slug: "one",
		TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{"sub#Foo"}}},
	}}

	_, err := DoneChecks(&planparser.Plan{}, cards, missing)
	if !errors.Is(err, ErrQuarryUnavailable) {
		t.Errorf("DoneChecks(...) error = %v; want errors.Is(err, ErrQuarryUnavailable)", err)
	}
}
