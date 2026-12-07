// typescript_decorators.go finds where the leading decorators of a TypeScript declaration head end.

package planglyph

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// exportBeforeDecorator matches the export keywords that may stand before a declaration's decorator.
// A member may itself be named export, so the keyword counts only when a decorator follows it.
var exportBeforeDecorator = regexp.MustCompile(`^export\s+(default\s+)?@`)

// typeScriptDecoratorsEnd returns the offset in head past its leading decorators and the comments among them.
// It is len(head) when a decorator or comment never closes.
func typeScriptDecoratorsEnd(head string) int {
	at := 0
	for {
		at = skipTypeScriptTrivia(head, at)
		if keywords := exportBeforeDecorator.FindString(head[at:]); keywords != "" {
			at += len(keywords) - 1
		}
		if !strings.HasPrefix(head[at:], "@") {
			return at
		}
		at = skipTypeScriptDecorator(head, at)
	}
}

// skipTypeScriptTrivia returns the offset of the first byte at or after at that is neither whitespace nor in a comment.
func skipTypeScriptTrivia(source string, at int) int {
	for at < len(source) {
		r, size := utf8.DecodeRuneInString(source[at:])
		switch {
		case unicode.IsSpace(r):
			at += size
		case strings.HasPrefix(source[at:], "//"):
			at = skipPast(source, at+2, "\n")
		case strings.HasPrefix(source[at:], "/*"):
			at = skipPast(source, at+2, "*/")
		default:
			return at
		}
	}
	return at
}

// skipPast returns the offset past the first end at or after from, or len(source) when there is none.
func skipPast(source string, from int, end string) int {
	found := strings.Index(source[from:], end)
	if found == -1 {
		return len(source)
	}
	return from + found + len(end)
}

// skipTypeScriptDecorator returns the offset past the decorator whose `@` stands at at:
// its dotted name, then any type argument and argument lists.
// The `@(expression)` form has an empty name.
func skipTypeScriptDecorator(source string, at int) int {
	at++
	for at < len(source) {
		r, size := utf8.DecodeRuneInString(source[at:])
		if r != '.' && !isIdentifierRune(r) {
			break
		}
		at += size
	}
	for {
		next := skipTypeScriptTrivia(source, at)
		switch {
		case strings.HasPrefix(source[next:], "("):
			at = skipTypeScriptList(source, next, '(', ')')
		case strings.HasPrefix(source[next:], "<"):
			at = skipTypeScriptList(source, next, '<', '>')
		default:
			return at
		}
	}
}

// skipTypeScriptList returns the offset past the closing byte that balances the opening byte at at.
// Bytes in strings, regular expressions and comments do not count.
func skipTypeScriptList(source string, at int, opening, closing byte) int {
	depth := 0
	// previous is the last byte of code read, which tells a regular expression's `/` from a division.
	var previous byte
	for at < len(source) {
		at = skipTypeScriptTrivia(source, at)
		if at == len(source) {
			break
		}
		current := source[at]
		switch {
		case current == '\'' || current == '"' || current == '`':
			at = skipTypeScriptLiteral(source, at, current)
		case current == '/' && strings.IndexByte("(,=:[!&|?{;+-*%<>~^", previous) >= 0:
			at = skipTypeScriptLiteral(source, at, current)
		case strings.HasPrefix(source[at:], "=>"):
			// An arrow's `>` closes no type argument list.
			at += 2
			current = '>'
		default:
			at++
			switch current {
			case opening:
				depth++
			case closing:
				depth--
				if depth == 0 {
					return at
				}
			}
		}
		previous = current
	}
	return len(source)
}

// skipTypeScriptLiteral returns the offset past the string or regular expression that end opens at at.
// A backslash escapes the next byte, and a `/` inside a regular expression's character class does not close it.
func skipTypeScriptLiteral(source string, at int, end byte) int {
	inClass := false
	for at++; at < len(source); at++ {
		switch current := source[at]; {
		case current == '\\':
			at++
		case end == '/' && current == '[':
			inClass = true
		case end == '/' && current == ']':
			inClass = false
		case current == end && !inClass:
			return at + 1
		}
	}
	return len(source)
}
