// testattributes.go tells which attributes mark a method as a test:
// those named like a test framework's own, and those the project derives from such an attribute.

package dotnetimpact

import (
	"slices"
	"strings"
)

// testAttributeSuffixes are the endings of the names test-method attributes have, without an `Attribute` suffix.
var testAttributeSuffixes = []string{"Fact", "Theory", "Test", "TestCase", "TestCaseSource", "TestMethod"}

// testAttributeNames is the set of test-method attributes a project declares, without an `Attribute` suffix.
// The nil set holds none.
type testAttributeNames map[string]bool

// marksTest reports whether an attribute named name, without an `Attribute` suffix, marks a method as a test.
func (n testAttributeNames) marksTest(name string) bool {
	return n[name] || slices.ContainsFunc(testAttributeSuffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

// namedIn reports whether the source names an attribute of the set, in its short or its full spelling.
func (n testAttributeNames) namedIn(source sourceFile) bool {
	for name := range n {
		if source.Identifiers[name] || source.Identifiers[name+"Attribute"] {
			return true
		}
	}
	return false
}

// declaredTestAttributes returns the attributes the sources derive, directly or not, from a test-method attribute.
func declaredTestAttributes(sources []sourceFile) testAttributeNames {
	declared := testAttributeNames{}
	for changed := true; changed; {
		changed = false
		for _, source := range sources {
			for _, decl := range source.Types {
				name := strings.TrimSuffix(decl.Name, "Attribute")
				if decl.Kind != "class" || declared[name] {
					continue
				}
				// Without the `Attribute` suffix a base such as `ApiTest` is an ordinary class.
				base, isAttribute := strings.CutSuffix(decl.Base, "Attribute")
				if declared[base] || (isAttribute && declared.marksTest(base)) {
					declared[name] = true
					changed = true
				}
			}
		}
	}
	return declared
}

// parseSources reads files, which maps the path of each `.cs` and `.razor` file to its text, into sources sorted by path.
// A test-method attribute that one of the files declares marks the tests of all of them.
func parseSources(files map[string][]byte) []sourceFile {
	sources := make([]sourceFile, 0, len(files))
	for _, rel := range sortedKeys(files) {
		sources = append(sources, parseSource(rel, files[rel]))
	}
	declared := declaredTestAttributes(sources)
	for i, source := range sources {
		if declared.namedIn(source) {
			sources[i] = parseSourceMarking(source.Rel, files[source.Rel], declared)
		}
	}
	return sources
}
