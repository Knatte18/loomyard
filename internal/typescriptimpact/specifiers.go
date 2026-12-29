// specifiers.go reads the module specifiers and the import.meta.glob patterns from a TypeScript source's tokens.

package typescriptimpact

import "strings"

// anyFilePattern is a glob pattern that every file of the tree matches.
const anyFilePattern = "**"

// loaderMethods are the methods of vitest's `vi` that load the module their first argument names.
var loaderMethods = []string{"importActual", "importMock"}

// tokenList is the tokens of one source, in source order.
type tokenList []token

// at returns the token at i, or a value token for an i outside the list.
func (t tokenList) at(i int) token {
	if i >= 0 && i < len(t) {
		return t[i]
	}
	return token{kind: tokenValue}
}

// isPunct reports whether the token at i is the punctuation text.
func (t tokenList) isPunct(i int, text string) bool {
	return t.at(i).kind == tokenPunct && t.at(i).text == text
}

// isName reports whether the token at i is the identifier or keyword text.
func (t tokenList) isName(i int, text string) bool {
	return t.at(i).kind == tokenName && t.at(i).text == text
}

// isLiteral reports whether the token at i is a string, or a template with no substitution.
func (t tokenList) isLiteral(i int) bool {
	return t.at(i).kind == tokenString || t.at(i).kind == tokenTemplate
}

// isProperty reports whether the name at i is accessed on the value before it, as in `obj.require`.
func (t tokenList) isProperty(i int) bool {
	// A dot that follows another ends a spread, which is no property access.
	return t.isPunct(i-1, ".") && !t.isPunct(i-2, ".")
}

// firstArgument returns the index of the token that opens the arguments of a call whose callee's name stands at i.
// Type arguments between the two are passed over.
// It reports false when no call follows the name.
func (t tokenList) firstArgument(i int) (int, bool) {
	next := i + 1
	if t.isPunct(next, "<") {
		next = t.pastTypeArguments(next)
	}
	return next + 1, t.isPunct(next, "(")
}

// pastTypeArguments returns the index after the type argument list that opens at i.
func (t tokenList) pastTypeArguments(i int) int {
	depth := 0
	for ; i < len(t); i++ {
		switch {
		case t.isPunct(i, "<"):
			depth++
		// The `>` of an arrow closes no list.
		case t.isPunct(i, ">") && !t.isPunct(i-1, "="):
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// literalArgument returns the first argument of a call whose callee's name stands at i.
// It reports false when no call follows the name or that argument is no literal.
func (t tokenList) literalArgument(i int) (string, bool) {
	argument, called := t.firstArgument(i)
	if !called || !t.isLiteral(argument) || !t.isPunct(argument+1, ")") && !t.isPunct(argument+1, ",") {
		return "", false
	}
	return t.at(argument).text, true
}

// specifiers returns the module specifiers the source imports, in source order.
// They are the string literals after `from` in an import or export statement and after a side-effect `import`.
// They are also the literal first argument of an `import(...)`, `require(...)`, `importActual(...)` or `importMock(...)`.
// That argument is a string literal or a template literal with no substitution.
// A property access such as `obj.require(...)` imports nothing.
func (t tokenList) specifiers() []string {
	var found []string
	// inStatement is set inside an import or export statement, whose `from` names a specifier.
	inStatement := false
	for i, current := range t {
		switch {
		case t.isPunct(i, ";"):
			inStatement = false
		case current.kind != tokenName:
		case isOneOf(current.text, loaderMethods), !t.isProperty(i) && (current.text == "require" || t.isDynamicImport(i)):
			if specifier, literal := t.literalArgument(i); literal {
				found = append(found, specifier)
			}
		case t.isProperty(i):
		case current.text == "import" && t.at(i+1).kind == tokenString:
			found = append(found, t.at(i+1).text)
		case current.text == "import" && !t.isPunct(i+1, ".") || current.text == "export":
			inStatement = true
		case current.text == "from" && inStatement && t.at(i+1).kind == tokenString:
			found = append(found, t.at(i+1).text)
			inStatement = false
		}
	}
	return found
}

// isDynamicImport reports whether the token at i is the `import` of an `import(...)` call.
func (t tokenList) isDynamicImport(i int) bool {
	return t.isName(i, "import") && t.isPunct(i+1, "(")
}

// globPatterns returns the patterns the source's `import.meta.glob(...)` calls load files by, in source order.
// A pattern that only takes files away, one that opens with `!`, is left out.
// A call that sets the `base` its patterns start from counts as one pattern that every file matches.
// A call counts too when `import.meta` carries a non-null mark, or an `as` or `satisfies` in one pair of parentheses.
func (t tokenList) globPatterns() []string {
	var found []string
	for i := range t {
		name, accessed := t.globName(i)
		if !accessed {
			continue
		}
		if argument, called := t.firstArgument(name); called {
			found = append(found, t.globArguments(argument)...)
		}
	}
	return found
}

// globName returns the index of the `glob` that an `import.meta` starting at i accesses.
// That `import.meta` may carry a non-null mark, or an `as` or `satisfies` in one pair of parentheses.
// It reports false when no such access starts at i.
func (t tokenList) globName(i int) (int, bool) {
	if !t.isName(i, "import") || !t.isPunct(i+1, ".") || !t.isName(i+2, "meta") {
		return 0, false
	}
	next := t.pastNonNullMark(i + 3)
	if t.isPunct(i-1, "(") && (t.isName(next, "as") || t.isName(next, "satisfies")) {
		next = t.pastNonNullMark(t.pastClosingParen(next))
	}
	return next + 1, t.isPunct(next, ".") && t.isName(next+1, "glob")
}

// pastNonNullMark returns the index after the `!` at i, or i when none stands there.
func (t tokenList) pastNonNullMark(i int) int {
	if t.isPunct(i, "!") {
		return i + 1
	}
	return i
}

// pastClosingParen returns the index after the `)` that closes the parenthesis open at i.
func (t tokenList) pastClosingParen(i int) int {
	depth := 0
	for ; i < len(t); i++ {
		switch {
		case t.isPunct(i, "("):
			depth++
		case t.isPunct(i, ")"):
			if depth == 0 {
				return i + 1
			}
			depth--
		}
	}
	return i
}

// globArguments returns the patterns of the `import.meta.glob` call whose arguments open at i.
func (t tokenList) globArguments(i int) []string {
	var patterns []string
	depth := 0
	inOptions := false
	for ; i < len(t); i++ {
		text := t.at(i).text
		switch {
		case inOptions && text == "base":
			return []string{anyFilePattern}
		case !inOptions && t.isLiteral(i) && !strings.HasPrefix(text, "!"):
			patterns = append(patterns, text)
		case t.at(i).kind != tokenPunct:
		case isOneOf(text, []string{"(", "[", "{"}):
			depth++
		case isOneOf(text, []string{")", "]", "}"}):
			if depth == 0 {
				return patterns
			}
			depth--
		case text == "," && depth == 0:
			inOptions = true
		}
	}
	return patterns
}
