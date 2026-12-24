// rust_attributes.go finds where the leading outer attributes and the visibility of a Rust declaration head end.

package planglyph

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// rustAttributesEnd returns the offset in head past its leading outer attributes and the comments among them.
// It is len(head) when an attribute or comment never closes.
func rustAttributesEnd(head string) int {
	at := 0
	for {
		at = skipRustSpaceAndComments(head, at)
		if !strings.HasPrefix(head[at:], "#[") {
			return at
		}
		at = skipRustAttribute(head, at+1)
	}
}

// rustVisibilityEnd returns the offset in head past the restricted visibility, such as `pub(in a::b)`, that opens at at.
// It returns at when none opens there;
// a bare `pub` holds no path and is not skipped.
func rustVisibilityEnd(head string, at int) int {
	if !strings.HasPrefix(head[at:], "pub") {
		return at
	}
	group := skipRustSpaceAndComments(head, at+len("pub"))
	if !strings.HasPrefix(head[group:], "(") {
		return at
	}
	// The group holds a keyword or a path, so no parenthesis nests in it.
	return skipPast(head, group+1, ")")
}

// skipRustSpaceAndComments returns the offset past the whitespace and comments that start at at.
func skipRustSpaceAndComments(source string, at int) int {
	for at < len(source) {
		r, size := utf8.DecodeRuneInString(source[at:])
		switch {
		case unicode.IsSpace(r):
			at += size
		case strings.HasPrefix(source[at:], "//"):
			at = skipPast(source, at+2, "\n")
		case strings.HasPrefix(source[at:], "/*"):
			at = skipRustBlockComment(source, at)
		default:
			return at
		}
	}
	return at
}

// skipRustBlockComment returns the offset past the block comment whose `/*` stands at at.
// Block comments nest, so it ends at the `*/` that balances that `/*`.
func skipRustBlockComment(source string, at int) int {
	depth := 0
	for at < len(source) {
		switch {
		case strings.HasPrefix(source[at:], "/*"):
			depth++
			at += 2
		case strings.HasPrefix(source[at:], "*/"):
			depth--
			at += 2
			if depth == 0 {
				return at
			}
		default:
			at++
		}
	}
	return len(source)
}

// skipRustAttribute returns the offset past the `]` that balances the `[` at at.
// Brackets in strings, character literals and comments do not count.
func skipRustAttribute(source string, at int) int {
	depth := 0
	for at < len(source) {
		at = skipRustSpaceAndComments(source, at)
		if at == len(source) {
			break
		}
		switch source[at] {
		case '"':
			at = skipRustString(source, at)
		case '\'':
			at = skipRustQuote(source, at)
		case '[':
			depth++
			at++
		case ']':
			depth--
			at++
			if depth == 0 {
				return at
			}
		default:
			at++
		}
	}
	return len(source)
}

// skipRustString returns the offset past the string literal whose opening quote stands at at.
// A raw string opens with `r` and any number of `#` before the quote.
// It has no escapes and closes at a quote followed by as many `#`.
// In any other string a backslash escapes the next byte.
func skipRustString(source string, at int) int {
	hashes := 0
	for at-hashes > 0 && source[at-hashes-1] == '#' {
		hashes++
	}
	if at-hashes > 0 && source[at-hashes-1] == 'r' {
		return skipPast(source, at+1, `"`+strings.Repeat("#", hashes))
	}
	for at++; at < len(source); at++ {
		switch source[at] {
		case '\\':
			at++
		case '"':
			return at + 1
		}
	}
	return len(source)
}

// skipRustQuote returns the offset past the character literal that opens at at.
// A lifetime opens with the same `'` and closes nothing, so for one it returns the offset past the `'` alone.
func skipRustQuote(source string, at int) int {
	next := at + 1
	if strings.HasPrefix(source[next:], `\`) {
		return skipPast(source, min(next+2, len(source)), "'")
	}
	_, size := utf8.DecodeRuneInString(source[next:])
	if strings.HasPrefix(source[next+size:], "'") {
		return next + size + 1
	}
	return next
}
