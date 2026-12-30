// testdata.go reads the data a parameterized C# test takes from a member or type its attributes name.

package dotnetimpact

import (
	"regexp"
	"slices"
	"strings"
)

// memberDataAttributes are the attributes that name the member or type a test's data comes from.
var memberDataAttributes = []string{"TestCaseSource", "ValueSource", "MemberData", "ClassData", "DynamicData"}

// The forms in which the arguments of such an attribute name a member or a type; group 1 is the name.
var (
	nameofArgument = regexp.MustCompile(`\bnameof\s*\(\s*([\w.]+)\s*\)`)
	typeofArgument = regexp.MustCompile(`\btypeof\s*\(\s*([\w.:]+)`)
	stringArgument = regexp.MustCompile(`"(\w+)"`)
)

// dataReference is what one attribute names as the source of a test's data.
type dataReference struct {
	// types are the simple names of the types that hold the data; none means the test's own class.
	types []string
	// members are the names of the members that hold it; none means the whole of each type.
	members []string
}

// dataReferences returns the data sources that the attributes in a test method's source text name, in source order.
func dataReferences(text string) []dataReference {
	tokens, _ := lex([]byte(text))
	p := &sourceParser{src: text, tokens: tokens}
	var references []dataReference
	for i, t := range tokens {
		if !t.ident || !slices.Contains(memberDataAttributes, strings.TrimSuffix(t.text, "Attribute")) {
			continue
		}
		var reference dataReference
		next := i + 1
		if p.isPunct(next, "<") {
			if name := p.lastQualifiedName(next + 1); name != "" {
				reference.types = append(reference.types, name)
			}
			next = p.matching(next, "<", ">") + 1
		}
		if p.isPunct(next, "(") {
			reference.addArguments(text[tokens[next].pos:tokens[p.matching(next, "(", ")")].pos])
		}
		if len(reference.types)+len(reference.members) > 0 {
			references = append(references, reference)
		}
	}
	return references
}

// addArguments adds the types and members that arguments, an attribute's argument text, names.
// A member qualified by a type, as in `nameof(Rows.All)`, names both.
func (r *dataReference) addArguments(arguments string) {
	for _, match := range typeofArgument.FindAllStringSubmatch(arguments, -1) {
		r.types = append(r.types, match[1][strings.LastIndexAny(match[1], ".:")+1:])
	}
	for _, match := range nameofArgument.FindAllStringSubmatch(arguments, -1) {
		segments := strings.Split(match[1], ".")
		r.members = append(r.members, segments[len(segments)-1])
		if len(segments) > 1 {
			r.types = append(r.types, segments[len(segments)-2])
		}
	}
	for _, match := range stringArgument.FindAllStringSubmatch(arguments, -1) {
		r.members = append(r.members, match[1])
	}
}

// dataText returns the source text of the members and types that method, a test method of decl, takes its data from.
// It is empty for a method that names none.
func dataText(decl typeDecl, method testMethod, byName map[string][]classRef) string {
	var text strings.Builder
	written := map[string]bool{}
	for _, reference := range dataReferences(method.Text) {
		holders := []typeDecl{decl}
		if len(reference.types) > 0 {
			holders = nil
			for _, name := range reference.types {
				for _, ref := range byName[name] {
					holders = append(holders, ref.decl)
				}
			}
		}
		for _, holder := range withBases(holders, byName) {
			if len(reference.members) == 0 {
				text.WriteString(holder.Source)
			}
			for _, member := range reference.members {
				text.WriteString(memberText(holder.Source, member, written))
			}
		}
	}
	return text.String()
}

// withBases returns every declaration of the types of decls and of the scanned types they derive from, each once.
func withBases(decls []typeDecl, byName map[string][]classRef) []typeDecl {
	var all []typeDecl
	visited := map[string]bool{}
	var add func(decl typeDecl)
	add = func(decl typeDecl) {
		class := qualifiedName(decl)
		if visited[class] {
			return
		}
		visited[class] = true
		for _, part := range byName[decl.Name] {
			if qualifiedName(part.decl) != class {
				continue
			}
			all = append(all, part.decl)
			for _, base := range byName[part.decl.Base] {
				add(base.decl)
			}
		}
	}
	for _, decl := range decls {
		add(decl)
	}
	return all
}

// memberText returns the source text of the members called name that a type declares itself.
// It holds the members of every conditional branch.
// source is the type's own source text, from its keyword to the end of its body.
// A member whose text written holds is left out, and written gains the text of every member returned.
func memberText(source, name string, written map[string]bool) string {
	var text strings.Builder
	for _, tokens := range parseBranches(lex([]byte(source))).readings() {
		p := &sourceParser{src: source, tokens: tokens}
		open := slices.IndexFunc(tokens, func(t token) bool { return !t.ident && t.text == "{" })
		if open < 0 {
			continue
		}
		for i := open + 1; i < len(tokens) && !p.isPunct(i, "}"); {
			end, declares := p.readMember(i, name)
			member := source[tokens[i].pos : tokens[end].pos+len(tokens[end].text)]
			if declares && !written[member] {
				written[member] = true
				text.WriteString(member)
			}
			i = end + 1
		}
	}
	return text.String()
}

// readMember reads the type member that starts at the token index start.
// It returns the index of the member's last token, and whether the member declares name.
func (p *sourceParser) readMember(start int, name string) (end int, declares bool) {
	initialized := false
	for i := start; i < len(p.tokens); i++ {
		t := p.tokens[i]
		if t.ident {
			if !initialized && t.text == name && slices.ContainsFunc([]string{"=", "{", ";", "(", "<", ","}, func(after string) bool { return p.isPunct(i+1, after) }) {
				declares = true
			}
			continue
		}
		switch t.text {
		case "(":
			i = p.matching(i, "(", ")")
		case "[":
			i = p.matching(i, "[", "]")
		case "=":
			initialized = true
		case "{":
			i = p.matching(i, "{", "}")
			// A property's accessors may be followed by its initializer.
			if !initialized && !p.isPunct(i+1, "=") {
				return i, declares
			}
		case ";":
			return i, declares
		}
	}
	return len(p.tokens) - 1, declares
}
