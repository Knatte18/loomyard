// source.go reads one source file into its identifier set and its type declarations, with their test attributes.

package dotnetimpact

import (
	"path"
	"slices"
	"strings"
)

// typeDecl is one type a source file declares.
type typeDecl struct {
	// Name is the type's name without its type parameters.
	Name string
	// Pos is the byte offset of the declaration's keyword in the source.
	Pos int
	// Namespace is the enclosing namespaces joined by `.`, empty when there are none.
	Namespace string
	// Outer are the names of the enclosing types, outermost first.
	Outer []string
	// Kind is `class`, `struct`, `interface`, `record`, `record struct`, `enum` or `delegate`.
	// A `record class` has the kind `record`.
	// The type of a Razor file has the kind `component`.
	Kind string
	// Abstract reports an `abstract` modifier.
	Abstract bool
	// Partial reports a `partial` modifier.
	Partial bool
	// Base is the base list's first name without generic arguments or qualifier; empty when there is none and for an enum.
	Base string
	// TestAttributed reports a `TestFixture` or `TestClass` attribute on the type.
	TestAttributed bool
	// SetUpFixture reports a `SetUpFixture` attribute on the type, whose code runs around other classes' tests.
	SetUpFixture bool
	// APIController reports an `ApiController` attribute on the type.
	APIController bool
	// HasTestMethod reports a member carrying a test-method attribute.
	HasTestMethod bool
	// TestMethods are the type's own methods that carry a test-method attribute, in source order.
	TestMethods []testMethod
	// Open reports a name the test runner may extend with arguments: the type is generic or a fixture that takes them.
	Open bool
	// Renamed reports a fixture attribute whose argument or source data may name the fixture.
	// The runner's name for it is then not read.
	Renamed bool
	// Traits are the categories the type's own attributes give every test it runs.
	Traits traits
	// Source is the declaration's source text, from its keyword to the end of its body.
	Source string
}

// isClass reports whether the type is a class, a record class among them.
func (d typeDecl) isClass() bool {
	return d.Kind == "class" || d.Kind == "record"
}

// testMethod is one method of a type that carries a test-method attribute.
type testMethod struct {
	// Name is the method's name without type parameters.
	Name string
	// Pos is the byte offset of the name in the source.
	Pos int
	// Text is the method's source text, from the opening `[` of its first attribute list to the end of its body.
	Text string
	// Start is the byte offset of Text in the source.
	Start int
	// Open reports a name the test runner may extend with arguments: the method is generic or takes parameters.
	Open bool
	// Renamed reports a test attribute argument that names the test, so the runner's name for it is not read.
	Renamed bool
	// Traits are the categories the method's own attributes give it.
	Traits traits
}

// traits are the test categories that attributes give one test, or every test of a type.
type traits struct {
	// Categories maps a lower-case filter property, `category` or `testcategory`, to the values attributes give it.
	Categories map[string][]string
	// Unknown reports an attribute whose categories the source does not spell out, such as one taking a constant.
	Unknown bool
}

// sourceFile is the read of one C# or Razor source file.
type sourceFile struct {
	// Rel is the file's slash path relative to the tier's `dir`.
	Rel string
	// Identifiers is the set of every identifier token in the file, keywords included.
	Identifiers map[string]bool
	// Types are the file's type declarations in source order.
	Types []typeDecl
	// Extensions are the names of the extension members the file declares, in source order.
	Extensions []string
	// GlobalUsings are the identifiers of the file's `global using` directives that name a type.
	GlobalUsings map[string]bool
	// Collections are the link names of the xUnit test collections the file defines under a string.
	Collections []string
	// CollectionUses are the link names of the collections the file's test classes may join; Identifiers holds them too.
	CollectionUses []string
	// Served are the identifiers in the type arguments of the generic interfaces the file's types name as a base.
	Served []string
	// Binding reports a `Binding` attribute, which makes a class one of step definitions for `.feature` files.
	Binding bool
	// Initializer reports a method that runs before any test of its assembly:
	// one with a `ModuleInitializer` or an `AssemblyInitialize` attribute.
	Initializer bool
	// TopLevel reports statements outside every type, which make the file the project's `Program`.
	TopLevel bool
	// CustomCategories reports a file through which a test may get a category no attribute on it spells out:
	// it declares a category or trait attribute type, or gives one to its whole assembly or module.
	CustomCategories bool
	// Unsettled reports conditional compilation whose declarations, or their names, cannot all be told.
	// Such are branches that leave different numbers of braces open,
	// and a group whose branches leave different namespaces or types open beside another group.
	Unsettled bool
}

// declaresNothing reports whether the file declares no type and no extension member.
// Top-level statements do not count, since nothing says what a change to them reaches.
func (s sourceFile) declaresNothing() bool {
	return len(s.Types) == 0 && len(s.Extensions) == 0
}

// declaredNames returns the names by which another file uses what the file declares: its types and extension members.
// A file of top-level statements also declares `Program`.
// A class whose name ends in `Attribute` also counts under the name without that ending, as an attribute list spells it.
func (s sourceFile) declaredNames() []string {
	names := make([]string, 0, len(s.Types)+len(s.Extensions)+1)
	if s.TopLevel {
		names = append(names, programName)
	}
	for _, decl := range s.Types {
		names = append(names, decl.Name)
		if short, ok := attributeShortName(decl.Name); ok && decl.Kind == "class" {
			names = append(names, short)
		}
	}
	return append(names, s.Extensions...)
}

// attributeShortName returns name without its `Attribute` ending, as an attribute list spells a class of that name.
// ok is false for a name without the ending and for the bare name `Attribute`.
func attributeShortName(name string) (short string, ok bool) {
	short, ok = strings.CutSuffix(name, "Attribute")
	return short, ok && short != ""
}

// attribute is one attribute of an attribute list.
type attribute struct {
	// name is the attribute's last name segment without an `Attribute` suffix.
	name string
	// args are the attribute's arguments, set when literal is.
	args []string
	// literal reports that every argument, if any, is a plain string literal.
	literal bool
	// hasArgs reports an argument list with something in it.
	hasArgs bool
	// namesCategory reports an argument list naming a `Category` or `Traits` identifier, as a named argument does.
	namesCategory bool
	// namesTest reports a `TestName`, `DisplayName` or `DynamicDataDisplayName` named argument.
	// Such an argument gives a test or fixture its runner name.
	namesTest bool
}

var (
	typeAttributes = []string{"TestFixture", "TestClass"}
	// setUpAttributes mark a class whose code runs around the tests of its namespace.
	setUpAttributes = []string{"SetUpFixture"}
	// frameworkMethodAttributes are the test-method attributes whose arguments are known to name a test or not.
	frameworkMethodAttributes = []string{"Test", "TestCase", "TestCaseSource", "Theory", "Fact", "TestMethod", "DataTestMethod"}
	typeKeywords              = []string{"class", "struct", "interface", "enum", "record"}
	// categoryAttributes are the attributes that give categories to every test of an assembly or module they target.
	categoryAttributes = []string{"Category", "TestCategory", "Trait", "AssemblyTrait", "Property"}
	// categoryAttributeBases are the base types of a custom category attribute type.
	categoryAttributeBases = []string{"Category", "TestCategory", "TestCategoryBase"}
	// traitAttributeAncestors are the bases that make a type naming one in its base list a category or trait attribute type.
	// A base list spells them in full.
	traitAttributeAncestors = []string{"ITraitAttribute", "PropertyAttribute"}
	// namedTestAttributes are the attributes whose named argument may name a test.
	namedTestAttributes = slices.Concat(frameworkMethodAttributes, []string{"DataRow", "DynamicData"})
	// dataSourceAttributes are the attributes whose source data can give a test or fixture categories.
	dataSourceAttributes = []string{"TestCaseSource", "TestFixtureSource"}
)

// frameKind is what an open brace of the file starts: a namespace body, a type body or any other block.
type frameKind int

const (
	frameBlock frameKind = iota
	frameNamespace
	frameType
)

// frame is one open brace of the file: a namespace body, a type body or any other block.
type frame struct {
	kind frameKind
	name string
	// decl indexes sourceFile.Types for a type frame.
	decl int
}

// sourceParser is the parse state over the tokens of one file.
type sourceParser struct {
	// src is the source text the tokens' pos offsets index.
	src    string
	tokens []token
	i      int
	file   sourceFile
	frames []frame
	// testAttributes are the test-method attributes the project declares.
	testAttributes testAttributeNames
	// fileNamespace is the file-scoped `namespace X;`, which applies to the rest of the file.
	fileNamespace string
	// pending are the attribute names collected since the last member boundary.
	pending map[string]bool
	// pendingTraits are the categories those attributes give.
	// A test-method attribute that is no framework's own leaves them unknown, since its code may give one.
	pendingTraits traits
	// pendingOpen reports a fixture attribute among them that takes arguments.
	pendingOpen bool
	// pendingRenamedFixture reports a fixture attribute among them that names the fixture, or whose source data may.
	pendingRenamedFixture bool
	// pendingRenamed reports a test attribute among them whose argument names the test.
	// A data source among them sets it too, since its data may name the test.
	// So does a test-method attribute that is no framework's own, since its code may name the test.
	pendingRenamed bool
	// attributeEnd is the token index just past the last attribute list, where a following list is still an attribute list.
	attributeEnd int
	// memberStart is the source offset of the `[` that opened the current member's first attribute list.
	memberStart int
	// testMember reports that the current member carries a test-method attribute and its method has not been read yet.
	testMember bool
}

// parseSource reads the C# source data of the file rel into its identifier set, type declarations and extension members.
// A file holding conditional compilation leaves the categories of every type and test method it declares unknown.
// The attributes of every branch count, since which branch builds cannot be told.
// A method is a test when an attribute's name alone says so.
func parseSource(rel string, data []byte) sourceFile {
	return parseSourceMarking(rel, data, nil)
}

// parseSourceMarking reads the C# or Razor source data of the file rel into its identifiers, types and extension members.
// An attribute marks a test method by its name alone or by being in declared.
// A file holding conditional compilation leaves the categories of every type and test method it declares unknown.
// The declarations and attributes of every branch count, since which branch builds cannot be told.
func parseSourceMarking(rel string, data []byte, declared testAttributeNames) sourceFile {
	data = utf8Text(data)
	if path.Ext(rel) == razorExtension {
		return parseRazor(rel, data)
	}
	tokens, directives := lex(data)
	text := parseBranches(tokens, directives)
	readings := text.readings()
	file := parseReading(rel, string(data), readings[0], declared)
	for _, reading := range readings[1:] {
		file.joinReading(string(data), parseReading(rel, string(data), reading, declared))
	}
	file.Identifiers = map[string]bool{}
	for _, t := range tokens {
		if t.ident {
			file.Identifiers[t.text] = true
		}
	}
	for _, collection := range file.CollectionUses {
		file.Identifiers[collection] = true
	}
	if len(directives) == 0 {
		return file
	}
	file.sortDeclarations()
	_, settled := text.braceDepth()
	file.Unsettled = !settled || text.namesUnsettled(string(data))
	for i := range file.Types {
		decl := &file.Types[i]
		decl.Traits.Unknown = true
		for j := range decl.TestMethods {
			decl.TestMethods[j].Traits.Unknown = true
		}
	}
	return file
}

// parseReading returns what tokens, one reading of the source text src of the file rel, declare.
// It leaves the file's identifiers unset.
func parseReading(rel, src string, tokens []token, declared testAttributeNames) sourceFile {
	p := parseTokens(rel, src, tokens, declared)
	p.file.Extensions = p.extensionMembers()
	p.file.GlobalUsings = p.globalUsingNames()
	return p.file
}

// parseTokens returns the parser that has read all of tokens, a stream of the source text src of the file rel.
// Its open braces and file-scoped namespace are those the stream leaves in force.
func parseTokens(rel, src string, tokens []token, declared testAttributeNames) *sourceParser {
	p := &sourceParser{
		src:            src,
		tokens:         tokens,
		file:           sourceFile{Rel: rel},
		testAttributes: declared,
		pending:        map[string]bool{},
		attributeEnd:   -1,
	}
	for p.i < len(p.tokens) {
		p.file.TopLevel = p.file.TopLevel || p.startsTopLevelStatement()
		p.step()
	}
	return p
}

// step handles the token at the cursor and advances past what it consumed.
func (p *sourceParser) step() {
	t := p.tokens[p.i]
	switch {
	case p.isPunct(p.i, "{"):
		p.frames = append(p.frames, frame{kind: frameBlock})
		p.endMember()
		p.i++
	case p.isPunct(p.i, "}"):
		if len(p.frames) > 0 {
			p.frames = p.frames[:len(p.frames)-1]
		}
		p.endMember()
		p.i++
	case p.isPunct(p.i, ";"):
		p.endMember()
		p.i++
	case p.isPunct(p.i, "[") && p.startsAttributeList():
		p.attributeList()
	case p.isPunct(p.i, "(") && p.testMember && p.inTypeBody():
		p.testMethod()
	case t.ident && t.text == "namespace" && !p.after("."):
		p.namespaceDecl()
	case p.isIdent(p.i, "delegate"):
		p.delegateDecl()
	case t.ident && slices.Contains(typeKeywords, t.text) && p.startsTypeDecl():
		p.typeDecl()
	default:
		p.i++
	}
}

// after reports whether the token before the cursor is the punctuation text.
func (p *sourceParser) after(text string) bool {
	return p.i > 0 && !p.tokens[p.i-1].ident && p.tokens[p.i-1].text == text
}

// startsAttributeList reports whether a `[` at the cursor opens an attribute list: it sits where a member starts.
func (p *sourceParser) startsAttributeList() bool {
	if p.i == 0 || p.i == p.attributeEnd {
		return true
	}
	previous := p.tokens[p.i-1]
	return !previous.ident && (previous.text == "{" || previous.text == "}" || previous.text == ";")
}

// attributeList reads the attribute list at the cursor.
// The names land in the pending set, their categories in the pending traits and their links in the file,
// and a test-method attribute marks the enclosing type.
// A list with a target prefix, such as `[assembly: X]`, sets none of them;
// an assembly or module list naming a category attribute marks the file's categories custom.
func (p *sourceParser) attributeList() {
	end := p.matching(p.i, "[", "]")
	if p.i != p.attributeEnd {
		p.memberStart = p.tokens[p.i].pos
		p.testMember = false
	}
	p.attributeEnd = end + 1
	defer func() { p.i = end + 1 }()

	targeted := p.isPunct(p.i+2, ":") && p.tokens[p.i+1].ident && !p.isPunct(p.i+3, ":")
	first := p.i + 1
	if targeted {
		first = p.i + 3
	}
	var attributes []attribute
	for start := first; start < end; {
		stop := p.nextComma(start, end)
		a := p.attribute(start, stop)
		attributes = append(attributes, a)
		if !targeted {
			p.attributeLinks(a.name, start, stop)
		}
		start = stop + 1
	}
	if targeted {
		target := p.tokens[p.i+1].text
		if (target == "assembly" || target == "module") && slices.ContainsFunc(attributes, func(a attribute) bool { return slices.Contains(categoryAttributes, a.name) }) {
			p.file.CustomCategories = true
		}
		return
	}
	for _, a := range attributes {
		p.pending[a.name] = true
		p.addTraits(a)
		if (a.name == "TestFixture" && a.hasArgs) || a.name == "TestFixtureSource" {
			p.pendingOpen = true
		}
		if (a.name == "TestFixture" && a.namesTest) || a.name == "TestFixtureSource" {
			p.pendingRenamedFixture = true
		}
		marksTest := p.testAttributes.marksTest(a.name)
		// MSTest's `TestMethod("x")` takes the display name as its one positional argument.
		if (a.namesTest && slices.Contains(namedTestAttributes, a.name)) || slices.Contains(dataSourceAttributes, a.name) ||
			((a.name == "TestMethod" || a.name == "DataTestMethod") && a.hasArgs) {
			p.pendingRenamed = true
		}
		if marksTest && !slices.Contains(frameworkMethodAttributes, a.name) {
			p.pendingRenamed = true
			p.pendingTraits.Unknown = true
		}
		if marksTest {
			p.markTestMethod()
			p.testMember = p.inTypeBody()
		}
	}
}

// attribute reads the attribute whose tokens run from start up to stop.
func (p *sourceParser) attribute(start, stop int) attribute {
	a := attribute{name: strings.TrimSuffix(p.lastQualifiedName(start), "Attribute"), literal: true}
	open := start
	for open < stop && !p.isPunct(open, "(") {
		open++
	}
	if open == stop {
		return a
	}
	closing := p.matching(open, "(", ")")
	if closing <= open {
		return attribute{name: a.name, hasArgs: true}
	}
	text := p.src[p.tokens[open].pos+1 : p.tokens[closing].pos]
	a.hasArgs = strings.TrimSpace(text) != ""
	a.args, a.literal = stringLiterals(text)
	for i := open + 1; i < closing; i++ {
		if !p.tokens[i].ident {
			continue
		}
		switch p.tokens[i].text {
		case "Category", "Traits":
			a.namesCategory = true
		case "TestName", "DisplayName", "DynamicDataDisplayName":
			if p.isPunct(i+1, "=") && !p.isPunct(i+2, "=") {
				a.namesTest = true
			}
		}
	}
	return a
}

// addTraits adds the categories the attribute a gives to the pending traits.
// NUnit's `Category`, and its `Property` whose first argument is `Category`, give both category properties.
// MSTest's `TestCategory` gives the `testcategory` one, and xUnit's `Trait` the one its first argument names.
// Such an attribute whose arguments are not plain string literals makes the pending traits unknown.
// So does a data source attribute, or any other attribute whose arguments name a category.
func (p *sourceParser) addTraits(a attribute) {
	add := func(property, value string) {
		if p.pendingTraits.Categories == nil {
			p.pendingTraits.Categories = map[string][]string{}
		}
		p.pendingTraits.Categories[property] = append(p.pendingTraits.Categories[property], value)
	}
	switch {
	case a.name == "Category" && a.literal && len(a.args) == 1:
		add("category", a.args[0])
		add("testcategory", a.args[0])
	case a.name == "TestCategory" && a.literal && len(a.args) > 0:
		for _, value := range a.args {
			add("testcategory", value)
		}
	case a.name == "Trait" && a.literal && len(a.args) == 2:
		if property := strings.ToLower(a.args[0]); property == "category" || property == "testcategory" {
			add(property, a.args[1])
		}
	case a.name == "Property" && a.literal && len(a.args) == 2:
		if a.args[0] == "Category" {
			add("category", a.args[1])
			add("testcategory", a.args[1])
		}
	case a.name == "Category", a.name == "TestCategory", a.name == "Trait", a.name == "Property", slices.Contains(dataSourceAttributes, a.name), a.namesCategory:
		p.pendingTraits.Unknown = true
	}
}

// stringLiterals returns the values of text, a comma-separated list of plain or verbatim string literals.
// ok is false when text holds anything else, such as a constant, an interpolated or raw string, or an unknown escape.
func stringLiterals(text string) (values []string, ok bool) {
	rest := strings.TrimSpace(text)
	for rest != "" {
		verbatim := strings.HasPrefix(rest, `@"`)
		if verbatim {
			rest = rest[1:]
		}
		if !strings.HasPrefix(rest, `"`) {
			return nil, false
		}
		var value strings.Builder
		i := 1
		for ; i < len(rest) && (rest[i] != '"' || (verbatim && strings.HasPrefix(rest[i:], `""`))); i++ {
			switch {
			case rest[i] == '"':
				value.WriteByte('"')
				i++
			case rest[i] == '\\' && !verbatim:
				i++
				if i == len(rest) || !strings.ContainsRune(`"\'`, rune(rest[i])) {
					return nil, false
				}
				value.WriteByte(rest[i])
			default:
				value.WriteByte(rest[i])
			}
		}
		if i == len(rest) {
			return nil, false
		}
		values = append(values, value.String())
		rest = strings.TrimSpace(rest[i+1:])
		if rest == "" {
			break
		}
		if !strings.HasPrefix(rest, ",") {
			return nil, false
		}
		rest = strings.TrimSpace(rest[1:])
		if rest == "" {
			return nil, false
		}
	}
	return values, true
}

// endMember forgets the attributes, their categories and the test-method mark of the member that just ended.
func (p *sourceParser) endMember() {
	clear(p.pending)
	p.pendingTraits = traits{}
	p.pendingOpen = false
	p.pendingRenamedFixture = false
	p.pendingRenamed = false
	p.testMember = false
}

// inTypeBody reports whether the innermost open brace is a type body.
func (p *sourceParser) inTypeBody() bool {
	return len(p.frames) > 0 && p.frames[len(p.frames)-1].kind == frameType
}

// testMethod reads the method whose `(` is at the cursor, for a member that carries a test-method attribute.
// The method is recorded on the type whose body the cursor is in, and its body is skipped.
// A `(` with no name before it records nothing.
func (p *sourceParser) testMethod() {
	open := p.i
	nameIndex := open - 1
	if p.isPunct(nameIndex, ">") {
		nameIndex = p.matchingBackward(nameIndex, "<", ">") - 1
	}
	if nameIndex < 0 || !p.tokens[nameIndex].ident {
		p.testMember = false
		p.i++
		return
	}
	closing := p.matching(open, "(", ")")
	end := p.methodEnd(closing + 1)
	endToken := p.tokens[end]
	decl := &p.file.Types[p.frames[len(p.frames)-1].decl]
	decl.TestMethods = append(decl.TestMethods, testMethod{
		Name:    p.tokens[nameIndex].text,
		Pos:     p.tokens[nameIndex].pos,
		Text:    p.src[p.memberStart : endToken.pos+len(endToken.text)],
		Start:   p.memberStart,
		Open:    nameIndex != open-1 || closing != open+1,
		Renamed: p.pendingRenamed,
		Traits:  p.pendingTraits,
	})
	p.endMember()
	p.i = end + 1
}

// methodEnd returns the index of the token that ends the method whose parameter list closed just before start.
// A block body ends at its closing brace, an expression body at its `;`, and a bodiless method at its `;`.
// It returns the last token index when the method never ends.
func (p *sourceParser) methodEnd(start int) int {
	for i := start; i < len(p.tokens); i++ {
		switch {
		case p.isPunct(i, "{"):
			return p.matching(i, "{", "}")
		case p.isPunct(i, ";"):
			return i
		case p.isPunct(i, "=") && p.isPunct(i+1, ">"):
			return p.statementEnd(i + 2)
		}
	}
	return len(p.tokens) - 1
}

// statementEnd returns the index of the first `;` at bracket depth zero from start, or the last token index.
func (p *sourceParser) statementEnd(start int) int {
	depth := 0
	for i := start; i < len(p.tokens); i++ {
		if p.tokens[i].ident {
			continue
		}
		switch p.tokens[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ";":
			if depth == 0 {
				return i
			}
		}
	}
	return len(p.tokens) - 1
}

// matchingBackward returns the index of the open token matching the closing token at index, or -1 when there is none.
func (p *sourceParser) matchingBackward(index int, open, closing string) int {
	depth := 0
	for i := index; i >= 0; i-- {
		if p.tokens[i].ident {
			continue
		}
		switch p.tokens[i].text {
		case closing:
			depth++
		case open:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// lastQualifiedName returns the last segment of the possibly namespace-qualified name at start.
// Generic and call arguments after the name are left out.
func (p *sourceParser) lastQualifiedName(start int) string {
	name := ""
	for i := start; i < len(p.tokens) && p.tokens[i].ident; {
		name = p.tokens[i].text
		switch {
		case p.isPunct(i+1, "."):
			i += 2
		case p.isPunct(i+1, ":") && p.isPunct(i+2, ":"):
			i += 3
		default:
			return name
		}
	}
	return name
}

// nextComma returns the index of the first comma at nesting depth zero between start and end, or end when there is none.
func (p *sourceParser) nextComma(start, end int) int {
	depth := 0
	for i := start; i < end; i++ {
		t := p.tokens[i]
		if t.ident {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				return i
			}
		}
	}
	return end
}

// markTestMethod records a test-method attribute on the type whose body the cursor is in.
func (p *sourceParser) markTestMethod() {
	if p.inTypeBody() {
		p.file.Types[p.frames[len(p.frames)-1].decl].HasTestMethod = true
	}
}

// namespaceDecl reads a `namespace` declaration at the cursor.
func (p *sourceParser) namespaceDecl() {
	name, next := p.qualifiedName(p.i + 1)
	switch {
	case name == "":
		p.i++
	case p.isPunct(next, "{"):
		p.frames = append(p.frames, frame{kind: frameNamespace, name: name})
		p.i = next + 1
	case p.isPunct(next, ";"):
		p.fileNamespace = name
		p.i = next + 1
	default:
		p.i++
	}
}

// qualifiedName reads the dot-joined name starting at start and returns it with the index after it.
func (p *sourceParser) qualifiedName(start int) (string, int) {
	var segments []string
	i := start
	for i < len(p.tokens) && p.tokens[i].ident {
		segments = append(segments, p.tokens[i].text)
		if !p.isPunct(i+1, ".") {
			return strings.Join(segments, "."), i + 1
		}
		i += 2
	}
	return strings.Join(segments, "."), i
}

// startsTypeDecl reports whether the keyword at the cursor declares a type.
// It is false for a keyword that constrains a type parameter or names a variable.
func (p *sourceParser) startsTypeDecl() bool {
	if p.after(":") || p.after(",") || p.after(".") {
		return false
	}
	name, next := p.declaredName()
	if name == "" {
		return false
	}
	if p.tokens[p.i].text != "record" {
		return true
	}
	// `record` is also an ordinary identifier, as in `foreach (var record in rs)` or `record is { X: 1 }`;
	// a record declaration's name is no operator keyword and is followed by one of these.
	switch name {
	case "in", "is", "as", "when":
		return false
	}
	for _, follower := range []string{"(", "<", ":", "{", ";"} {
		if p.isPunct(next, follower) {
			return true
		}
	}
	return false
}

// declaredName returns the declared type's name and the index of the token after it, for the type keyword at the cursor.
// It returns an empty name when no identifier follows.
func (p *sourceParser) declaredName() (string, int) {
	i := p.i + 1
	if p.tokens[p.i].text == "record" && i < len(p.tokens) && p.tokens[i].ident && (p.tokens[i].text == "struct" || p.tokens[i].text == "class") {
		i++
	}
	if i < len(p.tokens) && p.tokens[i].ident {
		return p.tokens[i].text, i + 1
	}
	return "", i
}

// typeDecl reads the type declaration whose keyword is at the cursor, then moves into its body.
func (p *sourceParser) typeDecl() {
	keyword := p.tokens[p.i].text
	kind := keyword
	if keyword == "record" && p.tokens[p.i+1].text == "struct" {
		kind = "record struct"
	}
	name, next := p.declaredName()
	decl := typeDecl{
		Name:           name,
		Pos:            p.tokens[p.i].pos,
		Namespace:      p.namespace(),
		Outer:          p.outerTypes(),
		Kind:           kind,
		Abstract:       p.hasModifier("abstract"),
		Partial:        p.hasModifier("partial"),
		TestAttributed: p.hasPending(typeAttributes),
		SetUpFixture:   p.hasPending(setUpAttributes),
		APIController:  p.pending["ApiController"],
		Renamed:        p.pendingRenamedFixture,
		Traits:         p.pendingTraits,
	}
	afterName := next
	next = p.skipTypeParameters(next)
	decl.Open = p.pendingOpen || next != afterName
	if p.isPunct(next, "(") {
		next = p.matching(next, "(", ")") + 1
	}
	if p.isPunct(next, ":") && kind != "enum" {
		decl.Base = p.lastQualifiedName(next + 1)
		p.file.Served = append(p.file.Served, p.servedTypes(next+1)...)
	}
	if slices.Contains(categoryAttributeBases, strings.TrimSuffix(decl.Base, "Attribute")) || p.pending["TraitDiscoverer"] {
		p.file.CustomCategories = true
	}
	headEnd := p.typeHeadEnd(next)
	for _, t := range p.tokens[next:headEnd] {
		if t.ident && slices.Contains(traitAttributeAncestors, t.text) {
			p.file.CustomCategories = true
		}
	}
	last := min(headEnd, len(p.tokens)-1)
	if p.isPunct(headEnd, "{") {
		last = p.matching(headEnd, "{", "}")
	}
	decl.Source = p.src[p.tokens[p.i].pos : p.tokens[last].pos+len(p.tokens[last].text)]
	p.file.Types = append(p.file.Types, decl)
	p.endMember()
	if p.isPunct(headEnd, "{") {
		p.frames = append(p.frames, frame{kind: frameType, name: name, decl: len(p.file.Types) - 1})
	}
	p.i = headEnd + 1
}

// typeHeadEnd returns the index of the `{` or `;` that ends the head of a type declaration, for a start inside that head.
// One inside parentheses, such as in an argument to the base constructor, ends no head.
// It returns the index of the last token when parentheses never close and that token is no `)`.
// It returns the number of tokens when the head otherwise never ends.
func (p *sourceParser) typeHeadEnd(start int) int {
	for i := start; i < len(p.tokens); i++ {
		switch {
		case p.isPunct(i, "("):
			end := p.matching(i, "(", ")")
			if !p.isPunct(end, ")") {
				return end
			}
			i = end
		case p.isPunct(i, "{"), p.isPunct(i, ";"):
			return i
		}
	}
	return len(p.tokens)
}

// delegateDecl reads the delegate declaration whose keyword is at the cursor, up to its constraints or its `;`.
// An anonymous method and a function pointer type declare nothing, and only their keyword is passed over.
func (p *sourceParser) delegateDecl() {
	head := p.headEnd(p.i+1, len(p.tokens))
	names := p.appendMemberBefore(nil, p.i+1, head)
	ends := p.isPunct(head, ";") || p.isIdent(head, "where")
	if len(names) == 0 || !ends || !p.isPunct(head-1, ")") || p.isPunct(p.i+1, "*") {
		p.i++
		return
	}
	p.file.Types = append(p.file.Types, typeDecl{Name: names[0], Pos: p.tokens[p.i].pos, Namespace: p.namespace(), Outer: p.outerTypes(), Kind: "delegate"})
	p.i = head
}

// skipTypeParameters returns the index after the `<...>` at start, or start when there is none.
func (p *sourceParser) skipTypeParameters(start int) int {
	if !p.isPunct(start, "<") {
		return start
	}
	return p.matching(start, "<", ">") + 1
}

// hasModifier reports whether the identifiers directly before the cursor include modifier.
func (p *sourceParser) hasModifier(modifier string) bool {
	for i := p.i - 1; i >= 0 && p.tokens[i].ident; i-- {
		if p.tokens[i].text == modifier {
			return true
		}
	}
	return false
}

// hasPending reports whether any of names is a pending attribute.
func (p *sourceParser) hasPending(names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return p.pending[name] })
}

// namespace returns the file's current namespace: the file-scoped one followed by every open namespace block.
func (p *sourceParser) namespace() string {
	var segments []string
	if p.fileNamespace != "" {
		segments = append(segments, p.fileNamespace)
	}
	for _, f := range p.frames {
		if f.kind == frameNamespace {
			segments = append(segments, f.name)
		}
	}
	return strings.Join(segments, ".")
}

// outerTypes returns the names of the open type frames, outermost first.
func (p *sourceParser) outerTypes() []string {
	var names []string
	for _, f := range p.frames {
		if f.kind == frameType {
			names = append(names, f.name)
		}
	}
	return names
}

// isPunct reports whether the token at index is the punctuation text.
func (p *sourceParser) isPunct(index int, text string) bool {
	return index >= 0 && index < len(p.tokens) && !p.tokens[index].ident && p.tokens[index].text == text
}

// isIdent reports whether the token at index is the identifier or keyword text.
func (p *sourceParser) isIdent(index int, text string) bool {
	return index >= 0 && index < len(p.tokens) && p.tokens[index].ident && p.tokens[index].text == text
}

// matching returns the index of the token closing the open at index, or the last token index when it never closes.
func (p *sourceParser) matching(index int, open, closing string) int {
	depth := 0
	for i := index; i < len(p.tokens); i++ {
		if p.tokens[i].ident {
			continue
		}
		switch p.tokens[i].text {
		case open:
			depth++
		case closing:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(p.tokens) - 1
}
