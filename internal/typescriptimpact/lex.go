// lex.go splits a TypeScript source into tokens, its comments dropped.

package typescriptimpact

import (
	"bytes"
	"unicode/utf8"
)

// tokenKind is the kind of one lexed token.
type tokenKind int

const (
	// tokenName is an identifier or a keyword.
	tokenName tokenKind = iota
	// tokenString is a string literal, its text the literal's value.
	tokenString
	// tokenPunct is one punctuation character, or the `${` that opens a template substitution.
	tokenPunct
	// tokenValue is a number, regular expression or substituted template literal, its text dropped.
	tokenValue
	// tokenTemplate is a template literal with no substitution, its text the literal's value.
	tokenTemplate
)

// token is one lexed token.
type token struct {
	kind tokenKind
	text string
}

// separatorBytes is the length in UTF-8 of U+2028 and of U+2029.
const separatorBytes = 3

// regexKeywords are the keywords after which a `/` opens a regular expression rather than divides.
var regexKeywords = []string{"return", "typeof", "instanceof", "in", "of", "new", "delete", "void", "throw", "case", "do", "else", "yield", "await"}

// lexer splits a source into tokens.
type lexer struct {
	source []byte
	pos    int
	tokens []token
	// openBraces holds, for each open template substitution, the braces opened inside it and not yet closed.
	openBraces []int
}

// lex returns the tokens of source, a leading byte order mark and a `#!` line after it skipped.
// An unterminated string or regular expression runs to the end of its line.
// The opening of an unterminated template or block comment is punctuation, and what follows it is code.
func lex(source []byte) []token {
	source = bytes.TrimPrefix(source, utf8BOM)
	l := &lexer{source: source}
	if bytes.HasPrefix(source, []byte("#!")) {
		l.skipLine()
	}
	for l.pos < len(l.source) {
		l.next()
	}
	return l.tokens
}

// next lexes the token at the lexer's position, or skips the whitespace or comment there.
func (l *lexer) next() {
	c := l.source[l.pos]
	switch {
	case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
		l.pos++
	case l.atSeparator():
		l.pos += separatorBytes
	case c == '/' && l.at(1) == '/':
		l.skipLine()
	case c == '/' && l.at(1) == '*':
		if end := bytes.Index(l.source[l.pos+2:], []byte("*/")); end >= 0 {
			l.pos += 2 + end + 2
		} else {
			l.pos++
			l.emit(tokenPunct, "/")
		}
	case c == '\'' || c == '"':
		l.emit(tokenString, l.readString(c))
	case c == '`':
		l.pos++
		l.readTemplate(tokenTemplate)
	case c == '/' && l.regexAllowed():
		l.skipRegex()
		l.emit(tokenValue, "")
	case isNameStart(c):
		start := l.pos
		for l.pos < len(l.source) && isNamePart(l.source[l.pos]) && !l.atSeparator() {
			l.pos++
		}
		l.emit(tokenName, string(l.source[start:l.pos]))
	case c >= '0' && c <= '9':
		for l.pos < len(l.source) && (isNamePart(l.source[l.pos]) || l.source[l.pos] == '.') {
			l.pos++
		}
		l.emit(tokenValue, "")
	case c == '{':
		if open := len(l.openBraces); open > 0 {
			l.openBraces[open-1]++
		}
		l.pos++
		l.emit(tokenPunct, "{")
	case c == '}' && len(l.openBraces) > 0 && l.openBraces[len(l.openBraces)-1] == 0:
		l.openBraces = l.openBraces[:len(l.openBraces)-1]
		l.pos++
		l.readTemplate(tokenValue)
	case c == '}':
		if open := len(l.openBraces); open > 0 {
			l.openBraces[open-1]--
		}
		l.pos++
		l.emit(tokenPunct, "}")
	default:
		l.pos++
		l.emit(tokenPunct, string(c))
	}
}

// at returns the byte offset bytes past the lexer's position, or 0 past the end of the source.
func (l *lexer) at(offset int) byte {
	if l.pos+offset < len(l.source) {
		return l.source[l.pos+offset]
	}
	return 0
}

// emit appends a token.
func (l *lexer) emit(kind tokenKind, text string) {
	l.tokens = append(l.tokens, token{kind: kind, text: text})
}

// atSeparator reports whether U+2028 or U+2029, which end a line, stands at the lexer's position.
func (l *lexer) atSeparator() bool {
	r, _ := utf8.DecodeRune(l.source[l.pos:])
	return r == '\u2028' || r == '\u2029'
}

// skipLine moves the lexer to the LF, CR, U+2028 or U+2029 that ends its line.
func (l *lexer) skipLine() {
	if end := bytes.IndexAny(l.source[l.pos:], "\n\r\u2028\u2029"); end >= 0 {
		l.pos += end
	} else {
		l.pos = len(l.source)
	}
}

// readString reads the string literal that opens with quote at the lexer's position and returns its value.
// An escaped character stands for itself, which keeps every specifier a path spells, and an escaped line end for nothing.
func (l *lexer) readString(quote byte) string {
	var value []byte
	for l.pos++; l.pos < len(l.source); l.pos++ {
		switch c := l.source[l.pos]; c {
		case quote:
			l.pos++
			return string(value)
		case '\n', '\r':
			return string(value)
		case '\\':
			value = append(value, l.readEscape()...)
		default:
			value = append(value, c)
		}
	}
	return string(value)
}

// readEscape moves the lexer from a backslash to the last byte of what it escapes, and returns the text that stands for.
// That is the escaped byte itself, and nothing for a line end, which a CRLF pair is one of.
func (l *lexer) readEscape() []byte {
	l.pos++
	switch {
	case l.pos >= len(l.source):
		return nil
	case l.source[l.pos] == '\r' && l.at(1) == '\n':
		l.pos++
		return nil
	case l.source[l.pos] == '\n' || l.source[l.pos] == '\r':
		return nil
	}
	return l.source[l.pos : l.pos+1]
}

// readTemplate reads template text from the lexer's position, just past a backtick or a substitution's closing brace.
// It stops past the closing backtick, emitting a closed token, or past a `${`, emitting that and opening a substitution.
// A closed token of kind tokenTemplate holds the text read.
// An escaped character stands for itself there, and an escaped line end for nothing.
// With neither before the end of the source, it emits a backtick as punctuation and stays where it started.
func (l *lexer) readTemplate(closed tokenKind) {
	start := l.pos
	var value []byte
	for ; l.pos < len(l.source); l.pos++ {
		switch c := l.source[l.pos]; c {
		case '\\':
			value = append(value, l.readEscape()...)
		case '`':
			l.pos++
			text := ""
			if closed == tokenTemplate {
				text = string(value)
			}
			l.emit(closed, text)
			return
		case '$':
			if l.at(1) == '{' {
				l.pos += 2
				l.openBraces = append(l.openBraces, 0)
				l.emit(tokenPunct, "${")
				return
			}
			value = append(value, c)
		default:
			value = append(value, c)
		}
	}
	l.pos = start
	l.emit(tokenPunct, "`")
}

// regexAllowed reports whether a `/` at the lexer's position opens a regular expression, judged by the token before it.
// After a value, a name other than a keyword that takes an operand, or a closing bracket, it divides.
// After a `<` it is the `/` of a JSX closing tag, which opens none either.
func (l *lexer) regexAllowed() bool {
	if len(l.tokens) == 0 {
		return true
	}
	previous := l.tokens[len(l.tokens)-1]
	switch previous.kind {
	case tokenName:
		return isOneOf(previous.text, regexKeywords)
	case tokenPunct:
		return !isOneOf(previous.text, []string{")", "]", "}", "<"})
	}
	return false
}

// skipRegex moves the lexer past the regular expression literal at its position, flags included.
func (l *lexer) skipRegex() {
	inClass := false
	for l.pos++; l.pos < len(l.source); l.pos++ {
		switch l.source[l.pos] {
		case '\\':
			l.pos++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '\n', '\r':
			return
		case '/':
			if !inClass {
				l.pos++
				for l.pos < len(l.source) && isNamePart(l.source[l.pos]) {
					l.pos++
				}
				return
			}
		}
	}
}

// isNameStart reports whether c opens an identifier, a private name or a non-ASCII identifier included.
func isNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c == '#' || c >= 0x80
}

// isNamePart reports whether c continues an identifier.
func isNamePart(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9'
}

// isOneOf reports whether text is one of options.
func isOneOf(text string, options []string) bool {
	for _, option := range options {
		if text == option {
			return true
		}
	}
	return false
}
