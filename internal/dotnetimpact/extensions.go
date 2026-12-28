// extensions.go finds the extension members a C# file declares, which a caller uses without naming their class.

package dotnetimpact

import "slices"

// receiverModifiers are the keywords that may stand before `this` on an extension method's first parameter.
var receiverModifiers = []string{"ref", "in", "scoped", "readonly"}

// expressionKeywords are the keywords that follow a `this` that is an expression and no parameter modifier.
var expressionKeywords = []string{"is", "as", "switch", "with"}

// extensionMembers returns the names of the extension members the file declares, in source order.
// They are the methods whose first parameter has the `this` modifier,
// and the methods and properties of every `extension` block.
func (p *sourceParser) extensionMembers() []string {
	var names []string
	for i := range p.tokens {
		if p.isPunct(i, "(") && p.takesReceiver(i) {
			names = p.appendMemberBefore(names, i+1, p.matching(i, "(", ")")+1)
		}
		if body, ok := p.extensionBlock(i); ok {
			names = append(names, p.blockMembers(body)...)
		}
	}
	return names
}

// takesReceiver reports whether the parameter list that opens at the index open starts with a `this` parameter.
func (p *sourceParser) takesReceiver(open int) bool {
	i := open + 1
	for p.isPunct(i, "[") {
		i = p.matching(i, "[", "]") + 1
	}
	for i < len(p.tokens) && p.tokens[i].ident && slices.Contains(receiverModifiers, p.tokens[i].text) {
		i++
	}
	if i+1 >= len(p.tokens) || !p.tokens[i].ident || p.tokens[i].text != "this" {
		return false
	}
	next := p.tokens[i+1]
	return next.ident && !slices.Contains(expressionKeywords, next.text) || !next.ident && next.text == "("
}

// extensionBlock returns the index of the brace that opens the body of the `extension` block starting at index.
// ok is false when no such block starts there.
func (p *sourceParser) extensionBlock(index int) (body int, ok bool) {
	if !p.tokens[index].ident || p.tokens[index].text != "extension" || index == 0 || p.tokens[index-1].ident {
		return 0, false
	}
	open := p.skipTypeParameters(index + 1)
	if !p.isPunct(open, "(") || !slices.Contains([]string{"{", "}", ";", "]"}, p.tokens[index-1].text) {
		return 0, false
	}
	for i := p.matching(open, "(", ")") + 1; i < len(p.tokens); i++ {
		switch {
		case p.isPunct(i, "{"):
			return i, true
		case p.isPunct(i, ";"), p.isPunct(i, "}"):
			return 0, false
		}
	}
	return 0, false
}

// blockMembers returns the names of the methods and properties declared directly in the block that opens at body.
func (p *sourceParser) blockMembers(body int) []string {
	var names []string
	closing := p.matching(body, "{", "}")
	for start := body + 1; start < closing; {
		head := p.headEnd(start, closing)
		names = p.appendMemberBefore(names, start, head)
		start = p.methodEnd(head) + 1
	}
	return names
}

// headEnd returns the index of the token that ends the head of the member starting at start:
// its body, its first constraint or its `;`, and limit when none comes before that.
func (p *sourceParser) headEnd(start, limit int) int {
	for i := start; i < limit; i++ {
		switch {
		case p.isPunct(i, "("):
			i = p.matching(i, "(", ")")
		case p.isPunct(i, "["):
			i = p.matching(i, "[", "]")
		case p.isPunct(i, "{"), p.isPunct(i, ";"), p.isPunct(i, "=") && p.isPunct(i+1, ">"),
			p.tokens[i].ident && p.tokens[i].text == "where":
			return i
		}
	}
	return limit
}

// appendMemberBefore appends to names the name of the member whose head, starting no later than start, ends before end.
// The head's parameter list and type parameters are passed over, and a head that ends in no name appends nothing.
func (p *sourceParser) appendMemberBefore(names []string, start, end int) []string {
	i := end - 1
	if p.isPunct(i, ")") {
		i = p.matchingBackward(i, "(", ")") - 1
		if p.isPunct(i, ">") {
			i = p.matchingBackward(i, "<", ">") - 1
		}
	}
	if i < 0 || !p.tokens[i].ident {
		return names
	}
	return append(names, p.tokens[i].text)
}
