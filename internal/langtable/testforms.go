// testforms.go declares and parses a row's test_forms group.
// The group says how the language's source spells tests, skips and assertions, and which reader takes it apart.

package langtable

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// TestNameGroup is the named group of a test declaration pattern that holds the test's name.
const TestNameGroup = "name"

// TestReaderKind names the code that reads a language's test source:
// its comments, its strings and how far a test's body reaches.
type TestReaderKind int

// The test reader kinds a row may name, each after the language it reads.
// A test_forms group always names one, so no kind stands for none.
const (
	TestReaderGo TestReaderKind = iota
	TestReaderCSharp
	TestReaderPython
	TestReaderTypeScript
	TestReaderRust
)

// testReaderKindNames are the test reader kinds' names in the table file, indexed by kind.
var testReaderKindNames = []string{"go", "csharp", "python", "typescript", "rust"}

// TestReaderKinds returns every test reader kind.
func TestReaderKinds() []TestReaderKind { return kindsOf[TestReaderKind](testReaderKindNames) }

// String returns the kind's name in the table file.
func (k TestReaderKind) String() string { return testReaderKindNames[k] }

// TestForms are the spellings of a language's tests in its source files.
// Each pattern matches source text whose comments and string contents are blanked while the quotes stay.
// Its `^` and `$` match at every line.
type TestForms struct {
	Reader TestReaderKind
	// InAnySourceFile is set for a language whose test runner finds a test in any source file, whatever its name.
	InAnySourceFile bool
	// FileSuffixes end the paths of further test files, whose extensions are none of the row's source extensions.
	FileSuffixes []string
	// Declaration matches the head of a test, up to its name or the quote after it.
	// Its group TestNameGroup holds the name.
	Declaration *regexp.Regexp
	// Skips match what keeps a test from running, or from failing, inside the test or among its attributes.
	Skips []*regexp.Regexp
	// GroupSkips match what does so for every test of a class, a module or another group.
	GroupSkips []*regexp.Regexp
	// Assertions match what fails a test.
	Assertions []*regexp.Regexp
}

// testFormsFile is a row's test_forms group as it is spelled, its patterns still text.
type testFormsFile struct {
	Reader          string   `yaml:"reader"`
	InAnySourceFile bool     `yaml:"in_any_source_file"`
	FileSuffixes    []string `yaml:"file_suffixes"`
	Declaration     string   `yaml:"declaration"`
	Skips           []string `yaml:"skips"`
	GroupSkips      []string `yaml:"group_skips"`
	Assertions      []string `yaml:"assertions"`
}

// parseTestForms compiles a row's test forms; nil for a row that states none.
func parseTestForms(spelled *testFormsFile) (*TestForms, error) {
	if spelled == nil {
		return nil, nil
	}
	declarations, err := compileForms("declaration", []string{spelled.Declaration})
	if err != nil {
		return nil, err
	}
	if declarations[0].SubexpIndex(TestNameGroup) < 0 {
		return nil, fmt.Errorf("its test_forms declaration %q has no group %s; want (?P<%s>...) around the test's name", spelled.Declaration, TestNameGroup, TestNameGroup)
	}
	forms := &TestForms{InAnySourceFile: spelled.InAnySourceFile, FileSuffixes: spelled.FileSuffixes, Declaration: declarations[0]}
	if forms.Skips, err = compileForms("skips", spelled.Skips); err != nil {
		return nil, err
	}
	if forms.GroupSkips, err = compileForms("group_skips", spelled.GroupSkips); err != nil {
		return nil, err
	}
	if forms.Assertions, err = compileForms("assertions", spelled.Assertions); err != nil {
		return nil, err
	}
	if forms.Reader, err = kindNamed("test_forms reader", TestReaderKinds(), spelled.Reader); err != nil {
		return nil, err
	}
	return forms, nil
}

// compileForms compiles the patterns of the test_forms key named key, each matching line by line.
func compileForms(key string, patterns []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, len(patterns))
	for i, pattern := range patterns {
		expression, err := regexp.Compile("(?m)" + pattern)
		if err != nil {
			return nil, fmt.Errorf("its test_forms %s pattern %q does not compile (%w); want a regular expression", key, pattern, err)
		}
		compiled[i] = expression
	}
	return compiled, nil
}

// MayHoldTests reports whether p is a file in which the language's test runner may find a test:
// a source file, or one that ends in a suffix of the test forms.
// p is slash-separated and repository-relative.
// It is false for every path of a row that states no test forms.
func (r Row) MayHoldTests(p string) bool {
	if r.TestForms == nil {
		return false
	}
	if slices.ContainsFunc(r.TestForms.FileSuffixes, func(suffix string) bool { return strings.HasSuffix(p, suffix) }) {
		return true
	}
	if !slices.Contains(r.Files.SourceExtensions, path.Ext(p)) {
		return false
	}
	return r.TestForms.InAnySourceFile || r.IsTestFile(p)
}
