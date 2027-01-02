// comments_fuzz_test.go holds properties of the hand-written C# and Rust readers over stored and fuzzed texts.
// No text in a comment or a literal changes which C# branches a byte stands in, or where a Rust head's attributes end.

package planglyph

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func FuzzCSharpBranchesAt_ReadsNoCommentOrLiteral(f *testing.F) {
	tiergate.Require(f, 0)
	for _, text := range []string{
		"", "it's", "#endif", "#else", "a\n#endif", "#if X\n", "\\", "\"", "\"\"\"", "a \"\"\"\"\" b\n#endif", "/*", "*/", "//", "' /*",
	} {
		f.Add(text)
	}
	// Each form takes text whose lines end in LF and gives valid members of a class.
	regular := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	verbatim := strings.NewReplacer(`"`, `""`)
	forms := map[string]func(text string) string{
		"line comment":  func(text string) string { return "int v; // " + strings.ReplaceAll(text, "\n", "\n// ") },
		"block comment": func(text string) string { return "/*\n" + strings.ReplaceAll(text, "*/", "* /") + "\n*/" },
		"regular":       func(text string) string { return `object v = "` + regular.Replace(text) + `";` },
		// The quoted `#` in the hole looks like a directive to a reader that takes the quotes in pairs.
		"block comment after a hole": func(text string) string {
			return `object v = $"{F("#")}"; /*` + "\n" + strings.ReplaceAll(text, "*/", "* /") + "\n*/"
		},
		"verbatim": func(text string) string { return "object v = @\"\n" + verbatim.Replace(text) + "\n\";" },
		"raw": func(text string) string {
			// The string's quotes outnumber every run in the text.
			quotes := `"""`
			for strings.Contains(text, quotes) {
				quotes += `"`
			}
			return "object v = " + quotes + "\n" + text + "\n" + quotes + ";"
		},
	}
	want := []branch{{statementKind: "if", header: "`#if OUTER` at line 1"}}
	f.Fuzz(func(t *testing.T, text string) {
		csharpBranchesAt([]byte(text), len(text))

		text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n").Replace(strings.ToValidUTF8(text, "?"))
		for form, write := range forms {
			for _, newline := range []string{"\n", "\r\n", "\r", "\u2028"} {
				source := "#if OUTER\nclass C {\n" + write(text) + "\nint after;\n}\n#endif\n"
				source = strings.ReplaceAll(source, "\n", newline)
				if got := csharpBranchesAt([]byte(source), strings.LastIndex(source, "int after;")); !slices.Equal(got, want) {
					t.Fatalf("%s: csharpBranchesAt(%q) = %+v; want %+v", form, source, got, want)
				}
			}
		}
	})
}

func FuzzRustAttributesEnd_LeavesTheDeclaration(f *testing.F) {
	tiergate.Require(f, 0)
	for _, text := range []string{
		"", "clear", "]", "]\\\"]", "a\"]", "\"#", "']'", "for<'a> Fn(&'a [u8])", "/* /* */ ] */", "x /* ] */ z", "*/", "/*/", "//", "a\n]", "\\",
	} {
		f.Add(text)
	}
	// Each form takes text whose lines end in LF and gives what may lead a declaration head.
	unnested := func(text string) string {
		return strings.ReplaceAll(strings.ReplaceAll(text, "*/", "* /"), "/*", "/ *")
	}
	line := func(text string) string { return "// " + strings.ReplaceAll(text, "\n", "\n// ") + "\n" }
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	forms := map[string]func(text string) string{
		"line comment": line,
		"nested block comment": func(text string) string {
			return "/* a /* " + unnested(text) + " */ " + unnested(text) + " */ "
		},
		"string in an attribute": func(text string) string { return `#[doc = "` + escaped.Replace(text) + `"] ` },
		"raw string in an attribute": func(text string) string {
			hashes := "#"
			for strings.Contains(text, `"`+hashes) {
				hashes += "#"
			}
			return "#[doc = r" + hashes + `"` + text + `"` + hashes + "] "
		},
		"line comment in an attribute":  func(text string) string { return "#[a(\n" + line(text) + ")] " },
		"block comment in an attribute": func(text string) string { return "#[a(/* " + unnested(text) + " */)] " },
	}
	const declaration = "pub fn clear(&mut self)"
	f.Fuzz(func(t *testing.T, text string) {
		rustAttributesEnd(text)

		text = strings.ReplaceAll(strings.ToValidUTF8(text, "?"), "\r\n", "\n")
		for form, write := range forms {
			for _, newline := range []string{"\n", "\r\n"} {
				head := strings.ReplaceAll(write(text), "\n", newline) + declaration
				if got := head[rustAttributesEnd(head):]; got != declaration {
					t.Fatalf("%s: rustAttributesEnd(%q) leaves %q; want %q", form, head, got, declaration)
				}
			}
		}
	})
}
