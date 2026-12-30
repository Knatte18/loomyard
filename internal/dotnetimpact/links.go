// links.go reads what ties a C# file to files that do not name its types.
// Such are xUnit collections, the types its generic interfaces are declared for, step bindings and assembly initializers.

package dotnetimpact

import (
	"slices"
	"strings"
)

const (
	// collectionPrefix opens the link name of a test collection.
	// The blank keeps such a name apart from every identifier.
	collectionPrefix = "collection "
	// spelledCollections is the link name of every collection whose definition spells its name out.
	spelledCollections = "spelled collections"
	// computedCollections is the link name of every collection whose definition takes its name from other code.
	computedCollections = "computed collections"
)

// fixtureInterfaces are the generic interfaces by which an xUnit class takes a fixture it does not serve.
var fixtureInterfaces = []string{"IClassFixture", "ICollectionFixture", "IAssemblyFixture"}

// attributeLinks records what the attribute name, whose tokens run from start up to stop, ties the file to.
func (p *sourceParser) attributeLinks(name string, start, stop int) {
	switch name {
	case "Binding":
		p.file.Binding = true
	case "ModuleInitializer", "AssemblyInitialize":
		p.file.Initializer = true
	case "CollectionDefinition":
		switch collection, spelled, given := p.collectionName(start, stop); {
		case spelled:
			p.file.Collections = append(p.file.Collections, collectionPrefix+collection, spelledCollections)
		case given:
			p.file.Collections = append(p.file.Collections, computedCollections)
		}
	case "Collection":
		switch collection, spelled, given := p.collectionName(start, stop); {
		case spelled:
			p.file.CollectionUses = append(p.file.CollectionUses, collectionPrefix+collection, computedCollections)
		case given:
			p.file.CollectionUses = append(p.file.CollectionUses, spelledCollections, computedCollections)
		}
	}
}

// collectionName reads the collection name that the attribute whose tokens run from start up to stop takes first.
// spelled reports a name the source spells out, as a string literal or a `nameof`.
// given is false when the attribute takes no name, as when it names the collection by a type.
func (p *sourceParser) collectionName(start, stop int) (name string, spelled, given bool) {
	open := start
	for open < stop && !p.isPunct(open, "(") {
		open++
	}
	if open == stop {
		return "", false, false
	}
	end := p.nextComma(open+1, p.matching(open, "(", ")"))
	text := p.src[p.tokens[open].pos+1 : p.tokens[end].pos]
	if strings.TrimSpace(text) == "" || p.isIdent(open+1, "typeof") || p.isPunct(open+2, "=") {
		return "", false, false
	}
	if literals, ok := stringLiterals(text); ok {
		return literals[0], true, true
	}
	if p.isIdent(open+1, "nameof") && p.isPunct(end-1, ")") && p.tokens[end-2].ident {
		return p.tokens[end-2].text, true, true
	}
	return "", false, true
}

// servedTypes returns the identifiers in the type arguments of the generic interfaces that a base list names.
// The base list starts at start.
// An interface is told by its name, an `I` before another capital.
// One that hands a test class its fixture is left out.
// So is one inside parentheses, such as in an argument to the base constructor.
func (p *sourceParser) servedTypes(start int) []string {
	var served []string
	for i := start; i < len(p.tokens) && !p.isPunct(i, "{") && !p.isPunct(i, ";") && !p.isIdent(i, "where"); i++ {
		if p.isPunct(i, "(") {
			i = p.matching(i, "(", ")")
			continue
		}
		if !p.tokens[i].ident || !p.isPunct(i+1, "<") || !namesInterface(p.tokens[i].text) || slices.Contains(fixtureInterfaces, p.tokens[i].text) {
			continue
		}
		end := p.matching(i+1, "<", ">")
		for _, t := range p.tokens[i+2 : max(end, i+2)] {
			if t.ident {
				served = append(served, t.text)
			}
		}
		i = end
	}
	return served
}

// namesInterface reports whether name is spelled as C# interfaces are: an `I` before another capital letter.
func namesInterface(name string) bool {
	return len(name) > 1 && name[0] == 'I' && name[1] >= 'A' && name[1] <= 'Z'
}
