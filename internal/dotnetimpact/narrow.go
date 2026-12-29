// narrow.go declares the pure core of the derivation.
// From scanned sources, project files and a seed, it derives the test projects and filter terms a narrowed run takes.

package dotnetimpact

import (
	"fmt"
	"path"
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

	classes, byName := declaredClasses(sources)
	projectDirs := make([]string, len(sources))
	for i, source := range sources {
		projectDirs[i] = index.nearestDir(source.Rel)
	}
	reached := closeOver(sources, projectDirs, s)
	selected := selectClasses(sources, projectDirs, classes, byName, reached, s)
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

// noTypeReason returns the reason of a Whole Scope for a changed or targeted file that declares no type.
func noTypeReason(file string) string {
	return fmt.Sprintf("%s declares no type", file)
}

// declaredClasses returns every type declaration of the sources in order, and the same by type name.
func declaredClasses(sources []sourceFile) (classes []classRef, byName map[string][]classRef) {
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

// reach is what a seed reaches through the sources.
type reach struct {
	// names are the names of the reached types and extension members.
	names map[string]bool
	// projects are the directories of the projects whose every file counts as naming one of names.
	projects map[string]bool
}

// holds reports whether the source, whose project lies in projectDir, names something reached.
func (r reach) holds(source sourceFile, projectDir string) bool {
	return r.projects[projectDir] || holdsAny(source.Identifiers, r.names)
}

// closeOver returns what the seed reaches.
// That is the seeded names, the names the seed files declare and, transitively, those a file naming one of them declares.
// A `global using` that names one of them makes every file of its project name it.
// projectDirs holds the directory of each source's project.
func closeOver(sources []sourceFile, projectDirs []string, s seed) reach {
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
			if !reached.projects[projectDirs[i]] && holdsAny(source.GlobalUsings, reached.names) {
				reached.projects[projectDirs[i]] = true
				changed = true
			}
			if !reached.holds(source, projectDirs[i]) {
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
func selectClasses(sources []sourceFile, projectDirs []string, classes []classRef, byName map[string][]classRef, reached reach, s seed) []bool {
	selected := make([]bool, len(classes))
	for _, ref := range classes {
		source := sources[ref.file]
		if !s.Files[source.Rel] && !reached.holds(source, projectDirs[ref.file]) {
			continue
		}
		if isTestClass(ref.decl, byName, map[string]bool{}) {
			selected[ref.index] = true
		}
		if ref.decl.Abstract || !isSetUpFixture(ref.decl, byName, map[string]bool{}) {
			continue
		}
		for _, other := range classes {
			if projectDirs[other.file] == projectDirs[ref.file] && isInNamespace(other.decl.Namespace, ref.decl.Namespace) &&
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
