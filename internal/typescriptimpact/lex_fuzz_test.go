// lex_fuzz_test.go holds the property that no text in a comment or a literal changes what a TypeScript file imports.

package typescriptimpact_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/typescriptimpact"
)

func FuzzReader_ImportsReadsNoCommentOrLiteral(f *testing.F) {
	tiergate.Require(f, 0)
	for _, text := range []string{
		"", "it's", "\"`'", "import './hidden'", "a\nimport './hidden'\n", "import('./hidden')", "\\", "${", "}", "/*", "*/", "//", "[/]", "\x00é",
	} {
		f.Add(text)
	}
	// Each form takes text whose lines end in LF and gives valid TypeScript.
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `'`, `\'`, "\n", "\\\n")
	template := strings.NewReplacer(`\`, `\\`, "`", "\\`", "${", "\\${")
	regex := strings.NewReplacer(`\`, `\\`, "/", `\/`, "[", `\[`, "\n", "")
	forms := map[string]func(text string) string{
		"line comment":                func(text string) string { return "0; // " + strings.ReplaceAll(text, "\n", "\n// ") },
		"block comment":               func(text string) string { return "0; /* " + strings.ReplaceAll(text, "*/", "* /") + " */" },
		"single-quoted":               func(text string) string { return "'" + quoted.Replace(text) + "'" },
		"double-quoted":               func(text string) string { return `"` + quoted.Replace(text) + `"` },
		"template":                    func(text string) string { return "`" + template.Replace(text) + "`" },
		"string in a substitution":    func(text string) string { return "`a${ {b: \"" + quoted.Replace(text) + "\"}.b }c`" },
		"template in a substitution":  func(text string) string { return "`a${`" + template.Replace(text) + "`}c`" },
		"template after substitution": func(text string) string { return "`${0}" + template.Replace(text) + "`" },
		"regular expression":          func(text string) string { return "/x" + regex.Replace(text) + "/g" },
	}
	imports := func(source string) []string {
		var specifiers []string
		for _, imported := range (typescriptimpact.Reader{}).Imports("a.ts", []byte(source)) {
			specifiers = append(specifiers, imported.Specifier)
		}
		return specifiers
	}
	f.Fuzz(func(t *testing.T, text string) {
		imports(text)

		text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(text)
		// A backslash before a line end joins the two lines, so the specifier holds neither.
		want := []string{"./before", strings.ReplaceAll(text, "\n", ""), "./after"}
		for form, write := range forms {
			for _, newline := range []string{"\n", "\r\n", "\r"} {
				source := "import './before';\nimport '" + quoted.Replace(text) + "';\nconst v = " + write(text) + "\nimport './after';\n"
				source = strings.ReplaceAll(source, "\n", newline)
				if diff := cmp.Diff(want, imports(source)); diff != "" {
					t.Fatalf("%s: Imports(%q) mismatch (-want +got):\n%s", form, source, diff)
				}
			}
		}
	})
}
