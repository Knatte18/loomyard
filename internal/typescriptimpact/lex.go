// lex.go reads the module specifiers of a TypeScript source through a lexer that drops comments and literals.

package typescriptimpact

import "bytes"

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

// lex returns the tokens of source, a leading `#!` line skipped.
// An unterminated string or regular expression runs to the end of its line.
// The opening of an unterminated template or block comment is punctuation, and what follows it is code.
func lex(source []byte) []token {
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
		for l.pos < len(l.source) && isNamePart(l.source[l.pos]) {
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

// skipLine moves the lexer to the newline that ends its line.
func (l *lexer) skipLine() {
	if end := bytes.IndexByte(l.source[l.pos:], '\n'); end >= 0 {
		l.pos += end
	} else {
		l.pos = len(l.source)
	}
}

// readString reads the string literal that opens with quote at the lexer's position and returns its value.
// An escaped character stands for itself, which keeps every specifier a path spells.
func (l *lexer) readString(quote byte) string {
	var value []byte
	for l.pos++; l.pos < len(l.source); l.pos++ {
		switch c := l.source[l.pos]; c {
		case quote:
			l.pos++
			return string(value)
		case '\n':
			return string(value)
		case '\\':
			l.pos++
			if l.pos < len(l.source) {
				value = append(value, l.source[l.pos])
			}
		default:
			value = append(value, c)
		}
	}
	return string(value)
}

// readTemplate reads template text from the lexer's position, just past a backtick or a substitution's closing brace.
// It stops past the closing backtick, emitting a closed token, or past a `${`, emitting that and opening a substitution.
// A closed token of kind tokenTemplate holds the text read, an escaped character standing for itself.
// With neither before the end of the source, it emits a backtick as punctuation and stays where it started.
func (l *lexer) readTemplate(closed tokenKind) {
	start := l.pos
	var value []byte
	for ; l.pos < len(l.source); l.pos++ {
		switch c := l.source[l.pos]; c {
		case '\\':
			l.pos++
			if l.pos < len(l.source) {
				value = append(value, l.source[l.pos])
			}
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
		case '\n':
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

// specifiers returns the module specifiers source imports, in source order.
// They are the string literals after `from` in an import or export statement and after a side-effect `import`.
// They are also the lone argument of an `import(...)` or `require(...)` call.
// That argument is a string literal or a template literal with no substitution.
// A property access such as `obj.require(...)` imports nothing.
func specifiers(source []byte) []string {
	tokens := lex(source)
	at := func(i int) token {
		if i < len(tokens) {
			return tokens[i]
		}
		return token{kind: tokenValue}
	}
	isPunct := func(i int, text string) bool {
		return at(i).kind == tokenPunct && at(i).text == text
	}
	var found []string
	// inStatement is set inside an import or export statement, whose `from` names a specifier.
	inStatement := false
	for i, current := range tokens {
		switch {
		case isPunct(i, ";"):
			inStatement = false
		// A dot that follows another ends a spread, which is no property access.
		case current.kind != tokenName || i > 0 && isPunct(i-1, ".") && !(i > 1 && isPunct(i-2, ".")):
		case current.text == "import" && at(i+1).kind == tokenString:
			found = append(found, at(i+1).text)
		case (current.text == "import" || current.text == "require") && isPunct(i+1, "(") && (at(i+2).kind == tokenString || at(i+2).kind == tokenTemplate) &&
			(isPunct(i+3, ")") || isPunct(i+3, ",")):
			found = append(found, at(i+2).text)
		case current.text == "import" && !isPunct(i+1, "(") && !isPunct(i+1, ".") || current.text == "export":
			inStatement = true
		case current.text == "from" && inStatement && at(i+1).kind == tokenString:
			found = append(found, at(i+1).text)
			inStatement = false
		}
	}
	return found
}
