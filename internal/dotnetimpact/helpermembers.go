// helpermembers.go reads the members of the types that test code declares, and which of them a test method reaches.

package dotnetimpact

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// typeMember is one member a type declares in its own body.
type typeMember struct {
	// names are the names the member declares.
	names []string
	text  string
	// identifiers are the identifiers of text, keywords included.
	identifiers []string
	// isType reports a nested type.
	isType bool
}

// typeMembers returns the members a type declares itself, those of every conditional branch among them, each text once.
// source is the type's own source text, from its keyword to the end of its body.
func typeMembers(source string) []typeMember {
	var members []typeMember
	// read maps each member's text to its index in members.
	read := map[string]int{}
	for _, tokens := range parseBranches(lex([]byte(source))).readings() {
		p := &sourceParser{src: source, tokens: tokens}
		open := slices.IndexFunc(tokens, func(t token) bool { return !t.ident && t.text == "{" })
		if open < 0 {
			continue
		}
		for i := open + 1; i < len(tokens) && !p.isPunct(i, "}"); {
			end, names := p.readMember(i)
			text := source[tokens[i].pos : tokens[end].pos+len(tokens[end].text)]
			at, seen := read[text]
			if !seen {
				at = len(members)
				read[text] = at
				members = append(members, typeMember{text: text, isType: p.declaresType(i, end)})
			}
			// The readings of a member that holds conditional branches share its text and differ in what they hold.
			members[at].names = appendMissing(members[at].names, names)
			members[at].identifiers = appendMissing(members[at].identifiers, identifiersOf(tokens[i:end+1]))
			i = end + 1
		}
	}
	return members
}

// appendMissing appends to list each of added that list does not hold.
func appendMissing(list, added []string) []string {
	for _, item := range added {
		if !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}

// identifiersOf returns the texts of the identifiers among tokens.
func identifiersOf(tokens []token) []string {
	var names []string
	for _, t := range tokens {
		if t.ident {
			names = append(names, t.text)
		}
	}
	return names
}

// declaresType reports whether the member of the tokens from start to end is a type.
func (p *sourceParser) declaresType(start, end int) bool {
	for i := start; i <= end; i++ {
		switch {
		case p.isPunct(i, "["):
			i = p.matching(i, "[", "]")
		case !p.tokens[i].ident:
			return false
		case slices.Contains(typeKeywords, p.tokens[i].text):
			return true
		}
	}
	return false
}

// readMember reads the type member that starts at the token index start.
// It returns the index of the member's last token and the names the member declares.
func (p *sourceParser) readMember(start int) (end int, names []string) {
	// named is set once the member's header can declare no further name.
	named := false
	for i := start; i < len(p.tokens); i++ {
		t := p.tokens[i]
		switch {
		case t.ident && t.text == "operator":
			// The operator's own characters, such as `<` or `==`, open no list and no initializer.
			for i+1 < len(p.tokens) && !p.isPunct(i+1, "(") {
				i++
			}
			named = true
			continue
		case t.ident:
			if !named && p.declaresName(i) {
				names = append(names, t.text)
				named = p.isPunct(i+1, "(") || p.isPunct(i+1, "<")
			}
			continue
		}
		switch t.text {
		case "(":
			i = p.matching(i, "(", ")")
		case "[":
			i = p.matching(i, "[", "]")
		case "<":
			i = p.matching(i, "<", ">")
		case "=":
			return p.statementEnd(i), names
		case "{":
			i = p.matching(i, "{", "}")
			// A property's accessors may be followed by its initializer.
			if !p.isPunct(i+1, "=") {
				return i, names
			}
		case ";":
			return i, names
		}
	}
	return len(p.tokens) - 1, names
}

// declaresName reports whether the identifier at index, in the header of a type member, is a name the member declares.
// It is when it opens a parameter list, a body or an initializer, or ends the declaration.
// A parenthesis that closes a tuple type is no parameter list.
func (p *sourceParser) declaresName(index int) bool {
	next := index + 1
	if p.isPunct(next, "<") {
		return p.isPunct(p.matching(next, "<", ">")+1, "(")
	}
	if p.isPunct(next, "(") {
		// A tuple type is followed by the member's name, or by the `[` or `?` of an array or nullable type.
		after := p.matching(next, "(", ")") + 1
		if p.isPunct(after, "[") || p.isPunct(after, "?") {
			return false
		}
		return after >= len(p.tokens) || !p.tokens[after].ident || p.tokens[after].text == "where"
	}
	return slices.ContainsFunc([]string{"=", "{", ";", ","}, func(after string) bool { return p.isPunct(next, after) })
}

// helperDeclarations returns the declarations of the types that the files of sources in helperFiles declare.
// A type leads to its base and has no text of its own; each of its members is reached through the type.
// An extension member is reached by its name alone.
func helperDeclarations(sources []sourceFile, helperFiles map[string]bool) impactset.Declarations {
	declarations := impactset.Declarations{}
	for _, source := range sources {
		if !helperFiles[source.Rel] {
			continue
		}
		for _, decl := range source.Types {
			if decl.Base != "" {
				declarations.Add(impactset.Declaration{Name: decl.Name, Names: []string{decl.Base}})
			}
			for _, member := range typeMembers(decl.Source) {
				if member.isType {
					continue
				}
				for _, name := range member.names {
					owner := decl.Name
					if slices.Contains(source.Extensions, name) {
						owner = ""
					}
					declarations.Add(impactset.Declaration{Name: name, Owner: owner, Text: member.text, Names: member.identifiers})
				}
			}
		}
	}
	return declarations
}

// helperText returns the text of the declarations that method, a test method of decl, reaches.
// The method reaches the members of its own class and of the types around it by their names.
// It reaches what its data attributes name too, also by a string.
func helperText(decl typeDecl, method testMethod, declarations impactset.Declarations) string {
	tokens, _ := lex([]byte(method.Text))
	names := identifiersOf(tokens)
	// The first such identifier is the declaration's own name; a later one is a call, which may reach an overload.
	if own := slices.Index(names, method.Name); own >= 0 {
		names = slices.Delete(names, own, own+1)
	}
	for _, reference := range dataReferences(method.Text) {
		names = slices.Concat(names, reference.types, reference.members)
	}
	return declarations.ReachedText(slices.Concat(names, []string{decl.Name}, decl.Outer))
}
