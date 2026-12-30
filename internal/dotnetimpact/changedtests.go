// changedtests.go names the test methods a diff of `.cs` files adds or changes.

package dotnetimpact

import (
	"slices"
	"strings"
)

// argumentOpeners are the characters that may follow a class or method in a test's name:
// they open its arguments, its type arguments or the count of its type parameters.
const argumentOpeners = "(<`"

// ChangedTest is one test method that a diff adds or changes.
type ChangedTest struct {
	// File is the worktree-relative slash path of the method's source file.
	File string
	// Class is the fully qualified name of the method's class; a nested class is joined to its outer class by `+`.
	Class  string
	Method string
	// Abstract reports whether the class is abstract; no filter term names the test by an abstract class.
	Abstract bool
	// Open reports whether the test's name may hold arguments between class and method, as a fixture's that takes them does.
	Open bool
	// RenamedFixture reports whether the test's name may hold a name given to the fixture in place of the class's.
	RenamedFixture bool
	// Renamed reports whether an attribute argument or a data source may give a run of the test a name of its own.
	Renamed bool
	// Others are the names of the other test methods of a renamed test's class, inherited ones among them.
	Others []string
	// OtherClasses are set for a test in a renamed fixture alone.
	// They are the fully qualified names of the test classes that are no renamed fixture,
	// and that stand in the namespace of its class or below it.
	OtherClasses []string
	// DataFiles are the worktree-relative slash paths of the files that hold changed sources of the test's data.
	// Such data is a member or type that an attribute of the test names.
	// A source is changed when the text of the type, of a part of it or of a type it derives from differs from the base's.
	DataFiles []string
}

// FilterTerm returns the `dotnet test` filter term that selects the test.
// That of an open test selects every test whose name holds its class's, the class's other tests among them.
// That of a test in a renamed fixture selects the tests of every class whose method's name starts as the test's does.
func (t ChangedTest) FilterTerm() string {
	if t.RenamedFixture {
		return "FullyQualifiedName~." + t.Method
	}
	if t.Open {
		// NUnit3TestAdapter 5.0.0 takes memory without end on a filter with the terms `<class>\(` and `<class><`.
		return "FullyQualifiedName~" + t.Class
	}
	return "FullyQualifiedName~" + t.Label()
}

// Label returns the test as Class.Method.
func (t ChangedTest) Label() string {
	return t.Class + "." + t.Method
}

// NamedBy reports whether fullName, a test's fully qualified name as the test runner gives it, names the test.
// The name may hold arguments after the class and after the method.
// For a test in a renamed fixture, any name in the class's namespace that ends in the method names the test.
// A name that lies in one of the other classes is left out.
// So two renamed fixtures of one namespace with a method of the same name cannot be told apart.
func (t ChangedTest) NamedBy(fullName string) bool {
	if t.RenamedFixture {
		inNamespace, found := strings.CutPrefix(fullName, namespacePrefix(t.Class))
		return found && t.liesInFixture(fullName) && holdsMethod(inNamespace, t.Method)
	}
	if !t.liesInFixture(fullName) {
		return false
	}
	rest := fullName[len(t.Class):]
	if rest[0] == '.' {
		return opensWithName(rest[1:], t.Method)
	}
	return holdsMethod(rest, t.Method)
}

// liesInFixture reports whether fullName lies where the runs of the test's fixture do.
// Those of a renamed fixture lie anywhere in the class's namespace outside the other classes.
func (t ChangedTest) liesInFixture(fullName string) bool {
	if !t.RenamedFixture {
		return liesInClass(fullName, t.Class)
	}
	return strings.HasPrefix(fullName, namespacePrefix(t.Class)) &&
		!slices.ContainsFunc(t.OtherClasses, func(class string) bool { return liesInClass(fullName, class) })
}

// liesInClass reports whether fullName is class followed by a member or by arguments.
func liesInClass(fullName, class string) bool {
	rest, opens := strings.CutPrefix(fullName, class)
	return opens && rest != "" && (rest[0] == '.' || strings.ContainsRune(argumentOpeners, rune(rest[0])))
}

// namespacePrefix returns the namespace of the fully qualified class name with its closing `.`, or "" for none.
func namespacePrefix(class string) string {
	return class[:strings.LastIndex(class, ".")+1]
}

// holdsMethod reports whether a `.` of text is followed by method, alone or with an argument list.
func holdsMethod(text, method string) bool {
	for i := range text {
		if text[i] == '.' && opensWithName(text[i+1:], method) {
			return true
		}
	}
	return false
}

// NamesRenamedRun reports whether fullName may name a run of the test under a name of its own.
// Such a name lies in the fixture of a renamed test and names neither the test's method nor another test method there.
// In a renamed fixture, the run of another renamed fixture of the namespace can be taken for one.
func (t ChangedTest) NamesRenamedRun(fullName string) bool {
	if !t.Renamed || !t.liesInFixture(fullName) {
		return false
	}
	return !slices.ContainsFunc(append([]string{t.Method}, t.Others...), func(method string) bool {
		named := t
		named.Method = method
		return named.NamedBy(fullName)
	})
}

// opensWithName reports whether text is name, alone or followed by an argument list.
func opensWithName(text, name string) bool {
	rest, opens := strings.CutPrefix(text, name)
	return opens && (rest == "" || strings.ContainsRune(argumentOpeners, rune(rest[0])))
}

// methodIdentity is a test method's class, name and source text, with the text of the data and of the helpers it names.
type methodIdentity struct {
	class, method, text, data, helpers string
}

// changedTests returns the test methods that the sources head add or change against the sources base, in head's order.
// A head test method is changed when no base test method of the same class and name, in any file, has the same text.
// The members and types its attributes name as the source of its data count as part of its text.
// So do the members it reaches by name in the types that the files of helperFiles declare, directly or through others.
// So a test moved to another file unchanged is not returned.
// An overload is compared with every same-named base method.
// An attribute the project derives from a test attribute marks a test only when its file is among the sources.
// Data in a file outside the sources is not compared, so both sides also take the unchanged files.
func changedTests(base, head []sourceFile, helperFiles map[string]bool) []ChangedTest {
	known := map[methodIdentity]bool{}
	_, baseByName := indexClasses(base)
	baseHelpers := helperDeclarations(base, helperFiles)
	for _, source := range base {
		for _, decl := range source.Types {
			for _, method := range decl.TestMethods {
				known[methodIdentity{qualifiedName(decl), method.Name, method.Text, textOf(dataPieces(decl, method, baseByName)), helperText(decl, method, baseHelpers)}] = true
			}
		}
	}

	var changed []ChangedTest
	_, headByName := indexClasses(head)
	headHelpers := helperDeclarations(head, helperFiles)
	for _, source := range head {
		for _, decl := range source.Types {
			if !decl.isClass() {
				continue
			}
			class := qualifiedName(decl)
			for _, method := range decl.TestMethods {
				data := dataPieces(decl, method, headByName)
				if known[methodIdentity{class, method.Name, method.Text, textOf(data), helperText(decl, method, headHelpers)}] {
					continue
				}
				parts := withBases([]typeDecl{decl}, headByName)
				open := slices.ContainsFunc(parts, func(part classRef) bool { return part.decl.Open })
				test := ChangedTest{
					File: source.Rel, Class: class, Method: method.Name, Abstract: decl.Abstract, Open: open, Renamed: method.Renamed,
					RenamedFixture: isRenamedFixture(parts), DataFiles: filesOfNewData(data, head, headByName, baseByName),
				}
				if method.Renamed {
					test.Others = otherTestMethods(parts, method.Name)
				}
				if test.RenamedFixture {
					test.OtherClasses = otherTestClasses(class, headByName)
				}
				changed = append(changed, test)
			}
		}
	}
	return changed
}

// isRenamedFixture reports whether one of parts, a class with its other parts and its bases, may name the fixture.
func isRenamedFixture(parts []classRef) bool {
	return slices.ContainsFunc(parts, func(part classRef) bool { return part.decl.Renamed })
}

// otherTestClasses returns, sorted, the names of the classes with tests, class itself and renamed fixtures aside.
// Only those in the namespace of class or below it count.
func otherTestClasses(class string, byName map[string][]classRef) []string {
	var others []string
	for _, refs := range byName {
		for _, ref := range refs {
			name := qualifiedName(ref.decl)
			if !ref.decl.isClass() || name == class || !strings.HasPrefix(name, namespacePrefix(class)) {
				continue
			}
			parts := withBases([]typeDecl{ref.decl}, byName)
			hasTests := slices.ContainsFunc(parts, func(part classRef) bool { return len(part.decl.TestMethods) > 0 })
			if hasTests && !isRenamedFixture(parts) {
				others = append(others, name)
			}
		}
	}
	slices.Sort(others)
	return slices.Compact(others)
}

// otherTestMethods returns the names of the test methods of parts that are not name.
func otherTestMethods(parts []classRef, name string) []string {
	var others []string
	for _, part := range parts {
		for _, method := range part.decl.TestMethods {
			if method.Name != name {
				others = append(others, method.Name)
			}
		}
	}
	return others
}

// qualifiedName returns the type's fully qualified name: its namespace, then its outer types and itself joined by `+`.
func qualifiedName(t typeDecl) string {
	name := strings.Join(append(slices.Clone(t.Outer), t.Name), "+")
	if t.Namespace != "" {
		name = t.Namespace + "." + name
	}
	return name
}
