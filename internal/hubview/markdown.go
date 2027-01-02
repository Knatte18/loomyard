// markdown.go renders a markdown file to HTML for the view's pages, letting no raw HTML through.

package hubview

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// markdownRenderer renders GitHub-flavoured markdown.
var markdownRenderer = sync.OnceValue(func() goldmark.Markdown { return newMarkdownRenderer() })

// linkedMarkdownRenderer renders GitHub-flavoured markdown and gives each heading an id that a link can name.
var linkedMarkdownRenderer = sync.OnceValue(func() goldmark.Markdown {
	return newMarkdownRenderer(goldmark.WithParserOptions(parser.WithAutoHeadingID()))
})

// newMarkdownRenderer returns a renderer of GitHub-flavoured markdown with options added.
// It drops raw HTML and the links of a dangerous scheme, such as javascript:.
// A table cell's alignment is an attribute, since the view's Content-Security-Policy admits no style attribute.
func newMarkdownRenderer(options ...goldmark.Option) goldmark.Markdown {
	return goldmark.New(append(options, goldmark.WithExtensions(
		extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
		extension.Strikethrough,
		extension.Linkify,
		extension.TaskList,
	))...)
}

// renderMarkdown returns source rendered as HTML, which a page shows as it is.
func renderMarkdown(source []byte) (template.HTML, error) {
	return convertMarkdown(markdownRenderer(), source)
}

// renderLinkedMarkdown is renderMarkdown for a text whose links name its own headings.
// The ids must not be taken elsewhere on the page.
func renderLinkedMarkdown(source []byte) (template.HTML, error) {
	return convertMarkdown(linkedMarkdownRenderer(), source)
}

// convertMarkdown returns source as renderer renders it.
func convertMarkdown(renderer goldmark.Markdown, source []byte) (template.HTML, error) {
	var rendered bytes.Buffer
	if err := renderer.Convert(source, &rendered); err != nil {
		return "", fmt.Errorf("render the markdown: %w", err)
	}
	// The renderer escapes the text and drops raw HTML, so its output is shown unescaped.
	return template.HTML(rendered.String()), nil
}

// markdownSection returns the text of source below heading, a line of level two, up to the next heading of level two.
// It reports false when source does not hold the heading.
func markdownSection(source, heading string) (string, bool) {
	lines := strings.Split(source, "\n")
	fenced := codefence.Lines(lines)
	start := -1
	for index, line := range lines {
		switch {
		case fenced[index]:
		case start < 0 && strings.TrimSpace(line) == heading:
			start = index + 1
		case start >= 0 && strings.HasPrefix(line, "## "):
			return strings.Join(lines[start:index], "\n"), true
		}
	}
	if start < 0 {
		return "", false
	}
	return strings.Join(lines[start:], "\n"), true
}
