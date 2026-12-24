// filter.go judges which selected test classes a `dotnet test` filter expression may select, from their source.

package dotnetimpact

import (
	"slices"
	"sort"
	"strings"
)

// testClass is one selected class and what a filter expression can read of the tests it runs.
type testClass struct {
	term  string
	tests []testCase
}

// testCase is what a filter expression can read of one test.
type testCase struct {
	fullName  openName
	name      openName
	className openName
	traits    traits
}

// openName is a test property's value, or only its start when the test runner may extend it, as with arguments.
type openName struct {
	text string
	open bool
}

// verdict is a three-valued answer to whether an expression selects a test: no, maybe or yes.
// The order makes AND the smaller and OR the larger of two verdicts.
type verdict int

const (
	verdictNo verdict = iota
	verdictMaybe
	verdictYes
)

// TermsUnderFilter returns the terms of the classes that the `dotnet test` filter expression may select.
// They are sorted and without repeats.
// A class is left out only when the expression selects none of the tests the source shows it runs.
// The expression's conditions on `FullyQualifiedName`, `Name`, `ClassName`, `Category` and `TestCategory` are read;
// a condition on any other property may select every test.
// An empty expression, one that does not parse, and a project with no classes leave out no term.
func (p Project) TermsUnderFilter(expression string) []string {
	root, ok := parseFilter(expression)
	if !ok || len(p.classes) == 0 {
		return p.Terms
	}
	var terms []string
	for _, class := range p.classes {
		if slices.ContainsFunc(class.tests, func(test testCase) bool { return root.evaluate(test) != verdictNo }) {
			terms = append(terms, class.term)
		}
	}
	sort.Strings(terms)
	return slices.Compact(terms)
}

// classTests returns what a filter can read of the tests the class decl runs: its own and those it inherits.
// The parts of a partial class count as one class.
// Each test takes the categories of its method and of every class from decl up to the class declaring the method.
// A base outside the scanned sources adds a test whose method name and categories are unknown.
// So does a class showing no test.
// customCategories makes every test's categories unknown.
func classTests(decl typeDecl, byName map[string][]classRef, customCategories bool) []testCase {
	fixture := partialClass(decl, byName)
	class := qualifiedName(decl)
	unknown := testMethod{Open: true}
	var tests []testCase
	visited := map[string]bool{}
	var walk func(current typeDecl, inherited traits)
	walk = func(current typeDecl, inherited traits) {
		visited[qualifiedName(current)] = true
		classTraits := inherited.with(current.Traits)
		for _, method := range current.TestMethods {
			tests = append(tests, newTestCase(class, fixture, method, classTraits.with(method.Traits)))
		}
		if current.Base == "" {
			return
		}
		// A class cannot derive from itself, so a candidate of its own name is a part of it.
		bases := slices.DeleteFunc(slices.Clone(byName[current.Base]), func(base classRef) bool {
			return qualifiedName(base.decl) == qualifiedName(current)
		})
		if len(bases) == 0 {
			tests = append(tests, newTestCase(class, fixture, unknown, traits{Unknown: true}))
			return
		}
		for _, base := range bases {
			if !visited[qualifiedName(base.decl)] {
				walk(partialClass(base.decl, byName), classTraits)
			}
		}
	}
	walk(fixture, traits{Unknown: customCategories})
	if len(tests) == 0 {
		tests = append(tests, newTestCase(class, fixture, unknown, traits{Unknown: true}))
	}
	return tests
}

// partialClass returns decl joined with the other parts of its partial class:
// the `partial` declarations of the same fully qualified name.
// It holds the test methods and categories of every part and the first base a part names,
// and it is open or renamed when a part is.
// A declaration without `partial` is returned as it is.
func partialClass(decl typeDecl, byName map[string][]classRef) typeDecl {
	if !decl.Partial {
		return decl
	}
	class := qualifiedName(decl)
	joined := decl
	joined.TestMethods, joined.Traits = nil, traits{}
	for _, ref := range byName[decl.Name] {
		part := ref.decl
		if !part.Partial || qualifiedName(part) != class {
			continue
		}
		joined.TestMethods = append(joined.TestMethods, part.TestMethods...)
		joined.Traits = joined.Traits.with(part.Traits)
		joined.Open = joined.Open || part.Open
		joined.Renamed = joined.Renamed || part.Renamed
		if joined.Base == "" {
			joined.Base = part.Base
		}
	}
	return joined
}

// newTestCase returns the test of method in class, whose declaration is fixture.
// A name the runner may extend with arguments holds only its start, and a name an attribute gives is not read.
func newTestCase(class string, fixture typeDecl, method testMethod, categories traits) testCase {
	className := openName{text: class, open: fixture.Open}
	if fixture.Renamed {
		className = openName{open: true}
	}
	name := openName{text: method.Name, open: method.Open}
	if method.Renamed {
		name = openName{open: true}
	}
	fullName := openName{text: class + "." + name.text, open: name.open}
	if className.open {
		fullName = className
	}
	return testCase{
		fullName:  fullName,
		name:      name,
		className: className,
		traits:    categories,
	}
}

// with returns the union of t and other.
func (t traits) with(other traits) traits {
	union := traits{Unknown: t.Unknown || other.Unknown}
	for _, source := range []traits{t, other} {
		for property, values := range source.Categories {
			if union.Categories == nil {
				union.Categories = map[string][]string{}
			}
			union.Categories[property] = append(union.Categories[property], values...)
		}
	}
	return union
}

// filterNode is one node of a parsed filter expression:
// an AND or OR of its children, or a single condition when op is zero.
type filterNode struct {
	op        byte
	children  []filterNode
	condition filterCondition
}

// filterCondition is one `<property><operator><value>` condition.
type filterCondition struct {
	// property is lower case.
	property string
	// operator is `=`, `!=`, `~` or `!~`.
	operator string
	value    string
}

// The filter properties whose values the source shows.
const (
	propertyFullName  = "fullyqualifiedname"
	propertyName      = "name"
	propertyClassName = "classname"
)

// evaluate returns whether the expression rooted at n selects test.
func (n filterNode) evaluate(test testCase) verdict {
	switch n.op {
	case '&':
		result := verdictYes
		for _, child := range n.children {
			result = min(result, child.evaluate(test))
		}
		return result
	case '|':
		result := verdictNo
		for _, child := range n.children {
			result = max(result, child.evaluate(test))
		}
		return result
	}
	return n.condition.evaluate(test)
}

// evaluate returns whether the condition c selects test.
// Values compare without regard to case, as `dotnet test` compares them.
func (c filterCondition) evaluate(test testCase) verdict {
	value := strings.ToLower(c.value)
	switch c.property {
	case propertyFullName:
		return matchName(test.fullName, c.operator, value)
	case propertyName:
		return matchName(test.name, c.operator, value)
	case propertyClassName:
		return matchName(test.className, c.operator, value)
	case "category", "testcategory":
		if test.traits.Unknown {
			return verdictMaybe
		}
		return matchValues(test.traits.Categories[c.property], c.operator, value)
	}
	return verdictMaybe
}

// matchName returns whether the operator selects a test whose property is name, for the lower-case value.
func matchName(name openName, operator, value string) verdict {
	text := strings.ToLower(name.text)
	equal := verdictOf(text == value)
	if name.open {
		equal = verdictNo
		if strings.HasPrefix(value, text) {
			equal = verdictMaybe
		}
	}
	contains := verdictOf(strings.Contains(text, value))
	if name.open && contains == verdictNo {
		contains = verdictMaybe
	}
	return applyOperator(operator, equal, contains)
}

// matchValues returns whether the operator selects a test whose property holds values, for the lower-case value.
// A property with no value is selected by neither `=` nor `~`.
func matchValues(values []string, operator, value string) verdict {
	equal := verdictOf(slices.ContainsFunc(values, func(v string) bool { return strings.ToLower(v) == value }))
	contains := verdictOf(slices.ContainsFunc(values, func(v string) bool { return strings.Contains(strings.ToLower(v), value) }))
	return applyOperator(operator, equal, contains)
}

// applyOperator returns the verdict of operator from the verdicts of equality and containment.
func applyOperator(operator string, equal, contains verdict) verdict {
	switch operator {
	case "=":
		return equal
	case "!=":
		return verdictYes - equal
	case "~":
		return contains
	default:
		return verdictYes - contains
	}
}

// verdictOf returns yes for true and no for false.
func verdictOf(b bool) verdict {
	if b {
		return verdictYes
	}
	return verdictNo
}

// parseFilter parses a `dotnet test` filter expression.
// `&` binds tighter than `|`, parentheses group, and a backslash escapes the character after it.
// A condition with no operator is `FullyQualifiedName~` and the condition.
// ok is false for an empty expression and for one that does not parse.
func parseFilter(expression string) (filterNode, bool) {
	parser := filterParser{tokens: filterTokens(expression)}
	root, ok := parser.or()
	return root, ok && parser.next == len(parser.tokens)
}

// filterParser is a position in the tokens of a filter expression.
type filterParser struct {
	tokens []string
	next   int
}

// or parses conditions or groups joined by `|`.
func (p *filterParser) or() (filterNode, bool) {
	return p.joined('|', p.and)
}

// and parses conditions or groups joined by `&`.
func (p *filterParser) and() (filterNode, bool) {
	return p.joined('&', p.operand)
}

// joined parses one or more operands joined by op.
func (p *filterParser) joined(op byte, operand func() (filterNode, bool)) (filterNode, bool) {
	node := filterNode{op: op}
	for {
		child, ok := operand()
		if !ok {
			return filterNode{}, false
		}
		node.children = append(node.children, child)
		if p.next == len(p.tokens) || p.tokens[p.next] != string(op) {
			break
		}
		p.next++
	}
	if len(node.children) == 1 {
		return node.children[0], true
	}
	return node, true
}

// operand parses a parenthesised expression or one condition.
func (p *filterParser) operand() (filterNode, bool) {
	if p.next == len(p.tokens) {
		return filterNode{}, false
	}
	token := p.tokens[p.next]
	p.next++
	switch token {
	case "(":
		node, ok := p.or()
		if !ok || p.next == len(p.tokens) || p.tokens[p.next] != ")" {
			return filterNode{}, false
		}
		p.next++
		return node, true
	case ")", "&", "|":
		return filterNode{}, false
	}
	condition, ok := parseCondition(token)
	return filterNode{condition: condition}, ok
}

// filterTokens splits expression at each unescaped `(`, `)`, `&` and `|`, which become tokens of their own.
// The text between them is a condition token, escapes kept; blank text makes no token.
func filterTokens(expression string) []string {
	var tokens []string
	var current strings.Builder
	flush := func() {
		if strings.TrimSpace(current.String()) != "" {
			tokens = append(tokens, current.String())
		}
		current.Reset()
	}
	for i := 0; i < len(expression); i++ {
		c := expression[i]
		switch {
		case c == '\\' && i+1 < len(expression):
			current.WriteByte(c)
			current.WriteByte(expression[i+1])
			i++
		case strings.IndexByte("()&|", c) >= 0:
			flush()
			tokens = append(tokens, string(c))
		default:
			current.WriteByte(c)
		}
	}
	flush()
	return tokens
}

// parseCondition parses one condition token, whose escapes are still in place.
// It takes the first unescaped operator; a second makes the condition invalid, as does an empty property or value.
func parseCondition(token string) (filterCondition, bool) {
	start, operator := -1, ""
	for i := 0; i < len(token); i++ {
		found := ""
		switch {
		case token[i] == '\\':
			i++
			continue
		case strings.HasPrefix(token[i:], "!="), strings.HasPrefix(token[i:], "!~"):
			found = token[i : i+2]
		case token[i] == '=' || token[i] == '~':
			found = token[i : i+1]
		default:
			continue
		}
		if start >= 0 {
			return filterCondition{}, false
		}
		start, operator = i, found
		i += len(found) - 1
	}
	if start < 0 {
		value := unescapeFilter(strings.TrimSpace(token))
		return filterCondition{property: propertyFullName, operator: "~", value: value}, value != ""
	}
	property := strings.ToLower(strings.TrimSpace(token[:start]))
	value := unescapeFilter(strings.TrimSpace(token[start+len(operator):]))
	return filterCondition{property: property, operator: operator, value: value}, property != "" && value != ""
}

// unescapeFilter drops each escaping backslash of text.
func unescapeFilter(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			i++
		}
		out.WriteByte(text[i])
	}
	return out.String()
}
