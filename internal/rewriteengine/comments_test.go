// comments_test.go covers the comments-only check in each language with a comment kind.

package rewriteengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommentsOnlyTellsCommentsFromCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		kind langtable.CommentKind
		path string
		// comments differs from before in comments alone.
		before, comments string
		// code holds replacements in before, each a text and what takes its place, that each change code.
		code [][2]string
	}{
		{
			name: "Go", kind: langtable.CommentsGo, path: "a.go",
			before:   "//go:build linux\n\npackage a\n\n// Old.\nfunc f() string { return \"// x\" }\n\nfunc ExampleF() {\n\t// Output:\n\t// hi\n}\n",
			comments: "//go:build linux\n\n// Package a is new.\npackage a\n\n// New\n// text.\nfunc f() string { return \"// x\" } // end\n\nfunc ExampleF() {\n\t// Output:\n\t// hi\n}\n",
			code:     [][2]string{{"linux", "darwin"}, {"// x", "// y"}, {"// hi", "// ho"}},
		},
		{
			name: "GoWithCPreambles", kind: langtable.CommentsGo, path: "a.go",
			before:   "package a\n\n// Old.\n\n/*\nstatic int one(void) { return 1; }\n*/\nimport \"C\"\n\nimport (\n\t// Old.\n\t\"os\"\n\t// static int two(void) { return 2; }\n\t\"C\"\n)\n",
			comments: "package a\n\n// New.\n\n/*\nstatic int one(void) { return 1; }\n*/\nimport \"C\"\n\nimport (\n\t// New.\n\t\"os\"\n\t// static int two(void) { return 2; }\n\t\"C\"\n)\n",
			code:     [][2]string{{"return 1", "return 3"}, {"return 2", "return 3"}},
		},
		{
			name: "CSharp", kind: langtable.CommentsCSharp, path: "A.cs",
			before:   "/// <summary>Old.</summary>\nclass A { string s = \"// x\"; /* old */ }\n",
			comments: "/// <summary>\n/// New.\n/// </summary>\nclass A\n{\n    string s = \"// x\";\n}\n",
			code:     [][2]string{{"// x", "// y"}, {"/// <summary>Old.</summary>", "// ReSharper disable All"}},
		},
		{
			name: "Python", kind: langtable.CommentsPython, path: "a.py",
			before:   "\"\"\"Old.\"\"\"\nimport os  # noqa: F401\n\ndef f(x):\n    # old\n    if x:\n        x = \"# a\"\n        g()\n",
			comments: "\"\"\"New\n\ntext.\"\"\"\nimport os  # noqa: F401\n\ndef f(x):\n    \"\"\"Returns.\"\"\"\n    if x:\n        x = \"# a\"  # new\n        g()\n",
			code:     [][2]string{{"  # noqa: F401", ""}, {"# a", "# b"}, {"        g()", "    g()"}},
		},
		{
			name: "TypeScript", kind: langtable.CommentsTypeScript, path: "a.ts",
			before:   "/** Old. */\nexport function f(a: string) { return `// ${a} ${a}`; }\ng(\n  first, // old\n  second,\n);\nconst h = [,];\n",
			comments: "/**\n * New.\n */\nexport function f(a: string) {\n  // new\n  return `// ${a} ${a}`;\n}\ng(first, second);\nconst h = [,];\n",
			code:     [][2]string{{"${a} ${a}", "${a}  ${a}"}, {"/** Old. */", "/// @ts-ignore"}, {"[,]", "[]"}},
		},
		{
			name: "TypeScriptWithJSX", kind: langtable.CommentsTypeScript, path: "a.tsx",
			before:   "// Old.\nexport const A = () => <p>// text</p>;\nexport const f = <T,>(x: T) => x;\n",
			comments: "// New.\nexport const A = () => <p>// text</p>;\nexport const f = <T,>(x: T) => x;\n",
			code:     [][2]string{{"// text", "// other"}, {"<T,>", "<T>"}},
		},
		{
			name: "Rust", kind: langtable.CommentsRust, path: "a.rs",
			before:   "/// Old.\n#[inline]\nfn f() -> &'static str { \"// x\" }\n// Calls.\nfn g(t: (u8,)) {\n    call(\n        first, // old\n        second,\n    );\n    m!(a, b,);\n}\n",
			comments: "//! Crate.\n\n/// New\n/// text.\n#[inline]\nfn f() -> &'static str {\n    /* new */\n    \"// x\"\n}\n// Calls.\nfn g(t: (u8,)) {\n    call(first, second);\n    m!(a, b,);\n}\n",
			code:     [][2]string{{"#[inline]\n", ""}, {"// x", "// y"}, {"b,)", "b)"}, {"(u8,)", "(u8)"}},
		},
	}
	covered := map[langtable.CommentKind]bool{langtable.CommentsNone: true}
	for _, tt := range tests {
		covered[tt.kind] = true
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !rewriteengine.CommentsOnly(tt.path, []byte(tt.before), []byte(tt.comments)) {
				t.Errorf("a change of comments counts as code:\n%s", tt.comments)
			}
			for _, change := range tt.code {
				after := strings.Replace(tt.before, change[0], change[1], 1)
				if rewriteengine.CommentsOnly(tt.path, []byte(tt.before), []byte(after)) {
					t.Errorf("a change of code counts as comments:\n%s", after)
				}
			}
		})
	}
	for _, kind := range langtable.CommentKinds() {
		if !covered[kind] {
			t.Errorf("the comment kind %s has no case", kind)
		}
	}
}
