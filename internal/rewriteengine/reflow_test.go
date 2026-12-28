// reflow_test.go covers where a Markdown text is broken and what stays as written.

package rewriteengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReflowBreaksProseAndKeepsTheRest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct{ name, before, want string }{
		{"Sentences", "One is here. Two is\nthere! Is three? \"Yes.\" (Four.) Ærlig talt. `five` is. No end", "One is here.\nTwo is there!\nIs three?\n\"Yes.\"\n(Four.)\nÆrlig talt.\n`five` is.\nNo end"},
		{"Clauses", "Use a newline; never a backslash, and the review took long, but it ended.\n", "Use a newline;\nnever a backslash,\nand the review took long,\nbut it ended.\n"},
		{"NoClause", "It renames a, b, and the rest of c, and updates d.\n", ""},
		{"NoClauseBeforeDash", "Strings — quoting, the operator, and the prompt-file read idiom — are built here.\n", ""},
		{"Abbreviations", "Use e.g. This one, vitamin C. Or approx. Ten.\n", ""},
		{"CodeSpans", "Run `a. B; c` or `` `d. E` ``. Don't use `sed here. It asks.\n", "Run `a. B; c` or `` `d. E` ``.\nDon't use `sed here.\nIt asks.\n"},
		{"LinksTagsAndReferences", "See [the. `Doc`](https://a.b/c. \"D; e\") or [f. G][h] or <b title=\"I; j\">k</b> &amp; https://l.m/n. Then.\n", "See [the. `Doc`](https://a.b/c. \"D; e\") or [f. G][h] or <b title=\"I; j\">k</b> &amp; https://l.m/n.\nThen.\n"},
		{"ListItems", "- One. Two\n  more.\n  1. Three. Four.\n\n     Five. Six.\n-\tSeven. Eight.\n- [ ] Nine. Ten.\n", "- One.\n  Two more.\n  1. Three.\n     Four.\n\n     Five.\n     Six.\n-\tSeven.\n \tEight.\n- [ ] Nine.\n  Ten.\n"},
		{"IndentedCode", "Text.\n\n    first. Line\n    second; line\n\n- Item.\n\n      third. Line\n      fourth line\n", ""},
		{"FencedCode", "````md\n```go\na. B\nc\n```\n````\n\n~~~\nd. E\n~~~\n", ""},
		{"OtherBlocks", "# A. B\n\nTitle. Two\n=====\n\n> C. D\n> e\n\n| F. G | h |\n|---|---|\n| I. J | k |\n\n---\n\n[l]: https://m.n \"O. P\"\n\n<pre>\nq. R\ns\n</pre>\n\nRun <pre>t\nu</pre> now.\n", ""},
		{"OtherDialects", "::: note\nA. B\n:::\n\nTerm\n: C. D\n\n{{.first}}\n{{.second}}\n", ""},
		{"FrontMatter", "---\na: B. C\nd: e\n---\nF. Go. Hi.\n", "---\na: B. C\nd: e\n---\nF. Go.\nHi.\n"},
		{"HardBreaks", "One  \ntwo. Three\\\nfour\nfive.\n\nFirst;  \nnext.\n\nLast; \\\nend.\n", "One  \ntwo.\nThree\\\nfour five.\n\nFirst;  \nnext.\n\nLast; \\\nend.\n"},
		{"NoPreTagOrFence", "Add a `<pre>` to <prefix>. ```a``` is here.\n", "Add a `<pre>` to <prefix>.\n```a``` is here.\n"},
		{"NoNewBlock", "Take a; - b; 1. c; # d; > echo; ``` so. Then g.\n", "Take a; - b; 1. c; # d; > echo; ``` so.\nThen g.\n"},
		{"Footnotes", "Text.[^1] More.[^2]\n\n[^1]: One. Two.\n[^2]: Three.\n", "Text.[^1] More.[^2]\n\n[^1]: One.\n      Two.\n[^2]: Three.\n"},
		{"WindowsLineEnds", "One. Two\r\nthree.\r\n\r\n- Four. Five.\r\n", "One.\r\nTwo three.\r\n\r\n- Four.\r\n  Five.\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.want == "" {
				tt.want = tt.before
			}
			got := rewriteengine.Reflow(tt.before)
			if got.Text != tt.want || got.Refusal != "" {
				t.Fatalf("Reflow(%q) = %q, refusal %q; want %q", tt.before, got.Text, got.Refusal, tt.want)
			}
			if again := rewriteengine.Reflow(got.Text); again.Text != got.Text {
				t.Errorf("a second Reflow gives %q; want %q again", again.Text, got.Text)
			}
			if strings.Join(strings.Fields(got.Text), " ") != strings.Join(strings.Fields(tt.before), " ") {
				t.Errorf("Reflow(%q) = %q; want the same words", tt.before, got.Text)
			}
		})
	}
}
