// lex.go tokenizes Python source and reads the modules a file imports.

package pythonimpact

import (
	"bytes"
	"path"
	"strings"
)

// Import is one module a Python file imports, as a slash-separated module path without the `.py` extension.
type Import struct {
	// Module is the module's dotted name with its dots as slashes, such as `a/b/c` for `a.b.c`.
	// It is empty for a relative import of the scanned tree's root package.
	Module string
	// Anchored means Module is a path from the root of the scanned tree.
	// A relative import and an item of a package's `__all__` give such a path;
	// an absolute import names every file whose worktree-relative path ends in Module.
	Anchored bool
}

// pytestPluginsName is the module-level variable whose string items name the plugin modules pytest imports.
const pytestPluginsName = "pytest_plugins"

// exportsName is the module-level variable whose string items name what a star import of the module takes.
const exportsName = "__all__"

// lazyKeyword is the soft keyword that may stand before an import statement since Python 3.15.
const lazyKeyword = "lazy"

// importsOf returns the modules the Python source of file imports, in source order.
// file is the file's slash-separated path from the root of the scanned tree, which a relative import resolves against.
// It reads every `import a.b` and `from a.b import c` statement anywhere in the file, nested blocks included.
// The `lazy` form of either statement counts the same.
// It also reads the string items a statement assigns to `pytest_plugins` or hands to a method of it, such as `append`.
// Each string item a package's `__init__.py` gives `__all__` counts as an import of the submodule of that name.
// `from a.b import c` gives both `a/b` and `a/b/c`, since c may be a submodule.
// A relative import that climbs above the tree's root is left out.
func importsOf(file string, source []byte) []Import {
	tokens := tokenize(source)
	var imports []Import
	start := true
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		if start && tok.kind == tokenName {
			if tok.text == lazyKeyword && opensImport(tokens, i+1) {
				i++
				continue
			}
			var found []Import
			switch tok.text {
			case "import":
				found, i = readImport(tokens, i+1)
			case "from":
				found, i = readFromImport(file, tokens, i+1)
			case pytestPluginsName:
				found, i = readPytestPlugins(tokens, i+1)
			case exportsName:
				found, i = readExports(file, tokens, i+1)
			default:
				i++
			}
			imports = append(imports, found...)
			start = false
			continue
		}
		start = tok.kind == tokenNewline || tok.isOp(";") || tok.isOp(":")
		i++
	}
	return imports
}

// opensImport reports whether tokens[i] is the keyword that opens an import statement.
func opensImport(tokens []token, i int) bool {
	return i < len(tokens) && tokens[i].kind == tokenName && (tokens[i].text == "import" || tokens[i].text == "from")
}

// readImport reads the names of an `import` statement from tokens[i].
// It returns them and the index after the statement's last name.
func readImport(tokens []token, i int) ([]Import, int) {
	var imports []Import
	for {
		var dotted []string
		dotted, i = readDotted(tokens, i)
		if len(dotted) == 0 {
			return imports, i
		}
		imports = append(imports, Import{Module: strings.Join(dotted, "/")})
		i = skipAlias(tokens, i)
		if i >= len(tokens) || !tokens[i].isOp(",") {
			return imports, i
		}
		i++
	}
}

// readFromImport reads a `from` statement from tokens[i], the token after `from`.
// A relative module resolves against file.
// It returns the modules and the index after the statement.
func readFromImport(file string, tokens []token, i int) ([]Import, int) {
	level := 0
	for i < len(tokens) && tokens[i].isOp(".") {
		level++
		i++
	}
	var dotted []string
	dotted, i = readDotted(tokens, i)
	if i >= len(tokens) || tokens[i].kind != tokenName || tokens[i].text != "import" {
		return nil, i
	}
	i++
	module, anchored := strings.Join(dotted, "/"), false
	if level > 0 {
		base, ok := relativeBase(file, level)
		if !ok {
			return nil, i
		}
		module, anchored = path.Join(base, module), true
		if module == "." {
			module = ""
		}
	}
	var imports []Import
	if module != "" || anchored {
		imports = append(imports, Import{Module: module, Anchored: anchored})
	}
	if i < len(tokens) && tokens[i].isOp("(") {
		i++
	}
	for i < len(tokens) && tokens[i].kind == tokenName {
		imports = append(imports, Import{Module: strings.TrimPrefix(module+"/"+tokens[i].text, "/"), Anchored: anchored})
		i = skipAlias(tokens, i+1)
		if i >= len(tokens) || !tokens[i].isOp(",") {
			break
		}
		i++
	}
	return imports, i
}

// relativeBase returns the directory that a relative import of level leading dots in file resolves against.
// The directory is "." for the tree's root; the bool is false when it would lie above the root.
func relativeBase(file string, level int) (string, bool) {
	base := path.Dir(file)
	for range level - 1 {
		if base == "." {
			return "", false
		}
		base = path.Dir(base)
	}
	return base, true
}

// readPytestPlugins reads the string items a statement assigns to `pytest_plugins` or hands to a method such as `append`.
// tokens[i] is the token after the name.
// Each string is split at commas, since pytest reads a string value as a comma-separated list.
// It returns the modules and the index of the logical line's end.
func readPytestPlugins(tokens []token, i int) ([]Import, int) {
	items, end := readStringItems(tokens, i)
	var imports []Import
	for _, item := range items {
		for _, name := range strings.Split(item, ",") {
			if module := strings.TrimSpace(name); module != "" {
				imports = append(imports, Import{Module: strings.ReplaceAll(module, ".", "/")})
			}
		}
	}
	return imports, end
}

// readExports reads the string items file gives `__all__` from tokens[i], the token after the name.
// It returns each as the module of that name in file's package, and the index of the logical line's end.
// It returns no module when file is not a package's `__init__.py`.
func readExports(file string, tokens []token, i int) ([]Import, int) {
	items, end := readStringItems(tokens, i)
	if path.Base(file) != packageFileName {
		return nil, end
	}
	var imports []Import
	for _, item := range items {
		imports = append(imports, Import{Module: path.Join(path.Dir(file), item), Anchored: true})
	}
	return imports, end
}

// readStringItems returns the string literals a statement assigns to a variable or hands to a method of it.
// tokens[i] is the token after the variable's name.
// The int is the index of the logical line's end.
func readStringItems(tokens []token, i int) ([]string, int) {
	var items []string
	inValue := false
	for ; i < len(tokens) && tokens[i].kind != tokenNewline && !tokens[i].isOp(";"); i++ {
		switch {
		case tokens[i].isOp("=") || tokens[i].isOp("("):
			inValue = true
		case inValue && tokens[i].kind == tokenString:
			items = append(items, tokens[i].text)
		}
	}
	return items, i
}

// readDotted reads a dotted name `a.b.c` from tokens[i], and returns its parts and the index after it.
func readDotted(tokens []token, i int) ([]string, int) {
	var parts []string
	for i < len(tokens) && tokens[i].kind == tokenName && tokens[i].text != "import" {
		parts = append(parts, tokens[i].text)
		i++
		if i+1 >= len(tokens) || !tokens[i].isOp(".") || tokens[i+1].kind != tokenName {
			break
		}
		i++
	}
	return parts, i
}

// skipAlias returns the index after an `as name` clause at tokens[i], or i when none is there.
func skipAlias(tokens []token, i int) int {
	if i+1 < len(tokens) && tokens[i].kind == tokenName && tokens[i].text == "as" {
		return i + 2
	}
	return i
}

// tokenKind is the class of a token.
type tokenKind int

const (
	// tokenName is an identifier or keyword.
	tokenName tokenKind = iota
	// tokenOp is an operator or delimiter.
	tokenOp
	// tokenString is a string literal; its text is the literal's body between the quotes.
	tokenString
	// tokenNewline ends a logical line.
	tokenNewline
	// tokenOther is a number; its text is the literal as written.
	tokenOther
)

// token is one token of Python source.
type token struct {
	kind tokenKind
	text string
	// offset is the byte offset in the source, without its byte order mark, where the token opens.
	offset int
}

// isOp reports whether the token is the operator op.
func (t token) isOp(op string) bool {
	return t.kind == tokenOp && t.text == op
}

// stringPrefixes are the string prefixes Python accepts, lowercased.
var stringPrefixes = map[string]bool{"r": true, "u": true, "b": true, "f": true, "t": true, "br": true, "rb": true, "fr": true, "rf": true, "tr": true, "rt": true}

// byteOrderMark is the UTF-8 byte order mark a source file may open with.
const byteOrderMark = "\xef\xbb\xbf"

// isLineBreak reports whether c is a byte that breaks a line, alone or as part of a CRLF pair.
func isLineBreak(c byte) bool {
	return c == '\n' || c == '\r'
}

// tokenize splits Python source into tokens.
// It drops a leading byte order mark, comments and whitespace, and joins lines a backslash or an open bracket continues.
// A line ends at LF, CRLF or a lone CR, and a newline token ends each non-empty logical line.
func tokenize(src []byte) []token {
	src = bytes.TrimPrefix(src, []byte(byteOrderMark))
	var tokens []token
	depth := 0
	start := 0
	emit := func(kind tokenKind, text string) {
		if kind == tokenNewline && (len(tokens) == 0 || tokens[len(tokens)-1].kind == tokenNewline) {
			return
		}
		tokens = append(tokens, token{kind: kind, text: text, offset: start})
	}
	for i := 0; i < len(src); {
		start = i
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && !isLineBreak(src[i]) {
				i++
			}
		case c == '\\' && i+1 < len(src) && isLineBreak(src[i+1]):
			i += 2
			if i < len(src) && src[i-1] == '\r' && src[i] == '\n' {
				i++
			}
		// The CR of a CRLF pair is left to the whitespace case, so the pair ends one line.
		case c == '\n' || (c == '\r' && (i+1 >= len(src) || src[i+1] != '\n')):
			if depth == 0 {
				emit(tokenNewline, "")
			}
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case c == '"' || c == '\'':
			var body string
			i, body = scanString(src, i, "")
			emit(tokenString, body)
		case isIdentifierStart(c):
			end := i
			for end < len(src) && isIdentifierPart(src[end]) {
				end++
			}
			word := string(src[i:end])
			if end < len(src) && (src[end] == '"' || src[end] == '\'') && stringPrefixes[strings.ToLower(word)] {
				var body string
				i, body = scanString(src, end, strings.ToLower(word))
				emit(tokenString, body)
				continue
			}
			emit(tokenName, word)
			i = end
		case c >= '0' && c <= '9':
			for i < len(src) && (isIdentifierPart(src[i]) || src[i] == '.') {
				i++
			}
			emit(tokenOther, string(src[start:i]))
		case c == '(' || c == '[' || c == '{':
			depth++
			emit(tokenOp, string(c))
			i++
		case c == ')' || c == ']' || c == '}':
			depth = max(depth-1, 0)
			emit(tokenOp, string(c))
			i++
		case strings.IndexByte("=<>!:", c) >= 0 && i+1 < len(src) && src[i+1] == '=':
			emit(tokenOp, string(src[i:i+2]))
			i += 2
		default:
			emit(tokenOp, string(c))
			i++
		}
	}
	return tokens
}

// scanString reads the string literal whose opening quote is at src[start], with the lowercased prefix.
// It returns the index after the closing quote and the literal's body.
// A backslash always keeps the character or the line end after it inside the literal, as it does in a raw string.
// It does not keep a brace of an f-string or t-string from opening a field.
// The replacement fields of an f-string or t-string are skipped, nested string literals included.
// A single-quoted literal left open at a line end, and any literal left open at the end of src, end there.
func scanString(src []byte, start int, prefix string) (int, string) {
	quote := src[start]
	triple := start+2 < len(src) && src[start+1] == quote && src[start+2] == quote
	open := 1
	if triple {
		open = 3
	}
	formatted := strings.ContainsAny(prefix, "ft")
	bodyStart := start + open
	for i := bodyStart; i < len(src); {
		c := src[i]
		switch {
		case c == '\\' && formatted && i+1 < len(src) && src[i+1] == '{':
			i++
		case c == '\\' && bytes.HasPrefix(src[i+1:], []byte("\r\n")):
			i += 3
		case c == '\\':
			i += 2
		case formatted && c == '{' && i+1 < len(src) && src[i+1] == '{':
			i += 2
		case formatted && c == '{':
			i = skipReplacementField(src, i+1)
		case triple && c == quote && i+2 < len(src) && src[i+1] == quote && src[i+2] == quote:
			return i + 3, string(src[bodyStart:i])
		case !triple && c == quote:
			return i + 1, string(src[bodyStart:i])
		case !triple && isLineBreak(c):
			return i, string(src[bodyStart:i])
		default:
			i++
		}
	}
	return len(src), string(src[min(bodyStart, len(src)):])
}

// skipReplacementField skips the f-string replacement field whose code starts at src[i].
// It returns the index after the `}` that closes the field.
// Brackets nest, and a string literal or a comment in the field's expression is skipped whole.
// The text after a colon outside every bracket is a format, where a quote is a plain character.
func skipReplacementField(src []byte, i int) int {
	depth := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '"' || c == '\'':
			i, _ = scanString(src, i, fieldStringPrefix(src, i))
			continue
		case c == '#':
			for i < len(src) && !isLineBreak(src[i]) {
				i++
			}
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ':' && depth == 0:
			return skipFormatSpec(src, i+1)
		case c == '}' && depth == 0:
			return i + 1
		case c == ')' || c == ']' || c == '}':
			depth--
		}
		i++
	}
	return i
}

// skipFormatSpec skips the format text of an f-string replacement field from src[i], nested fields included.
// It returns the index after the `}` that closes the field the format belongs to.
func skipFormatSpec(src []byte, i int) int {
	for i < len(src) {
		switch src[i] {
		case '{':
			i = skipReplacementField(src, i+1)
		case '}':
			return i + 1
		default:
			i++
		}
	}
	return i
}

// fieldStringPrefix returns the lowercased string prefix that ends just before the quote at src[quote].
// It returns "" when no prefix ends there.
func fieldStringPrefix(src []byte, quote int) string {
	start := quote
	for start > 0 && quote-start < 2 && isIdentifierPart(src[start-1]) {
		start--
	}
	prefix := strings.ToLower(string(src[start:quote]))
	if (start > 0 && isIdentifierPart(src[start-1])) || !stringPrefixes[prefix] {
		return ""
	}
	return prefix
}

// isIdentifierStart reports whether c may open an identifier; every non-ASCII byte counts, so a Unicode name reads whole.
func isIdentifierStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// isIdentifierPart reports whether c may continue an identifier.
func isIdentifierPart(c byte) bool {
	return isIdentifierStart(c) || (c >= '0' && c <= '9')
}
