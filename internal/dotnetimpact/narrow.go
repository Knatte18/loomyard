// narrow.go declares the pure core of the derivation.
// From scanned sources, project files and a seed, it derives the test projects and filter terms a narrowed run takes.

package dotnetimpact

import (
	"fmt"
	"path"
	"slices"
	"sort"
)

// Scope is the answer of a derivation.
type Scope struct {
	// Whole is set when the derivation cannot narrow the run,
	// and Fallback says why.
	Whole    bool
	Fallback string
	// Projects are the test projects holding a selected class, in path order.
	Projects []Project
	// NoTestClass is set when a non-empty seed selected no test class.
	NoTestClass bool
}

// Project is one test project of a narrowed run.
type Project struct {
	// Path is the `.csproj` path relative to the tier's `dir`.
	Path string
	// Terms are the class filter terms of the project's selected classes, sorted and without repeats.
	Terms []string
	// classes are the selected classes, each with what a test filter can read of its tests.
	classes []testClass
}

// seed is what a derivation starts from.
type seed struct {
	// Files are the changed or targeted `.cs` paths relative to the tier's `dir`.
	Files map[string]bool
	// Types are the seeded names of types and extension members.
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

// narrow derives the Scope of seed over the scanned sources.
// projects lists every `.csproj` path the scan found, relative to the tier's `dir`.
// An empty seed is the empty scope, and a non-empty seed that selects no test class sets NoTestClass.
func narrow(sources []sourceFile, projects []string, s seed) Scope {
	if len(s.Files) == 0 && len(s.Types) == 0 {
		return Scope{}
	}
	index := newProjectIndex(projects)
	for _, file := range sortedKeys(s.Files) {
		if len(index.nearest(file)) == 0 {
			return wholeScope(fmt.Sprintf("no .csproj holds %s", file))
		}
	}

	var classes []classRef
	byName := map[string][]classRef{}
	for i, source := range sources {
		for _, decl := range source.Types {
			ref := classRef{index: len(classes), file: i, decl: decl}
			classes = append(classes, ref)
			byName[decl.Name] = append(byName[decl.Name], ref)
		}
	}

	closure := nameClosure(sources, s)
	selected := selectClasses(sources, classes, byName, closure, s)
	customCategories := slices.ContainsFunc(sources, func(source sourceFile) bool { return source.CustomCategories })

	terms := map[string][]string{}
	selectedClasses := map[string][]testClass{}
	for _, ref := range classes {
		if !selected[ref.index] || ref.decl.Abstract {
			continue
		}
		file := sources[ref.file].Rel
		owners := index.nearest(file)
		switch {
		case len(owners) == 0:
			return wholeScope(fmt.Sprintf("no .csproj holds %s", file))
		case len(owners) > 1:
			return wholeScope(fmt.Sprintf("%s holds more than one .csproj", index.nearestDir(file)))
		}
		term := filterTerm(ref.decl)
		terms[owners[0]] = append(terms[owners[0]], term)
		selectedClasses[owners[0]] = append(selectedClasses[owners[0]], testClass{term: term, tests: classTests(ref.decl, byName, customCategories)})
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

// nameClosure returns the seeded names and the names of the types and extension members declared in the seed files.
// The set also holds, transitively, those declared in a file whose identifiers hold a name of the set.
// An attribute class counts under its short name too.
func nameClosure(sources []sourceFile, s seed) map[string]bool {
	closure := map[string]bool{}
	for name := range s.Types {
		closure[name] = true
	}
	for _, source := range sources {
		if s.Files[source.Rel] {
			for _, name := range source.declaredNames() {
				closure[name] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, source := range sources {
			if !namesAny(source, closure) {
				continue
			}
			for _, name := range source.declaredNames() {
				if !closure[name] {
					closure[name] = true
					changed = true
				}
			}
		}
	}
	return closure
}

// namesAny reports whether the file's identifiers hold any name of the set.
func namesAny(source sourceFile, names map[string]bool) bool {
	for name := range names {
		if source.Identifiers[name] {
			return true
		}
	}
	return false
}

// selectClasses marks the test classes the seed selects.
// A test class is selected when its file is a seed file or holds a name of the closure.
// Every class deriving, transitively, from a selected abstract class is selected too.
func selectClasses(sources []sourceFile, classes []classRef, byName map[string][]classRef, closure map[string]bool, s seed) []bool {
	selected := make([]bool, len(classes))
	for _, ref := range classes {
		source := sources[ref.file]
		if isTestClass(ref.decl, byName, map[string]bool{}) && (s.Files[source.Rel] || namesAny(source, closure)) {
			selected[ref.index] = true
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

// projectIndex answers which `.csproj` files sit in which directory.
type projectIndex struct {
	byDir map[string][]string
}

// newProjectIndex returns the index of the `.csproj` paths in projects by their directory.
func newProjectIndex(projects []string) projectIndex {
	index := projectIndex{byDir: map[string][]string{}}
	for _, project := range projects {
		dir := path.Dir(project)
		index.byDir[dir] = append(index.byDir[dir], project)
	}
	return index
}

// nearestDir returns the nearest ancestor directory of file, up to the tier's `dir`, that holds a `.csproj`.
// It returns the empty string when none does.
func (index projectIndex) nearestDir(file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if len(index.byDir[dir]) > 0 {
			return dir
		}
		if dir == "." || dir == "/" {
			return ""
		}
	}
}

// nearest returns the `.csproj` paths of the nearest ancestor directory of file that holds one.
func (index projectIndex) nearest(file string) []string {
	dir := index.nearestDir(file)
	if dir == "" {
		return nil
	}
	return index.byDir[dir]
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
