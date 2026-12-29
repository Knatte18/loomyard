// filewide.go reads what a C# file gives the project without declaring a type:
// its `global using` directives, and the statements that make it the project's `Program`.

package dotnetimpact

import "slices"

// programName is the class the compiler makes of a file's top-level statements.
const programName = "Program"

// statementlessKeywords are the keywords that open a declaration or a directive, and never a top-level statement.
var statementlessKeywords = slices.Concat(typeKeywords, []string{"namespace", "delegate", "extern"})

// leadingModifiers are the modifiers that may stand before a type declaration of a file's top level.
var leadingModifiers = []string{
	"public", "internal", "private", "protected", "file", "static", "abstract", "sealed", "partial", "readonly", "ref", "unsafe", "new",
}

// globalUsingNames returns the identifiers of the file's `global using` directives that name a type:
// the `static` ones and the aliases.
func (p *sourceParser) globalUsingNames() map[string]bool {
	names := map[string]bool{}
	for i := range p.tokens {
		if !p.isIdent(i, "global") || !p.isIdent(i+1, "using") {
			continue
		}
		end := p.statementEnd(i + 2)
		namesType := false
		for j := i + 2; j < end; j++ {
			namesType = namesType || p.isIdent(j, "static") || p.isPunct(j, "=")
		}
		for j := i + 2; namesType && j < end; j++ {
			if p.tokens[j].ident {
				names[p.tokens[j].text] = true
			}
		}
	}
	return names
}

// startsTopLevelStatement reports whether a statement outside every namespace and type starts at the cursor.
func (p *sourceParser) startsTopLevelStatement() bool {
	if len(p.frames) > 0 || p.fileNamespace != "" {
		return false
	}
	if p.i > 0 && p.i != p.attributeEnd && !p.after(";") && !p.after("}") {
		return false
	}
	i := p.i
	for i < len(p.tokens) && p.tokens[i].ident && slices.Contains(leadingModifiers, p.tokens[i].text) {
		i++
	}
	switch {
	case i >= len(p.tokens):
		return false
	case !p.tokens[i].ident:
		return p.isPunct(i, "(") || p.isPunct(i, "{")
	case p.isIdent(i, "global"):
		return !p.isIdent(i+1, "using")
	case p.isIdent(i, "using"):
		return !p.isUsingDirective(i)
	}
	return !slices.Contains(statementlessKeywords, p.tokens[i].text)
}

// isUsingDirective reports whether the `using` at index imports a name, and does not declare or scope a resource.
func (p *sourceParser) isUsingDirective(index int) bool {
	if p.isIdent(index+1, "static") || p.isIdent(index+1, "unsafe") {
		return true
	}
	name, next := p.qualifiedName(index + 1)
	return name != "" && (p.isPunct(next, ";") || p.isPunct(next, "=") || p.isPunct(next, ":"))
}
