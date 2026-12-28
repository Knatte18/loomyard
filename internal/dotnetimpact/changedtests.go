// changedtests.go names the test methods a diff of `.cs` files adds or changes.

package dotnetimpact

import (
	"slices"
	"strings"
)

// ChangedTest is one test method that a diff adds or changes.
type ChangedTest struct {
	// File is the worktree-relative slash path of the method's source file.
	File string
	// Class is the fully qualified name of the method's class; a nested class is joined to its outer class by `+`.
	Class  string
	Method string
	// Abstract reports whether the class is abstract; no filter term names the test by an abstract class.
	Abstract bool
}

// FilterTerm returns the `dotnet test` filter term that selects the test: `FullyQualifiedName~` and Class.Method.
func (t ChangedTest) FilterTerm() string {
	return "FullyQualifiedName~" + t.Label()
}

// Label returns the test as Class.Method.
func (t ChangedTest) Label() string {
	return t.Class + "." + t.Method
}

// methodIdentity is a test method's class, name and source text.
type methodIdentity struct {
	class, method, text string
}

// ChangedTests returns the test methods that head adds or changes against base, sorted by file and then source order.
// base and head map worktree-relative slash paths of `.cs` files to their text.
// A head test method is changed when no base test method of the same class and name, in any file, has the same text.
// So a test moved to another file unchanged is not returned.
// An overload is compared with every same-named base method.
// An attribute the project derives from a test attribute marks a test only when its file is in the map,
// so both maps also take the unchanged files that declare one.
func ChangedTests(base, head map[string][]byte) []ChangedTest {
	known := map[methodIdentity]bool{}
	for _, source := range parseSources(base) {
		for _, decl := range source.Types {
			for _, method := range decl.TestMethods {
				known[methodIdentity{qualifiedName(decl), method.Name, method.Text}] = true
			}
		}
	}

	var changed []ChangedTest
	for _, source := range parseSources(head) {
		for _, decl := range source.Types {
			if decl.Kind != "class" {
				continue
			}
			class := qualifiedName(decl)
			for _, method := range decl.TestMethods {
				if !known[methodIdentity{class, method.Name, method.Text}] {
					changed = append(changed, ChangedTest{File: source.Rel, Class: class, Method: method.Name, Abstract: decl.Abstract})
				}
			}
		}
	}
	return changed
}

// qualifiedName returns the type's fully qualified name: its namespace, then its outer types and itself joined by `+`.
func qualifiedName(t typeDecl) string {
	name := strings.Join(append(slices.Clone(t.Outer), t.Name), "+")
	if t.Namespace != "" {
		name = t.Namespace + "." + name
	}
	return name
}
