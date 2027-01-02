// csharp_directives.go tells which C# `#if` branches a declaration stands in.
// It reads the directive lines, since the text between them need not parse as C#.
// Comments and literals are read only to be skipped.

package planglyph

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/quarry/quarry"
)

// csharpDirectiveOrText matches a C# directive line and captures its keyword.
// It also matches a comment or a literal, which may hold a line that only looks like a directive.
// Of a raw string it matches the opening quotes alone.
// It knows LF as the one line end.
var csharpDirectiveOrText = regexp.MustCompile(`(?m)^[ \t\x{FEFF}]*#[ \t]*([a-z]*).*$` +
	// Comments.
	`|/\*(?s:.*?)\*/|//.*$` +
	// Raw, verbatim, ordinary string and character literals.
	`|"{3,}|@\$*"(?:[^"]|"")*"|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'`)

// csharpDirectivesAndText returns source with every C# line end readable as one LF, each byte offset kept,
// and the submatch indices in it of every directive line, comment and literal, in order.
// A raw string spans up to its closing quotes.
func csharpDirectivesAndText(source []byte) (lines []byte, matches [][]int) {
	lines = withLFLineEnds(source)
	for next := 0; next < len(lines); {
		match := csharpDirectiveOrText.FindSubmatchIndex(lines[next:])
		if match == nil {
			break
		}
		for i := range match {
			if match[i] >= 0 {
				match[i] += next
			}
		}
		// A search from past a literal takes that offset for the start of a line, so a directive there is none.
		// The search goes on past its `#`, since a comment or a literal may open later on the line.
		if match[2] >= 0 && match[0] > 0 && lines[match[0]-1] != '\n' {
			next = match[0] + bytes.IndexByte(lines[match[0]:], '#') + 1
			continue
		}
		next = match[1]
		if quotes := lines[match[0]:match[1]]; bytes.HasPrefix(quotes, []byte(`"""`)) {
			if closing := bytes.Index(lines[next:], quotes); closing >= 0 {
				next += closing + len(quotes)
				match[1] = next
			}
		}
		matches = append(matches, match)
	}
	return lines, matches
}

// withLFLineEnds returns a copy of source in which a CR with no LF after it, U+0085, U+2028 and U+2029 are each an LF.
// Spaces fill the further bytes of a longer one.
func withLFLineEnds(source []byte) []byte {
	lines := bytes.Clone(source)
	for i := 0; i < len(lines); {
		r, size := utf8.DecodeRune(lines[i:])
		loneCR := r == '\r' && (i+1 == len(lines) || lines[i+1] != '\n')
		if loneCR || r == '\u0085' || r == '\u2028' || r == '\u2029' {
			lines[i] = '\n'
			for j := i + 1; j < i+size; j++ {
				lines[j] = ' '
			}
		}
		i += size
	}
	return lines
}

// csharpBranchesAround returns the `#if` branches of source that hold the whole declaration of symbol, innermost first.
func csharpBranchesAround(source []byte, symbol quarry.Symbol) []branch {
	first := csharpBranchesAt(source, symbol.DeclStart)
	last := csharpBranchesAt(source, symbol.DeclEnd)
	shared := 0
	for shared < min(len(first), len(last)) && first[shared] == last[shared] {
		shared++
	}
	around := first[:shared]
	slices.Reverse(around)
	return around
}

// csharpBranchesAt returns the `#if` branches of source that the byte offset at stands in, outermost first.
func csharpBranchesAt(source []byte, at int) []branch {
	var open []branch
	source, matches := csharpDirectivesAndText(source)
	for _, match := range matches {
		start := match[0]
		if start >= at {
			break
		}
		// A comment or a literal captures no keyword.
		if match[2] == -1 {
			continue
		}
		keyword := string(source[match[2]:match[3]])
		line := bytes.Count(source[:start], []byte("\n")) + 1
		header := fmt.Sprintf("`%s` at line %d", strings.TrimSpace(string(source[start:match[1]])), line)
		innermost := len(open) - 1
		switch {
		case keyword == "if":
			open = append(open, branch{statement: uint(start), statementKind: keyword, header: header})
		case len(open) == 0:
		case keyword == "endif":
			open = open[:innermost]
		case keyword == "elif" || keyword == "else":
			open[innermost].clause, open[innermost].clauseKind, open[innermost].header = uint(start), keyword, header
		}
	}
	return open
}
