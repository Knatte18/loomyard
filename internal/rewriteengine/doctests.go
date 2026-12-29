// doctests.go finds the tests that stand in documentation: the examples of a Python docstring,
// and the code blocks of a Rust doc comment.

package rewriteengine

import (
	"slices"
	"strings"

	treesitter "github.com/tree-sitter/go-tree-sitter"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// blanks are the characters that indent a line or trail it.
const blanks = " \t\r"

// docMarkdown reads the Markdown of documentation.
// It keeps a footnote definition that nothing refers to, since the code blocks inside one are code all the same.
var docMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithBlockParsers(util.Prioritized(extension.NewFootnoteBlockParser(), 999))),
)

// pythonDocTests returns the examples of the docstring statement node, each with the output it expects.
// The text is empty when there are none, and when node is a comment.
// The indentation that the lines of an example share does not change it,
// and a raw docstring's examples that hold a backslash differ from another docstring's.
func (w *grammarWalk) pythonDocTests(node *treesitter.Node) string {
	if w.isComment(node) {
		return ""
	}
	literal := node.NamedChild(0)
	opening, closing := literal.Child(0), literal.Child(literal.ChildCount()-1)
	var tests strings.Builder
	inExample, margin := false, 0
	for line := range strings.SplitSeq(string(w.source[opening.EndByte():closing.StartByte()]), "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.Trim(line, blanks)
		if strings.HasPrefix(trimmed, ">>>") {
			inExample, margin = true, indentOf(line)
		}
		if trimmed == "" {
			inExample = false
		}
		if inExample {
			// The mark tells a line left of its prompt from the same line at the prompt.
			if indentOf(line) < margin {
				tests.WriteByte(0)
			}
			tests.WriteString(dropIndent(line, margin) + "\n")
		}
	}
	examples := tests.String()
	if strings.Contains(examples, `\`) && strings.ContainsAny(opening.Utf8Text(w.source), "rR") {
		return "raw\n" + examples
	}
	return examples
}

// rustDocTests returns the code blocks of the documentation that the comment node opens.
// The text is empty when there are none, and when node continues documentation or is a plain comment.
func (w *grammarWalk) rustDocTests(node *treesitter.Node) string {
	marker, _ := w.rustDoc(node)
	if marker == "" {
		return ""
	}
	// Comments and attributes may stand between two parts of one item's documentation.
	inRun := func(sibling *treesitter.Node) bool {
		return sibling != nil && (w.isComment(sibling) || slices.Contains(w.grammar.attributes, sibling.Kind()))
	}
	for above := node.PrevSibling(); inRun(above); above = above.PrevSibling() {
		if other, _ := w.rustDoc(above); other == marker {
			return ""
		}
	}
	var lines []string
	for below := node; inRun(below); below = below.NextSibling() {
		if other, text := w.rustDoc(below); other == marker {
			lines = append(lines, text...)
		}
	}
	return markdownCode(lines)
}

// rustDoc returns the node kind of a doc comment's marker, which tells inner from outer documentation,
// and the comment's lines without their decoration.
// The kind is empty for any other node.
func (w *grammarWalk) rustDoc(node *treesitter.Node) (marker string, lines []string) {
	if !w.isComment(node) {
		return "", nil
	}
	text := ""
	for i := range node.ChildCount() {
		switch child := node.Child(i); child.Kind() {
		case "outer_doc_comment_marker", "inner_doc_comment_marker":
			marker = child.Kind()
		case "doc_comment":
			text = child.Utf8Text(w.source)
		}
	}
	lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if node.Kind() == "block_comment" {
		dropStars(lines[1:])
	}
	return marker, lines
}

// dropStars removes the star that opens each line, unless a line that is not blank has none.
func dropStars(lines []string) {
	for _, line := range lines {
		if text := strings.TrimLeft(line, blanks); text != "" && text[0] != '*' {
			return
		}
	}
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimLeft(line, blanks), "*")
	}
}

// markdownCode returns the fenced and the indented code blocks of a Markdown text.
// Each block is marked off from the next, and a fenced one keeps its info string.
// The indentation that all lines share does not change the result.
func markdownCode(lines []string) string {
	margin := -1
	for _, line := range lines {
		if strings.Trim(line, blanks) != "" && (margin < 0 || indentOf(line) < margin) {
			margin = indentOf(line)
		}
	}
	var unindented strings.Builder
	for _, line := range lines {
		unindented.WriteString(dropIndent(strings.TrimSuffix(line, "\r"), margin) + "\n")
	}
	source := []byte(unindented.String())

	var code strings.Builder
	// The walk never returns an error, since its function returns none.
	_ = ast.Walk(docMarkdown.Parser().Parse(text.NewReader(source)), func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		info := ""
		switch block := node.(type) {
		case *ast.FencedCodeBlock:
			if block.Info != nil {
				info = string(block.Info.Segment.Value(source))
			}
		case *ast.CodeBlock:
		default:
			return ast.WalkContinue, nil
		}
		code.WriteString("(code " + info + "\n")
		segments := node.Lines()
		for i := range segments.Len() {
			segment := segments.At(i)
			code.Write(segment.Value(source))
		}
		code.WriteString(")\n")
		return ast.WalkContinue, nil
	})
	return code.String()
}

// indentOf returns the number of blank characters line starts with.
func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, blanks))
}

// dropIndent returns line without its first count blank characters, or without all of them when it has fewer.
func dropIndent(line string, count int) string {
	return line[max(0, min(count, indentOf(line))):]
}
