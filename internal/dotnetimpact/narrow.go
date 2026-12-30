// narrow.go declares the pure core of the derivation.
// From scanned sources, project files and a seed, it derives the test projects and filter terms a narrowed run takes.

package dotnetimpact

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Scope is the answer of a derivation.
type Scope struct {
	// Whole is set when the derivation cannot narrow the run,
	// and Fallback says why.
	Whole    bool
	Fallback string
	// Projects are the projects to run, each holding a selected class or running whole, in path order.
	Projects []Project
	// NoTestClass is set when a non-empty seed selected no test class.
	NoTestClass bool
}

// Project is one project of a narrowed run.
type Project struct {
	// Path is the project file's path relative to the tier's `dir`.
	Path string
	// Terms are the class filter terms of the project's selected classes, sorted and without repeats.
	// A project with none runs whole.
	Terms []string
	// classes are the selected classes, each with what a test filter can read of its tests.
	classes []testClass
}

// seed is what a derivation starts from.
type seed struct {
	// Files are the changed or targeted `.cs` paths relative to the tier's `dir`.
	Files map[string]bool
	// Types are the seeded names of types and extension members, `Program` among them for top-level statements.
	// An attribute class counts under its short name too.
	Types map[string]bool
}

// classRef points at one type declaration of the scanned sources.
type classRef struct {
	// index is the position among all declarations of all sources.
	index int
	// file indexes the sources.
	file int
	decl typeDecl
}

// indexClasses returns every type declaration of sources, in their order, and the same by simple name.
func indexClasses(sources []sourceFile) (classes []classRef, byName map[string][]classRef) {
	byName = map[string][]classRef{}
	for i, source := range sources {
		for _, decl := range source.Types {
			ref := classRef{index: len(classes), file: i, decl: decl}
			classes = append(classes, ref)
			byName[decl.Name] = append(byName[decl.Name], ref)
		}
	}
	return classes, byName
}

// narrow derives the Scope of seed over the scanned sources.
// projects holds the project files the scan found, by their paths relative to the tier's `dir`.
// An empty seed is the empty scope, and a non-empty seed that selects no test sets NoTestClass.
func narrow(sources []sourceFile, projects projectTexts, s seed) Scope {
	if len(s.Files) == 0 && len(s.Types) == 0 {
		return Scope{}
	}
	index := newProjectIndex(projects)
	if index.unresolved != "" {
		return wholeScope(index.unresolved)
	}
	for _, file := range sortedKeys(s.Files) {
		if len(index.owners(file)) == 0 {
			return wholeScope(fmt.Sprintf("no .csproj holds %s", file))
		}
	}

	classes, byName := indexClasses(sources)
	owners := make([][]string, len(sources))
	for i, source := range sources {
		owners[i] = index.owners(source.Rel)
	}
	reached := closeOver(sources, owners, s)
	selected := selectClasses(sources, owners, classes, byName, reached, s)
	tree := scannedTree{sources: sources, owners: owners, classes: classes, byName: byName, index: index, texts: projects}
	whole := tree.projectsRunWhole(s, reached)
	customCategories := slices.ContainsFunc(sources, func(source sourceFile) bool { return source.CustomCategories })

	terms := map[string][]string{}
	selectedClasses := map[string][]testClass{}
	for _, ref := range classes {
		if !selected[ref.index] || ref.decl.Abstract {
			continue
		}
		file := sources[ref.file].Rel
		switch {
		case len(owners[ref.file]) == 0:
			return wholeScope(fmt.Sprintf("no .csproj holds %s", file))
		case len(index.nearest(file)) > 1:
			return wholeScope(fmt.Sprintf("%s holds more than one .csproj", index.nearestDir(file)))
		}
		class := testClass{term: filterTerm(ref.decl), tests: classTests(ref.decl, byName, customCategories)}
		for _, project := range owners[ref.file] {
			terms[project] = append(terms[project], class.term)
			selectedClasses[project] = append(selectedClasses[project], class)
		}
	}
	for project := range whole {
		terms[project], selectedClasses[project] = nil, nil
	}
	if len(terms) == 0 {
		return Scope{NoTestClass: true}
	}
	scope := Scope{}
	for _, projectPath := range sortedKeys(terms) {
		list := terms[projectPath]
		sort.Strings(list)
		scope.Projects = append(scope.Projects, Project{Path: projectPath, Terms: slices.Compact(list), classes: selectedClasses[projectPath]})
	}
	return scope
}

// wholeScope returns the Scope of a run that cannot be narrowed.
func wholeScope(reason string) Scope {
	return Scope{Whole: true, Fallback: reason}
}

// noTypeReason returns the reason of a Whole Scope for a changed or targeted file that declares no type.
func noTypeReason(file string) string {
	return fmt.Sprintf("%s declares no type", file)
}

// reach is what a seed reaches through the sources.
type reach struct {
	// names are the names of the reached types and extension members.
	names map[string]bool
	// projects are the projects whose every file counts as naming one of names.
	projects map[string]bool
}

// holds reports whether the source, which the projects owners compile, names something reached.
func (r reach) holds(source sourceFile, owners []string) bool {
	return slices.ContainsFunc(owners, func(project string) bool { return r.projects[project] }) || holdsAny(source.Identifiers, r.names)
}

// closeOver returns what the seed reaches.
// That is the seeded names, the names the seed files declare and, transitively, those a file naming one of them declares.
// A `global using` that names one of them makes every file of its project name it.
// owners holds the projects of each source.
func closeOver(sources []sourceFile, owners [][]string, s seed) reach {
	reached := reach{names: map[string]bool{}, projects: map[string]bool{}}
	for name := range s.Types {
		reached.names[name] = true
	}
	for _, source := range sources {
		if s.Files[source.Rel] {
			for _, name := range source.declaredNames() {
				reached.names[name] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for i, source := range sources {
			if holdsAny(source.GlobalUsings, reached.names) {
				for _, project := range owners[i] {
					changed = changed || !reached.projects[project]
					reached.projects[project] = true
				}
			}
			if !reached.holds(source, owners[i]) {
				continue
			}
			for _, name := range source.declaredNames() {
				if !reached.names[name] {
					reached.names[name] = true
					changed = true
				}
			}
		}
	}
	return reached
}

// holdsAny reports whether identifiers holds any name of names.
func holdsAny(identifiers, names map[string]bool) bool {
	for name := range names {
		if identifiers[name] {
			return true
		}
	}
	return false
}

// selectClasses marks the test classes the seed selects.
// A test class is selected when its file is a seed file or names something reached.
// Every class deriving, transitively, from a selected abstract class is selected too.
// So is every test class whose tests a set-up fixture in such a file runs around:
// a non-abstract class with a `SetUpFixture` attribute, its own or one of its base chain.
// owners holds the projects of each source.
func selectClasses(sources []sourceFile, owners [][]string, classes []classRef, byName map[string][]classRef, reached reach, s seed) []bool {
	selected := make([]bool, len(classes))
	for _, ref := range classes {
		source := sources[ref.file]
		if !s.Files[source.Rel] && !reached.holds(source, owners[ref.file]) {
			continue
		}
		if isTestClass(ref.decl, byName, map[string]bool{}) {
			selected[ref.index] = true
		}
		if ref.decl.Abstract || !isSetUpFixture(ref.decl, byName, map[string]bool{}) {
			continue
		}
		for _, other := range classes {
			if shareProject(owners[other.file], owners[ref.file]) && isInNamespace(other.decl.Namespace, ref.decl.Namespace) &&
				!other.decl.Abstract && isTestClass(other.decl, byName, map[string]bool{}) {
				selected[other.index] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, ref := range classes {
			if selected[ref.index] || ref.decl.Base == "" {
				continue
			}
			for _, base := range byName[ref.decl.Base] {
				if selected[base.index] && base.decl.Abstract {
					selected[ref.index] = true
					changed = true
					break
				}
			}
		}
	}
	return selected
}

// shareProject reports whether a and b, the projects of two files, hold one project in common or are both empty.
func shareProject(a, b []string) bool {
	return len(a)+len(b) == 0 || slices.ContainsFunc(a, func(project string) bool { return slices.Contains(b, project) })
}

// isInNamespace reports whether namespace is outer or lies in it; the empty outer holds every namespace.
func isInNamespace(namespace, outer string) bool {
	return outer == "" || namespace == outer || strings.HasPrefix(namespace, outer+".")
}

// isTestClass reports whether decl is a class that carries a test attribute or has a test method.
// A non-abstract class is also a test class when its base chain, resolved by name in the scanned sources, reaches one.
// visited guards a cyclic base chain.
func isTestClass(decl typeDecl, byName map[string][]classRef, visited map[string]bool) bool {
	if decl.Kind != "class" {
		return false
	}
	if decl.TestAttributed || decl.HasTestMethod {
		return true
	}
	return !decl.Abstract && baseReachesTest(decl.Base, byName, visited)
}

// baseReachesTest reports whether a class named name, or any base of one, carries a test attribute.
func baseReachesTest(name string, byName map[string][]classRef, visited map[string]bool) bool {
	if name == "" || visited[name] {
		return false
	}
	visited[name] = true
	for _, ref := range byName[name] {
		if ref.decl.TestAttributed || ref.decl.HasTestMethod || baseReachesTest(ref.decl.Base, byName, visited) {
			return true
		}
	}
	return false
}

// isSetUpFixture reports whether decl or a class of its base chain has a `SetUpFixture` attribute.
// It resolves the chain by name in the scanned sources, and visited guards a cyclic one.
func isSetUpFixture(decl typeDecl, byName map[string][]classRef, visited map[string]bool) bool {
	if decl.SetUpFixture {
		return true
	}
	if decl.Base == "" || visited[decl.Base] {
		return false
	}
	visited[decl.Base] = true
	return slices.ContainsFunc(byName[decl.Base], func(base classRef) bool { return isSetUpFixture(base.decl, byName, visited) })
}

// filterTerm returns the `dotnet test` filter term selecting the class.
// The term is `FullyQualifiedName~` followed by the fully qualified name.
// A nested class is joined to its outer class by `+`.
// An abstract class has no term.
func filterTerm(t typeDecl) string {
	if t.Abstract {
		return ""
	}
	return "FullyQualifiedName~" + qualifiedName(t)
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
