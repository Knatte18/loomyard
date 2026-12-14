// markdown_test.go covers the markdown renderer the view's record pages use.

package hubview

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenderMarkdown_DropsRawHTML(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	source := "# Plan\n\n<script>alert(1)</script>\n\n" +
		"A <b onclick=\"steal()\">bold</b> word, [a link](javascript:alert(2)) and **strong** text.\n\n" +
		"| left | right |\n|:-----|------:|\n| 1 | 2 |\n"
	got, err := renderMarkdown([]byte(source))
	if err != nil {
		t.Fatalf("renderMarkdown() error = %v", err)
	}
	for _, want := range []string{
		"<h1>Plan</h1>", "<!-- raw HTML omitted -->", "<strong>strong</strong>",
		`<th align="left">left</th>`, `<td align="right">2</td>`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("renderMarkdown() = %s; want it to hold %q", got, want)
		}
	}
	for _, banned := range []string{"<script", "alert(1)", "onclick", "javascript:", "style="} {
		if strings.Contains(string(got), banned) {
			t.Errorf("renderMarkdown() = %s; want no %q", got, banned)
		}
	}
}
