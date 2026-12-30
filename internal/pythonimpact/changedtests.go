// changedtests.go declares ChangedTests, which names the pytest test functions a diff adds or changes.

package pythonimpact

import (
	"bytes"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// isTestFile reports whether the slash-separated path names a file pytest collects under its default `python_files`.
func isTestFile(file string) bool {
	base := path.Base(file)
	return path.Ext(base) == ".py" && (strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py"))
}

// The name prefixes of the functions and classes pytest collects as tests by default.
const (
	testFunctionPrefix = "test"
	testClassPrefix    = "Test"
)

// unittestCaseSuffix ends the name of `unittest.TestCase` and, by custom, of the base classes built on it.
const unittestCaseSuffix = "TestCase"

// fixtureDecorator is the last name of a decorator that makes a function a pytest fixture, such as `pytest.fixture`.
const fixtureDecorator = "fixture"

// collectionFlag is the attribute that keeps pytest from collecting a module or class when it is False.
const collectionFlag = "__test__"

// constructorNames are the methods that keep pytest from collecting a class that is no unittest case.
var constructorNames = []string{"__init__", "__new__"}

// nodeSeparator joins the parts of a pytest node id.
const nodeSeparator = "::"

// ChangedTest is one pytest test function the working tree adds or changes against a base.
type ChangedTest struct {
	// File is the worktree-relative slash path of the test file.
	File string
	// Classes are the test classes that hold the function, outermost first; empty for a module-level test.
	Classes []string
	// Name is the function's name.
	Name string
}

// Node returns the test's pytest node id from the worktree's root: its file, then each class and the function.
func (t ChangedTest) Node() string {
	return strings.Join(slices.Concat([]string{t.File}, t.Classes, []string{t.Name}), nodeSeparator)
}

// ChangedTests returns the test functions head adds or changes against base.
// It reads the changed test files and those that helpers names.
// changed are the worktree-relative slash paths that differ between the two trees.
// helpers maps a test file to the other files whose definitions its tests may use.
// base and head return a path's text in their tree and whether the tree holds it.
// A changed path that names no test file, or that head no longer holds, is passed over.
// A test is a function whose name opens with `test`, at module level or in a test class, and that is no fixture.
// A test class is one whose name opens with `Test`, or one with a base whose name ends in `TestCase`.
// Nested test classes count too, but not inside a class with such a base.
// A function defined inside another function is no test.
// A class or module whose body last assigns False, rather than True, to `__test__` holds none.
// A class with a constructor of its own and no such base holds none either.
// Only a `__test__` line or constructor standing directly in the body is seen, never a conditional one.
// A conditional fixture likewise leaves an earlier test of its name in place.
// A test changed when the base lacks it, or when the tokens of its definition differ from the base's.
// The definition holds its decorators, and the definition lines of its classes with their decorators.
// It holds too each function, class line, assignment and import alias that it names, directly or through others.
// Those are the ones outside every function, of its own file and of the files helpers gives it.
// A method is named only where its class is too, and a method such as `__init__` is part of its class.
// So a change to a comment, a blank line or indentation alone changes no test.
// The tests come in the order of changed, then of the other test files by path, and of their definitions in each.
// A function defined twice under one name counts once, with its last definition.
func ChangedTests(changed []string, helpers map[string][]string, base, head func(rel string) ([]byte, bool, error)) ([]ChangedTest, error) {
	files := slices.Clone(changed)
	for _, rel := range slices.Sorted(maps.Keys(helpers)) {
		if !slices.Contains(files, rel) {
			files = append(files, rel)
		}
	}
	baseTree := definitionTree{file: base, atBase: " at the base", read: map[string]*fileDefinitions{}}
	headTree := definitionTree{file: head, read: map[string]*fileDefinitions{}}
	var tests []ChangedTest
	for _, rel := range files {
		if !isTestFile(rel) {
			continue
		}
		headTests, err := headTree.testsOf(rel, helpers[rel])
		if err != nil {
			return nil, err
		}
		if len(headTests) == 0 {
			continue
		}
		baseTests, err := baseTree.testsOf(rel, helpers[rel])
		if err != nil {
			return nil, err
		}
		for _, test := range headTests {
			index := slices.IndexFunc(baseTests, func(before comparedTest) bool { return before.sameTest(test.testDefinition) })
			if index >= 0 && baseTests[index].text == test.text {
				continue
			}
			tests = append(tests, ChangedTest{File: rel, Classes: test.classes, Name: test.name})
		}
	}
	return tests, nil
}

// definitionTree reads the definitions of one tree's files.
type definitionTree struct {
	file func(rel string) ([]byte, bool, error)
	// atBase ends the text that names a file of the tree in an error; empty for the working tree.
	atBase string
	// read holds the files read so far; nil stands for one the tree lacks.
	read map[string]*fileDefinitions
}

// definitionsOf returns the definitions of the file rel, nil when the tree lacks it.
func (t definitionTree) definitionsOf(rel string) (*fileDefinitions, error) {
	if definitions, known := t.read[rel]; known {
		return definitions, nil
	}
	source, found, err := t.file(rel)
	if err != nil {
		return nil, fmt.Errorf("read %s%s: %w", rel, t.atBase, err)
	}
	if found {
		t.read[rel] = readDefinitions(source)
	} else {
		t.read[rel] = nil
	}
	return t.read[rel], nil
}

// comparedTest is one test function with the text two versions of it are compared by.
type comparedTest struct {
	testDefinition
	text string
}

// testsOf returns the tests of the file rel, none when the tree lacks it.
// Each text holds what the test reaches in rel and in the files of helpers.
func (t definitionTree) testsOf(rel string, helpers []string) ([]comparedTest, error) {
	own, err := t.definitionsOf(rel)
	if err != nil || own == nil {
		return nil, err
	}
	reachable := impactset.Declarations{}
	for _, file := range slices.Concat([]string{rel}, helpers) {
		definitions, err := t.definitionsOf(file)
		if err != nil {
			return nil, err
		}
		if definitions == nil {
			continue
		}
		for _, declaration := range definitions.declarations {
			reachable.Add(declaration)
		}
	}
	tests := make([]comparedTest, len(own.tests))
	for i, test := range own.tests {
		names := slices.DeleteFunc(namesIn(test.tokens), func(name string) bool { return name == test.name })
		tests[i] = comparedTest{testDefinition: test, text: tokenText(test.tokens) + "\n" + reachable.ReachedText(names)}
	}
	return tests, nil
}

// fileDefinitions are the definitions of one source file.
type fileDefinitions struct {
	// tests are the test functions in the order of their first definition.
	tests []testDefinition
	// declarations are what stands outside every function:
	// the functions, the tests among them, class lines, assignments and import aliases.
	declarations []impactset.Declaration
}

// testDefinition is one test function of a source file, with the tokens of its definition.
type testDefinition struct {
	classes []string
	name    string
	// tokens hold the definition lines of the enclosing classes, outermost first, each from its first decorator.
	// Then come the tokens from the function's first decorator, or its def line, to the end of its body.
	tokens []token
}

// namesIn returns the names among tokens, keywords included.
func namesIn(tokens []token) []string {
	var names []string
	for _, tok := range tokens {
		if tok.kind == tokenName {
			names = append(names, tok.text)
		}
	}
	return names
}

// tokenText returns a text that two token lists share only when they hold the same tokens, by kind and text.
func tokenText(tokens []token) string {
	var text strings.Builder
	for _, tok := range tokens {
		fmt.Fprintf(&text, "%d%q", tok.kind, tok.text)
	}
	return text.String()
}

// assignedName returns the name that line, a logical line's tokens, assigns, annotates and assigns, or adds to.
// It returns "" for any other line.
func assignedName(line []token) string {
	if len(line) < 3 || line[0].kind != tokenName {
		return ""
	}
	if line[1].isOp("=") || slices.ContainsFunc([]string{":", "+"}, line[1].isOp) && slices.ContainsFunc(line[2:], func(t token) bool { return t.isOp("=") }) {
		return line[0].text
	}
	return ""
}

// sameTest reports whether other defines the same test: the same function in the same classes.
func (d testDefinition) sameTest(other testDefinition) bool {
	return d.name == other.name && slices.Equal(d.classes, other.classes)
}

// openBlock is a class or function definition whose body the scan is still inside.
type openBlock struct {
	// indent is the column the definition's line opens at.
	indent int
	// body is the column of the body's first logical line, zero until that line is read.
	body int
	// class is the name of a class definition, empty for a function's.
	class string
	// function is the name of a function definition, empty for a class's.
	function string
	// unittest means the block is a class with a base whose name ends in `TestCase`.
	unittest bool
	// test is the index of a test function's entry among the definitions, -1 for every other block.
	test int
	// start is the index of the definition's first token, its decorators included.
	start int
	// header are the tokens of a class definition's decorators and line; nil for a function's block.
	header []token
}

// definitionScan is the state of one pass over a file's logical lines.
type definitionScan struct {
	tokens []token
	// definitions are the test functions found so far, in the order of their first definition.
	definitions []testDefinition
	// stack are the blocks still open, outermost first.
	stack []openBlock
	// switchedOff are the class paths, outermost class first, that `__test__` keeps pytest from collecting.
	// An empty path is the whole module.
	switchedOff [][]string
	// constructed are the class paths that a constructor keeps pytest from collecting.
	constructed [][]string
	// declarations are the functions, class lines, assignments and import aliases, outside every function, found so far.
	declarations []impactset.Declaration
}

// readDefinitions returns the definitions of source.
func readDefinitions(source []byte) *fileDefinitions {
	src := bytes.TrimPrefix(source, []byte(byteOrderMark))
	scan := definitionScan{tokens: tokenize(src)}
	decorators := -1
	for start := 0; start < len(scan.tokens); {
		end := start
		for end < len(scan.tokens) && scan.tokens[end].kind != tokenNewline {
			end++
		}
		line := scan.tokens[start:end]
		indent := lineColumn(src, line[0].offset)
		scan.closeBlocks(indent, start)
		if top := len(scan.stack) - 1; top >= 0 && scan.stack[top].body == 0 {
			scan.stack[top].body = indent
		}
		if line[0].isOp("@") {
			if decorators < 0 {
				decorators = start
			}
		} else {
			first := start
			if decorators >= 0 {
				first = decorators
			}
			scan.readLine(indent, first, start, end)
			decorators = -1
		}
		start = min(end+1, len(scan.tokens))
	}
	scan.closeBlocks(0, len(scan.tokens))
	return &fileDefinitions{tests: slices.DeleteFunc(scan.definitions, scan.isUncollected), declarations: scan.declarations}
}

// declare adds the declaration of name with its tokens, when the open blocks hold no function.
// owner is the class of a method, empty for any other declaration.
func (s *definitionScan) declare(name, owner string, tokens []token) {
	if slices.ContainsFunc(s.stack, func(block openBlock) bool { return block.function != "" }) {
		return
	}
	s.declarations = append(s.declarations, impactset.Declaration{Name: name, Owner: owner, Text: tokenText(tokens), Names: namesIn(tokens)})
}

// declareFunction adds the declaration of the function name, whose definition is tokens.
// Python calls a method such as `__init__` with no name in the code, so its class's name stands for it.
func (s *definitionScan) declareFunction(name string, tokens []token) {
	owner := ""
	if len(s.stack) > 0 {
		owner = s.stack[len(s.stack)-1].class
	}
	if owner != "" && strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") {
		name, owner = owner, ""
	}
	s.declare(name, owner, tokens)
}

// closeBlocks closes the open blocks whose definition lines open at column indent or right of it.
// end is the index after their last token.
func (s *definitionScan) closeBlocks(indent, end int) {
	for len(s.stack) > 0 && s.stack[len(s.stack)-1].indent >= indent {
		block := s.stack[len(s.stack)-1]
		s.stack = s.stack[:len(s.stack)-1]
		if block.function != "" {
			s.declareFunction(block.function, s.tokens[block.start:end])
		}
		if block.test >= 0 {
			var classHeaders []token
			for _, enclosing := range s.stack {
				classHeaders = append(classHeaders, enclosing.header...)
			}
			s.definitions[block.test].tokens = slices.Concat(classHeaders, s.tokens[block.start:end])
		}
	}
}

// readLine reads the logical line from tokens start to end, which opens at column indent and is no decorator.
// first is the index of the first token of the line's decorators, or start when it has none.
func (s *definitionScan) readLine(indent, first, start, end int) {
	line := s.tokens[start:end]
	name, isFunction := functionName(line)
	switch {
	case isFunction:
		s.openFunction(name, indent, first, start)
	case line[0].kind == tokenName && line[0].text == "class" && len(line) > 1:
		s.declare(line[1].text, "", s.tokens[first:end])
		s.stack = append(s.stack, openBlock{
			indent: indent, class: line[1].text, unittest: hasUnittestBase(line), test: -1, header: s.tokens[first:end],
		})
	default:
		if collects, assigns := readCollectionFlag(line); assigns {
			s.setCollection(indent, collects)
		}
		if assigned := assignedName(line); assigned != "" {
			s.declare(assigned, "", line)
		}
		s.declareImportAliases(line)
	}
}

// declareImportAliases declares each other name an import line gives, as a name that leads to the imported one.
func (s *definitionScan) declareImportAliases(line []token) {
	if line[0].kind == tokenName && line[0].text == "lazy" {
		line = line[1:]
	}
	if len(line) == 0 || line[0].kind != tokenName || (line[0].text != "from" && line[0].text != "import") {
		return
	}
	for i := 1; i+1 < len(line); i++ {
		if line[i].kind == tokenName && line[i].text == "as" && line[i-1].kind == tokenName && line[i+1].kind == tokenName {
			s.declare(line[i+1].text, "", line[i-1:i])
		}
	}
}

// openFunction opens the block of the function name, defined at token start with its decorators from token first.
// It adds a test to the definitions.
// A fixture named as a test, standing directly in its body, removes the earlier test it redefines.
// A constructor that makes pytest skip its class marks that class uncollected.
func (s *definitionScan) openFunction(name string, indent, first, start int) {
	block := openBlock{indent: indent, function: name, test: -1, start: first}
	classes, collected := testClasses(s.stack)
	switch {
	case collected && strings.HasPrefix(name, testFunctionPrefix):
		definition := testDefinition{classes: classes, name: name}
		// Every open block is a class here, so removing an entry shifts no index an open block holds.
		if hasFixtureDecorator(s.tokens[first:start]) {
			if _, direct := s.directClasses(indent); direct {
				s.definitions = slices.DeleteFunc(s.definitions, definition.sameTest)
			}
			break
		}
		block.test = slices.IndexFunc(s.definitions, definition.sameTest)
		if block.test < 0 {
			block.test = len(s.definitions)
			s.definitions = append(s.definitions, definition)
		}
	case len(s.stack) > 0 && !s.stack[len(s.stack)-1].unittest && slices.Contains(constructorNames, name):
		if classes, direct := s.directClasses(indent); direct {
			s.constructed = append(s.constructed, classes)
		}
	}
	s.stack = append(s.stack, block)
}

// directClasses returns the class path of the body that a line at column indent stands directly in.
// The path is empty for the module's body.
// The bool is false for a line nested deeper in that body, and where pytest collects no test anyway.
func (s *definitionScan) directClasses(indent int) ([]string, bool) {
	body := 0
	if len(s.stack) > 0 {
		body = s.stack[len(s.stack)-1].body
	}
	if indent != body {
		return nil, false
	}
	return testClasses(s.stack)
}

// setCollection records what a `__test__` line at column indent says about the body it stands directly in.
// The last such line of a body decides.
func (s *definitionScan) setCollection(indent int, collects bool) {
	classes, direct := s.directClasses(indent)
	switch {
	case !direct:
	case collects:
		s.switchedOff = slices.DeleteFunc(s.switchedOff, func(off []string) bool { return slices.Equal(off, classes) })
	default:
		s.switchedOff = append(s.switchedOff, classes)
	}
}

// isUncollected reports whether definition stands in a class or module the scan marked uncollected.
func (s *definitionScan) isUncollected(definition testDefinition) bool {
	return slices.ContainsFunc(slices.Concat(s.switchedOff, s.constructed), func(classes []string) bool {
		return len(classes) <= len(definition.classes) && slices.Equal(classes, definition.classes[:len(classes)])
	})
}

// hasFixtureDecorator reports whether one of decorators, the logical lines above a function, makes it a pytest fixture.
func hasFixtureDecorator(decorators []token) bool {
	for i, tok := range decorators {
		if !tok.isOp("@") || (i > 0 && decorators[i-1].kind != tokenNewline) {
			continue
		}
		if name, _ := readDotted(decorators, i+1); len(name) > 0 && name[len(name)-1] == fixtureDecorator {
			return true
		}
	}
	return false
}

// hasUnittestBase reports whether the `class` line names a base whose last name ends in `TestCase`.
func hasUnittestBase(line []token) bool {
	depth := 0
	for i, tok := range line {
		switch {
		case tok.isOp("(") || tok.isOp("[") || tok.isOp("{"):
			depth++
		case tok.isOp(")") || tok.isOp("]") || tok.isOp("}"):
			depth--
		case depth == 0 && tok.isOp(":"):
			return false
		}
		if depth != 1 || !(tok.isOp("(") || tok.isOp(",")) {
			continue
		}
		if base, _ := readDotted(line, i+1); len(base) > 0 && strings.HasSuffix(base[len(base)-1], unittestCaseSuffix) {
			return true
		}
	}
	return false
}

// readCollectionFlag reads a line that assigns True or False to `__test__`, with or without a type annotation.
// collects is the assigned value, and assigns is false for every other line.
func readCollectionFlag(line []token) (collects, assigns bool) {
	last := len(line) - 1
	if last < 2 || line[0].kind != tokenName || line[0].text != collectionFlag ||
		!line[last-1].isOp("=") || line[last].kind != tokenName {
		return false, false
	}
	return line[last].text == "True", line[last].text == "True" || line[last].text == "False"
}

// functionName returns the name a `def` or `async def` line defines, and whether the line defines a function.
func functionName(line []token) (string, bool) {
	if len(line) > 0 && line[0].kind == tokenName && line[0].text == "async" {
		line = line[1:]
	}
	if len(line) < 2 || line[0].kind != tokenName || line[0].text != "def" || line[1].kind != tokenName {
		return "", false
	}
	return line[1].text, true
}

// testClasses returns the classes of the open blocks, outermost first.
// collected reports whether pytest collects a test function defined there:
// every open block is a class whose name opens with `Test` or that has a unittest base, and none is a function.
// A class with a unittest base is the innermost one, since unittest collects no class nested in a case.
func testClasses(stack []openBlock) (classes []string, collected bool) {
	for i, block := range stack {
		if block.class == "" || (!block.unittest && !strings.HasPrefix(block.class, testClassPrefix)) {
			return nil, false
		}
		if block.unittest && i < len(stack)-1 {
			return nil, false
		}
		classes = append(classes, block.class)
	}
	return classes, true
}

// lineColumn returns the column of offset in src: how many bytes of its line come before it.
func lineColumn(src []byte, offset int) int {
	return offset - (bytes.LastIndexAny(src[:offset], "\r\n") + 1)
}
