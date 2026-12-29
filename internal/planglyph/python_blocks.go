// python_blocks.go tells whether a moved Python declaration fits the block it leaves and the block it lands in.
// It reads the blocks from the indentation of each logical line.

package planglyph

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/linemove"
)

// pythonAwait matches the keyword that only an async function may hold.
var pythonAwait = regexp.MustCompile(`\bawait\b`)

// pythonStatement is one logical line of a Python text: a statement, or the header of a compound one.
type pythonStatement struct {
	// first and last are the 1-based physical lines it spans.
	first, last int
	// indent is the white space before it.
	indent string
	// keyword is the word it opens with, or async and the word after it, such as "async def".
	// It is "@" for a decorator, and empty when the statement opens with another character.
	keyword string
}

// pythonOpeningWord returns the keyword of the logical line code opens with.
func pythonOpeningWord(code string) string {
	if code[0] == '@' {
		return "@"
	}
	end := strings.IndexFunc(code, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if end < 0 {
		return code
	}
	if code[:end] == "async" {
		if rest := strings.TrimLeft(code[end:], " \t"); rest != "" {
			return "async " + pythonOpeningWord(rest)
		}
	}
	return code[:end]
}

// pythonStatements returns the logical lines of source in order.
// Blank lines and comment lines are none.
func pythonStatements(source string) []pythonStatement {
	source = strings.TrimPrefix(source, linemove.ByteOrderMark)
	var statements []pythonStatement
	line := 1
	for source != "" {
		code := strings.TrimLeft(source, " \t\f")
		indent := source[:len(source)-len(code)]
		end := len(indent) + pythonStatementEnd(code)
		breaks := strings.Count(source[:end], "\n")
		if code != "" && !strings.ContainsRune("#\r\n", rune(code[0])) {
			last := line + breaks
			if source[end-1] == '\n' {
				last--
			}
			statements = append(statements, pythonStatement{first: line, last: last, indent: indent, keyword: pythonOpeningWord(code)})
		}
		line += breaks
		source = source[end:]
	}
	return statements
}

// pythonStatementEnd returns the offset past the line break that ends the logical line code opens with.
// A break in brackets, in a triple-quoted string or after a backslash does not end it.
func pythonStatementEnd(code string) int {
	depth := 0
	for at := 0; at < len(code); {
		switch code[at] {
		case '#':
			comment := strings.IndexByte(code[at:], '\n')
			if comment < 0 {
				return len(code)
			}
			at += comment
			continue
		case '\\':
			at = skipPythonEscape(code, at)
			continue
		case '\'', '"':
			at = skipPythonString(code, at)
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '\n':
			if depth <= 0 {
				return at + 1
			}
		}
		at++
	}
	return len(code)
}

// skipPythonSpaceAndComments returns the offset of the first byte of code at or after at.
func skipPythonSpaceAndComments(source string, at int) int {
	for {
		at = len(source) - len(strings.TrimLeftFunc(source[at:], unicode.IsSpace))
		if !strings.HasPrefix(source[at:], "#") {
			return at
		}
		at = skipPast(source, at, "\n")
	}
}

// skipPythonEscape returns the offset past the backslash at at and the character or line break after it.
func skipPythonEscape(code string, at int) int {
	if strings.HasPrefix(code[at+1:], "\r\n") {
		return at + 3
	}
	return min(at+2, len(code))
}

// skipPythonString returns the offset past the string literal whose opening quote stands at at.
// A string of single quotes that never closes ends at its line's break.
func skipPythonString(code string, at int) int {
	quote := code[at : at+1]
	if triple := strings.Repeat(quote, 3); strings.HasPrefix(code[at:], triple) {
		quote = triple
	}
	for at += len(quote); at < len(code); {
		switch {
		case code[at] == '\\':
			at = skipPythonEscape(code, at)
		case strings.HasPrefix(code[at:], quote):
			return at + len(quote)
		case code[at] == '\n' && len(quote) == 1:
			return at
		default:
			at++
		}
	}
	return len(code)
}

// pythonBlockHeader returns the index of the header whose block holds a statement placed among statements.
// The placed statement stands after the first count of them and is indented by indent.
// The index is -1 for a statement of the module itself.
func pythonBlockHeader(statements []pythonStatement, count int, indent string) int {
	for index := count - 1; index >= 0; index-- {
		if len(statements[index].indent) < len(indent) {
			return index
		}
	}
	return -1
}

// pythonBlockKeyword returns the keyword of the header at index in statements, empty for the module.
func pythonBlockKeyword(statements []pythonStatement, index int) string {
	if index < 0 {
		return ""
	}
	return statements[index].keyword
}

// pythonCheckMove returns an error when the moved declaration lands in no block of the kind it comes from.
// It also returns one when the declaration would part a statement from its clause or decorator.
// So does a declaration that is the only statement of its block.
func pythonCheckMove(move DeclarationMove) error {
	var remaining []pythonStatement
	var indent string
	before := 0
	// headEnd is the last line of the declaration's own def or class line, decorators before it.
	headEnd := 0
	for _, statement := range pythonStatements(string(move.Source)) {
		switch {
		case statement.last < move.Symbol.Start:
			before++
			remaining = append(remaining, statement)
		case statement.first > move.Symbol.End:
			remaining = append(remaining, statement)
		case statement.first == move.Symbol.Start:
			indent = statement.indent
		}
		if headEnd == 0 && statement.first >= move.Symbol.Start && statement.keyword != "@" {
			headEnd = statement.last
		}
	}
	header := pythonBlockHeader(remaining, before, indent)
	keyword := pythonBlockKeyword(remaining, header)
	// Only a declaration whose own head awaits needs an async block around it.
	head := strings.SplitAfter(string(move.Source), "\n")[move.Symbol.Start-1 : headEnd]
	if !pythonAwait.MatchString(strings.Join(head, "")) {
		keyword = strings.TrimPrefix(keyword, "async ")
	}

	destination := remaining
	if !move.Within {
		destination = pythonStatements(string(move.Destination))
	}
	if !pythonBlockAccepts(destination, move.At, indent, keyword) {
		return errors.New("it does not fit the destination at its indentation, and a move keeps it; " +
			"give a line in a block of the same kind and indentation, not before a clause such as except " +
			"or after a decorator, or move it by path:start-end and indent it with an edit")
	}

	leavesHeader := header >= 0 && header == before-1
	if leavesHeader && (before == len(remaining) || len(remaining[before].indent) <= len(remaining[header].indent)) {
		return errors.New("it is the only statement of the block around it, which does not parse when empty; " +
			"add another statement there first, such as pass")
	}
	return nil
}

// pythonBlockAccepts reports whether a statement put before line at joins a block of the kind keyword names.
// A header opens such a block with keyword, or with async and keyword.
// The statement is indented by indent.
// Every one of statements must stay in its own block and keep its clauses and decorators.
// at may be linemove.Append.
func pythonBlockAccepts(statements []pythonStatement, at int, indent, keyword string) bool {
	if at == linemove.Append {
		at = math.MaxInt
	}
	before := 0
	for before < len(statements) && statements[before].first < at {
		before++
	}
	if before > 0 && statements[before-1].last >= at {
		return false
	}
	if before < len(statements) && len(statements[before].indent) > len(indent) {
		return false
	}
	// A clause continues the statement above it, and a decorator belongs to the definition below it.
	if before < len(statements) && statements[before].indent == indent {
		switch statements[before].keyword {
		case "else", "elif", "except", "finally":
			return false
		}
	}
	if before > 0 && statements[before-1].keyword == "@" {
		return false
	}
	header := pythonBlockHeader(statements, before, indent)
	if found := pythonBlockKeyword(statements, header); found != keyword && found != "async "+keyword {
		return false
	}
	if header < 0 {
		return indent == ""
	}
	// The first statement after a header sets its block's indentation, whichever side of the destination it is on.
	return header+1 < len(statements) && statements[header+1].indent == indent
}
