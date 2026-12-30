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

	"github.com/Knatte18/quarry/quarry"
)

// csharpDirectiveOrText matches a C# directive line and captures its keyword.
// It also matches a comment or a literal, which may hold a line that only looks like a directive.
var csharpDirectiveOrText = regexp.MustCompile(`(?m)^[ \t\x{FEFF}]*#[ \t]*([a-z]*).*$` +
	// Comments.
	`|/\*(?s:.*?)\*/|//.*$` +
	// Raw, verbatim, ordinary string and character literals.
	`|""""(?s:.*?)""""|"""(?s:.*?)"""|@\$*"(?:[^"]|"")*"|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'`)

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
	for _, match := range csharpDirectiveOrText.FindAllSubmatchIndex(source, -1) {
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
