// changedtests.go declares ChangedTests, which names the pytest test functions a diff adds or changes.

package pythonimpact

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"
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

// ChangedTests returns the test functions head adds or changes against base in the changed test files.
// changed are the worktree-relative slash paths that differ between the two trees.
// base and head return a path's text in their tree and whether the tree holds it.
// A changed path that names no test file, or that head no longer holds, is passed over.
// A test is a function whose name opens with `test`, at module level or in a class whose name opens with `Test`.
// Nested test classes count too, and a function defined inside another function is none.
// A test changed when the base lacks it, or when the tokens of its definition differ from the base's.
// The definition holds its decorators, and the definition lines of its classes with their decorators.
// So a change to a comment, a blank line or indentation alone changes no test.
// The tests come in the order of changed, then of their definitions.
// A function defined twice under one name counts once, with its last definition.
// A read error is returned naming the path.
func ChangedTests(changed []string, base, head func(rel string) ([]byte, bool, error)) ([]ChangedTest, error) {
	var tests []ChangedTest
	for _, rel := range changed {
		if !isTestFile(rel) {
			continue
		}
		headSource, inHead, err := head(rel)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		if !inHead {
			continue
		}
		baseSource, inBase, err := base(rel)
		if err != nil {
			return nil, fmt.Errorf("read %s at the base: %w", rel, err)
		}
		var baseDefinitions []testDefinition
		if inBase {
			baseDefinitions = testDefinitions(baseSource)
		}
		for _, definition := range testDefinitions(headSource) {
			index := slices.IndexFunc(baseDefinitions, definition.sameTest)
			if index >= 0 && sameTokens(baseDefinitions[index].tokens, definition.tokens) {
				continue
			}
			tests = append(tests, ChangedTest{File: rel, Classes: definition.classes, Name: definition.name})
		}
	}
	return tests, nil
}

// testDefinition is one test function of a source file, with the tokens of its definition.
type testDefinition struct {
	classes []string
	name    string
	// tokens hold the definition lines of the enclosing classes, outermost first, each from its first decorator.
	// Then come the tokens from the function's first decorator, or its def line, to the end of its body.
	tokens []token
}

// sameTest reports whether other defines the same test: the same function in the same classes.
func (d testDefinition) sameTest(other testDefinition) bool {
	return d.name == other.name && slices.Equal(d.classes, other.classes)
}

// openBlock is a class or function definition whose body the scan is still inside.
type openBlock struct {
	// indent is the column the definition's line opens at.
	indent int
	// class is the name of a class definition, empty for a function's.
	class string
	// test is the index of a test function's entry among the definitions, -1 for every other block.
	test int
	// start is the index of the definition's first token, its decorators included.
	start int
	// header are the tokens of a class definition's decorators and line; nil for a function's block.
	header []token
}

// testDefinitions returns the test functions of source in the order of their first definition.
// A block ends at the first logical line that opens at its definition's column or left of it.
func testDefinitions(source []byte) []testDefinition {
	src := bytes.TrimPrefix(source, []byte(byteOrderMark))
	tokens := tokenize(src)
	var definitions []testDefinition
	var stack []openBlock
	closeBlocks := func(indent, end int) {
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			block := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if block.test >= 0 {
				var classHeaders []token
				for _, enclosing := range stack {
					classHeaders = append(classHeaders, enclosing.header...)
				}
				definitions[block.test].tokens = slices.Concat(classHeaders, tokens[block.start:end])
			}
		}
	}
	decorators := -1
	for start := 0; start < len(tokens); {
		end := start
		for end < len(tokens) && tokens[end].kind != tokenNewline {
			end++
		}
		line := tokens[start:end]
		indent := lineColumn(src, line[0].offset)
		closeBlocks(indent, start)
		switch name, isFunction := functionName(line); {
		case line[0].isOp("@"):
			if decorators < 0 {
				decorators = start
			}
		case isFunction:
			block := openBlock{indent: indent, test: -1, start: start}
			if decorators >= 0 {
				block.start = decorators
			}
			if classes, collected := testClasses(stack); collected && strings.HasPrefix(name, testFunctionPrefix) {
				definition := testDefinition{classes: classes, name: name}
				block.test = slices.IndexFunc(definitions, definition.sameTest)
				if block.test < 0 {
					block.test = len(definitions)
					definitions = append(definitions, definition)
				}
			}
			stack = append(stack, block)
			decorators = -1
		case line[0].kind == tokenName && line[0].text == "class" && len(line) > 1:
			headerStart := start
			if decorators >= 0 {
				headerStart = decorators
			}
			stack = append(stack, openBlock{indent: indent, class: line[1].text, test: -1, header: tokens[headerStart:end]})
			decorators = -1
		default:
			decorators = -1
		}
		start = min(end+1, len(tokens))
	}
	closeBlocks(0, len(tokens))
	return definitions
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
// every open block is a class whose name opens with `Test`, and none is a function.
func testClasses(stack []openBlock) (classes []string, collected bool) {
	for _, block := range stack {
		if block.class == "" || !strings.HasPrefix(block.class, testClassPrefix) {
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

// sameTokens reports whether a and b hold the same tokens, by kind and text, whatever their offsets.
func sameTokens(a, b []token) bool {
	return slices.EqualFunc(a, b, func(x, y token) bool { return x.kind == y.kind && x.text == y.text })
}
