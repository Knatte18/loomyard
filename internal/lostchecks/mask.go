// mask.go blanks the comments and string contents of a source file, so that a pattern matches code alone.
// It holds the registry of how each test reader kind of the language table writes them and lays out a body.

package lostchecks

import (
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// literal is a comment or a string found in a source: the span to blank, and where the code goes on.
type literal struct {
	from, to, end int
}

// literalReader returns the comment or string that starts at byte at of source, and whether one does.
type literalReader func(source string, at int) (literal, bool)

// syntax is how a language writes comments, strings and the body of a test.
type syntax struct {
	literalAt literalReader
	body      bodyForm
}

// syntaxes holds the syntax of every test reader kind.
var syntaxes = map[langtable.TestReaderKind]syntax{
	langtable.TestReaderGo:         {goLiteralAt, bracedBody},
	langtable.TestReaderCSharp:     {csharpLiteralAt, bracedBody},
	langtable.TestReaderPython:     {pythonLiteralAt, indentedBody},
	langtable.TestReaderTypeScript: {typescriptLiteralAt, callBody},
	langtable.TestReaderRust:       {rustLiteralAt, bracedBody},
}

// mask returns source with every comment and string content blanked.
// Each byte keeps its offset, and every line break and quote stays.
func mask(source string, literalAt literalReader) string {
	masked := []byte(source)
	for at := 0; at < len(source); {
		found, ok := literalAt(source, at)
		if !ok {
			at++
			continue
		}
		for i := found.from; i < found.to; i++ {
			if masked[i] != '\n' {
				masked[i] = ' '
			}
		}
		at = max(found.end, at+1)
	}
	return string(masked)
}

// goLiteralAt reads Go's comments, strings and runes.
func goLiteralAt(source string, at int) (literal, bool) {
	if comment, ok := slashComment(source, at); ok {
		return comment, true
	}
	switch source[at] {
	case '"', '\'':
		return escapedQuote(source, at, false), true
	case '`':
		return contentUntil(source, at+1, "`"), true
	}
	return literal{}, false
}

// csharpLiteralAt reads C#'s comments, characters and strings: plain, verbatim, interpolated and raw.
func csharpLiteralAt(source string, at int) (literal, bool) {
	if comment, ok := slashComment(source, at); ok {
		return comment, true
	}
	switch source[at] {
	case '\'':
		return escapedQuote(source, at, false), true
	case '"':
		prefix := source[len(strings.TrimRight(source[:at], "$@")):at]
		verbatim, interpolated := strings.Contains(prefix, "@"), strings.Contains(prefix, "$")
		quotes := len(source[at:]) - len(strings.TrimLeft(source[at:], `"`))
		if quotes >= 3 && !verbatim {
			return contentUntil(source, at+quotes, strings.Repeat(`"`, quotes)), true
		}
		return csharpQuote(source, at, verbatim, interpolated), true
	}
	return literal{}, false
}

// csharpQuote reads the C# string whose quote is at byte at.
// A hole of an interpolated string may hold strings of its own.
func csharpQuote(source string, at int, verbatim, interpolated bool) literal {
	for i := at + 1; i < len(source); {
		doubled := strings.HasPrefix(source[i+1:], source[i:i+1])
		switch {
		case source[i] == '\\' && !verbatim:
			i += 2
		case source[i] == '"' && verbatim && doubled:
			i += 2
		case source[i] == '"':
			return literal{at + 1, i, i + 1}
		case source[i] == '\n' && !verbatim:
			return literal{at + 1, i, i}
		case source[i] == '{' && interpolated && doubled:
			i += 2
		case source[i] == '{' && interpolated:
			i = holeEnd(source, i+1, csharpLiteralAt)
		default:
			i++
		}
	}
	return literal{at + 1, len(source), len(source)}
}

// pythonLiteralAt reads Python's comments and strings.
// A triple-quoted string is blanked with its quotes, so its last line does not read as code at that indentation.
func pythonLiteralAt(source string, at int) (literal, bool) {
	switch quote := source[at]; quote {
	case '#':
		return lineComment(source, at), true
	case '"', '\'':
		triple := strings.Repeat(string(quote), 3)
		if !strings.HasPrefix(source[at:], triple) {
			return escapedQuote(source, at, false), true
		}
		for i := at + len(triple); i < len(source); i++ {
			if source[i] == '\\' {
				i++
			} else if strings.HasPrefix(source[i:], triple) {
				return literal{at, i + len(triple), i + len(triple)}, true
			}
		}
		return literal{at, len(source), len(source)}, true
	}
	return literal{}, false
}

// typescriptLiteralAt reads TypeScript's comments, strings, template strings and regular expressions.
func typescriptLiteralAt(source string, at int) (literal, bool) {
	if comment, ok := slashComment(source, at); ok {
		return comment, true
	}
	switch source[at] {
	case '"', '\'':
		// A quote its line does not close is an apostrophe in JSX text, which opens no string.
		quoted := escapedQuote(source, at, false)
		return quoted, quoted.end != quoted.to
	case '`':
		return templateString(source, at), true
	case '/':
		if regexMayStart(source[:at]) {
			return regexLiteral(source, at)
		}
	}
	return literal{}, false
}

// templateString reads the template string whose backquote is at byte at.
// A hole of it may hold strings of its own.
func templateString(source string, at int) literal {
	for i := at + 1; i < len(source); {
		switch {
		case source[i] == '\\':
			i += 2
		case source[i] == '`':
			return literal{at + 1, i, i + 1}
		case strings.HasPrefix(source[i:], "${"):
			i = holeEnd(source, i+2, typescriptLiteralAt)
		default:
			i++
		}
	}
	return literal{at + 1, len(source), len(source)}
}

// regexMayStart reports whether a slash right after before opens a regular expression rather than divides.
func regexMayStart(before string) bool {
	before = strings.TrimRight(before, " \t\r\n")
	if before == "" || strings.ContainsRune("(,=:[!&|?{;", rune(before[len(before)-1])) || strings.HasSuffix(before, "=>") {
		return true
	}
	return strings.HasSuffix(before, "return")
}

// regexLiteral reads the regular expression whose slash is at byte at, and reports whether it closes on its line.
func regexLiteral(source string, at int) (literal, bool) {
	inClass := false
	for i := at + 1; i < len(source) && source[i] != '\n'; i++ {
		switch source[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				return literal{at + 1, i, i + 1}, true
			}
		}
	}
	return literal{}, false
}

// rustLiteralAt reads Rust's comments, which nest, its strings, plain and raw, and its characters.
func rustLiteralAt(source string, at int) (literal, bool) {
	switch {
	case strings.HasPrefix(source[at:], "//"):
		return lineComment(source, at), true
	case strings.HasPrefix(source[at:], "/*"):
		return nestedComment(source, at), true
	case source[at] == '"':
		opening := strings.TrimRight(source[:at], "#")
		hashes := source[len(opening):at]
		if name := opening[len(strings.TrimRight(opening, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_")):]; name == "r" || name == "br" || name == "cr" {
			return contentUntil(source, at+1, `"`+hashes), true
		}
		return escapedQuote(source, at, true), true
	case source[at] == '\'':
		if strings.HasPrefix(source[at+1:], `\`) {
			return escapedQuote(source, at, false), true
		}
		// A quote that closes no character opens a lifetime.
		_, size := utf8.DecodeRuneInString(source[at+1:])
		if strings.HasPrefix(source[at+1+size:], "'") {
			return literal{at + 1, at + 1 + size, at + 2 + size}, true
		}
	}
	return literal{}, false
}

// slashComment reads a // or /* */ comment that starts at byte at, and reports whether one does.
func slashComment(source string, at int) (literal, bool) {
	switch {
	case strings.HasPrefix(source[at:], "//"):
		return lineComment(source, at), true
	case strings.HasPrefix(source[at:], "/*"):
		comment := contentUntil(source, at+2, "*/")
		return literal{at, comment.end, comment.end}, true
	}
	return literal{}, false
}

// lineComment returns the rest of the line from byte at.
func lineComment(source string, at int) literal {
	end := len(source)
	if cut := strings.IndexByte(source[at:], '\n'); cut >= 0 {
		end = at + cut
	}
	return literal{at, end, end}
}

// nestedComment returns the /* */ comment at byte at, with the comments inside it.
func nestedComment(source string, at int) literal {
	depth := 0
	for i := at; i < len(source); {
		switch {
		case strings.HasPrefix(source[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(source[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return literal{at, i, i}
			}
		default:
			i++
		}
	}
	return literal{at, len(source), len(source)}
}

// contentUntil returns the content from byte from to the next closing, or to the end of source without one.
func contentUntil(source string, from int, closing string) literal {
	if cut := strings.Index(source[from:], closing); cut >= 0 {
		return literal{from, from + cut, from + cut + len(closing)}
	}
	return literal{from, len(source), len(source)}
}

// escapedQuote reads the string whose quote is at byte at and in which a backslash escapes.
// Unless it is multiline, it ends at the line's end at the latest.
func escapedQuote(source string, at int, multiline bool) literal {
	for i := at + 1; i < len(source); i++ {
		switch {
		case source[i] == '\\':
			i++
		case source[i] == source[at]:
			return literal{at + 1, i, i + 1}
		case source[i] == '\n' && !multiline:
			return literal{at + 1, i, i}
		}
	}
	return literal{at + 1, len(source), len(source)}
}

// holeEnd returns the byte after the brace that closes the hole of an interpolated string, whose code starts at byte at.
func holeEnd(source string, at int, literalAt literalReader) int {
	depth := 0
	for at < len(source) {
		if inner, ok := literalAt(source, at); ok {
			at = max(inner.end, at+1)
			continue
		}
		switch source[at] {
		case '{':
			depth++
		case '}':
			if depth == 0 {
				return at + 1
			}
			depth--
		}
		at++
	}
	return len(source)
}
