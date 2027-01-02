// lex_fuzz_test.go holds the property that no text in a comment or a string literal changes what a Python file imports.

package pythonimpact_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/pythonimpact"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func FuzzReader_ImportsReadsNoCommentOrString(f *testing.F) {
	tiergate.Require(f, 0)
	for _, text := range []string{
		"", "it's", "\"\"\"", "'''", "import hidden", "a\nimport hidden\n", "from hidden import (", "\\", "{", "}", "{x!r:>{w}}", "# no", "\x00é",
	} {
		f.Add(text)
	}
	// Each form takes text whose lines end in LF and gives valid Python 3.12.
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `'`, `\'`, "\n", "\\\n")
	tripled := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	raw := strings.NewReplacer(`\`, `\\`, `'`, `"`)
	braces := strings.NewReplacer("{", "{{", "}", "}}")
	comment := func(text string) string { return "# " + strings.ReplaceAll(text, "\n", "\n# ") }
	forms := map[string]func(text string) string{
		"comment":                        comment,
		"single-quoted":                  func(text string) string { return "'" + quoted.Replace(text) + "'" },
		"double-quoted":                  func(text string) string { return `b"` + quoted.Replace(text) + `"` },
		"triple-quoted":                  func(text string) string { return `"""` + tripled.Replace(text) + `"""` },
		"raw":                            func(text string) string { return "r'''" + raw.Replace(text) + "'''" },
		"f-string":                       func(text string) string { return `f"` + braces.Replace(quoted.Replace(text)) + `"` },
		"string in a field":              func(text string) string { return `f"{"` + quoted.Replace(text) + `"}"` },
		"string in a field after a `\\`": func(text string) string { return `f"\{"` + quoted.Replace(text) + `"}"` },
		"comment in a field":             func(text string) string { return "f'''{1 " + comment(text) + "\n}'''" },
	}
	want := []pythonimpact.Import{{Module: "before"}, {Module: "after"}}
	f.Fuzz(func(t *testing.T, text string) {
		pythonimpact.Reader{}.Imports("a.py", []byte(text))

		text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
		for form, write := range forms {
			for _, newline := range []string{"\n", "\r\n", "\r"} {
				source := strings.ReplaceAll("import before\nx = 1\n"+write(text)+"\nimport after\n", "\n", newline)
				if diff := cmp.Diff(want, pythonimpact.Reader{}.Imports("a.py", []byte(source))); diff != "" {
					t.Fatalf("%s: Imports(%q) mismatch (-want +got):\n%s", form, source, diff)
				}
			}
		}
	})
}
