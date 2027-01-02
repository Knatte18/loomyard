// lex_fuzz_test.go holds a property of the C# lexer over stored and fuzzed texts.
// No text in a comment, a preprocessor line or a string literal changes what a file declares and names.

package dotnetimpact

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func FuzzParseSource_ReadsNoCommentDirectiveOrString(f *testing.F) {
	tiergate.Require(f, 0)
	for _, text := range []string{
		"", "it's", "\"", "\"\"\"", "class Hidden { }", "a\nclass Hidden { }\n", "\\", "{", "}}", "{Hidden}", "/*", "*/", "//", "#if X", "@\"", "$\"{", "\x00é", "/ it's \"",
	} {
		f.Add(text)
	}
	// Each form takes text whose lines end in LF and gives valid members of a class.
	regular := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	verbatim := strings.NewReplacer(`"`, `""`)
	braces := strings.NewReplacer("{", "{{", "}", "}}")
	field := func(literal string) string { return "object v = " + literal + ";" }
	// A raw string's quotes, and the dollars that set its holes' braces, outnumber every run in the text.
	rawString := func(text, prefix string) string {
		quotes := `"""`
		for strings.Contains(text, quotes) {
			quotes += `"`
		}
		return prefix + quotes + "\n" + text + "\n" + quotes
	}
	dollars := func(text string) string {
		count := 1
		for strings.Contains(text, strings.Repeat("{", count)) || strings.Contains(text, strings.Repeat("}", count)) {
			count++
		}
		return strings.Repeat("$", count)
	}
	forms := map[string]func(text string) string{
		"line comment":  func(text string) string { return "object v; // " + strings.ReplaceAll(text, "\n", "\n// ") },
		"block comment": func(text string) string { return "object v; /*" + strings.ReplaceAll(text, "*/", "* /") + "*/" },
		"directive": func(text string) string {
			return "object v;\n#region " + strings.ReplaceAll(text, "\n", "\n  #region ")
		},
		"regular":               func(text string) string { return field(`"` + regular.Replace(text) + `"`) },
		"verbatim":              func(text string) string { return field(`@"` + verbatim.Replace(text) + `"`) },
		"interpolated":          func(text string) string { return field(`$"` + braces.Replace(regular.Replace(text)) + `"`) },
		"interpolated verbatim": func(text string) string { return field(`$@"` + braces.Replace(verbatim.Replace(text)) + `"`) },
		"raw":                   func(text string) string { return field(rawString(text, "")) },
		"interpolated raw":      func(text string) string { return field(rawString(text, dollars(text))) },
		"string in a hole":      func(text string) string { return field(`$"a{"` + regular.Replace(text) + `"}b"`) },
		"string in a raw hole":  func(text string) string { return field(`$$"""a{{"` + regular.Replace(text) + `"}}b"""`) },
	}
	wantTests := map[string][]string{"Before": nil, "After": {"M"}}
	wantIdentifiers := map[string]bool{"class": true, "Before": true, "object": true, "v": true, "After": true, "Test": true, "void": true, "M": true}
	check := func(t *testing.T, form, source string) {
		t.Helper()
		parsed := parseSource("a.cs", []byte(source))
		tests := map[string][]string{}
		for _, decl := range parsed.Types {
			tests[decl.Name] = nil
			for _, method := range decl.TestMethods {
				tests[decl.Name] = append(tests[decl.Name], method.Name)
			}
		}
		if diff := cmp.Diff(wantTests, tests); diff != "" {
			t.Fatalf("%s: types and tests of %q mismatch (-want +got):\n%s", form, source, diff)
		}
		if diff := cmp.Diff(wantIdentifiers, parsed.Identifiers); diff != "" {
			t.Fatalf("%s: identifiers of %q mismatch (-want +got):\n%s", form, source, diff)
		}
	}
	f.Fuzz(func(t *testing.T, text string) {
		parseSource("a.cs", []byte(text))

		text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n").Replace(strings.ToValidUTF8(text, "?"))
		for form, write := range forms {
			for _, newline := range []string{"\n", "\r\n", "\r", "\u2028"} {
				opening := "#region " + strings.ReplaceAll(text, "\n", " ") + "\n"
				// The attribute opens its line, so a line end read as code would stand right before it.
				source := opening + "class Before {\n" + write(text) + "\n}\nclass After {\n[Test] void M() { }\n}\n"
				source = strings.ReplaceAll(source, "\n", newline)
				check(t, form, source)
				check(t, form+" after a byte order mark", string(byteOrderMark)+source)
				check(t, form+" in UTF-16", inUTF16(source, binary.LittleEndian))
			}
		}
	})
}
