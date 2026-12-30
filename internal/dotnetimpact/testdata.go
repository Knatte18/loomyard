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

// dataPiece is a type that a test takes its data from, or one member of it that holds the data.
type dataPiece struct {
	holder classRef
	// text is the source text of the type or of the member.
	text string
}

// dataPieces returns the types and members that method, a test method of decl, takes its data from, each once.
// It returns none for a method that names none.
func dataPieces(decl typeDecl, method testMethod, byName map[string][]classRef) []dataPiece {
	var pieces []dataPiece
	add := func(holder classRef, text string) {
		if !slices.ContainsFunc(pieces, func(piece dataPiece) bool { return piece.holder.index == holder.index && piece.text == text }) {
			pieces = append(pieces, dataPiece{holder: holder, text: text})
		}
	}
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
				add(holder, holder.decl.Source)
			}
			for _, name := range reference.members {
				for _, member := range typeMembers(holder.decl.Source) {
					if slices.Contains(member.names, name) {
						add(holder, member.text)
					}
				}
			}
		}
	}
	return pieces
}

// textOf returns the source texts of pieces, joined.
func textOf(pieces []dataPiece) string {
	var text strings.Builder
	for _, piece := range pieces {
		text.WriteString(piece.text)
	}
	return text.String()
}

// filesOfNewData returns the paths of the files that hold a changed declaration of the types of pieces, each once.
// Those are every part of such a type and of the types it derives from.
// A declaration is changed when its text differs from that of every declaration the base has of its type.
// sources are the files that pieces were read from, byName are their types by simple name, and baseByName the base's.
func filesOfNewData(pieces []dataPiece, sources []sourceFile, byName, baseByName map[string][]classRef) []string {
	var files []string
	for _, piece := range pieces {
		for _, part := range withBases([]typeDecl{piece.holder.decl}, byName) {
			class := qualifiedName(part.decl)
			inBase := slices.ContainsFunc(baseByName[part.decl.Name], func(ref classRef) bool {
				return qualifiedName(ref.decl) == class && ref.decl.Source == part.decl.Source
			})
			if !inBase {
				files = appendMissing(files, []string{sources[part.file].Rel})
			}
		}
	}
	return files
}

// withBases returns every declaration of the types of decls and of the scanned types they derive from, each once.
func withBases(decls []typeDecl, byName map[string][]classRef) []classRef {
	var all []classRef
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
			all = append(all, part)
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
