// markdown.go renders a markdown file to HTML for the view's pages, letting no raw HTML through.

package hubview

import (
	"bytes"
	"fmt"
	"html/template"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// markdownRenderer renders GitHub-flavoured markdown.
// Built without goldmark's unsafe option, it drops raw HTML and the links of a dangerous scheme, such as javascript:.
// A table cell's alignment is an attribute, since the view's Content-Security-Policy admits no style attribute.
// It is built at its first use, so a process that renders no markdown holds none of it.
var markdownRenderer = sync.OnceValue(func() goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(
		extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
		extension.Strikethrough,
		extension.Linkify,
		extension.TaskList,
	))
})

// renderMarkdown returns source rendered as HTML, which a page shows as it is.
func renderMarkdown(source []byte) (template.HTML, error) {
	var rendered bytes.Buffer
	if err := markdownRenderer().Convert(source, &rendered); err != nil {
		return "", fmt.Errorf("render the markdown: %w", err)
	}
	// The renderer escapes the text and drops raw HTML, so its output is shown unescaped.
	return template.HTML(rendered.String()), nil
}
