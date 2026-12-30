// narrow.go declares the pure core of the derivation.
// From scanned sources, project files and a seed, it derives the test projects and filter terms a narrowed run takes.

package dotnetimpact

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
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
	// Unselected are the changed files that select no test, as worktree-relative paths in order.
	// A target of a plan's card that names no file stands for itself.
	Unselected []string
	// changes holds what each changed file selects by itself, in the order of the files.
	// It is empty for a Whole Scope and for one with NoTestClass.
	changes []changeSelection
}

// changeSelection is a changed file, or a card's target, and the projects it selects by itself.
type changeSelection struct {
	label    string
	projects []Project
}

// UnselectedUnderFilter returns, in order, the changed files none of whose tests the filter expression may select.
// The expression is one of `dotnet test --filter`, and the files of Unselected are among those returned.
// An empty expression gives Unselected itself.
func (s Scope) UnselectedUnderFilter(expression string) []string {
	if len(s.changes) == 0 {
		return s.Unselected
	}
	var unselected []string
	for _, change := range s.changes {
		if !slices.ContainsFunc(change.projects, func(project Project) bool {
			return len(project.Terms) == 0 || len(project.TermsUnderFilter(expression)) > 0
		}) {
			unselected = append(unselected, change.label)
		}
	}
	return unselected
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
	// The link names of test collections are among them.
	Types map[string]bool
	// Served are identifiers in the type arguments of generic interfaces that a version of a changed file implements.
	// One that is no type of the scanned sources counts for nothing.
	Served map[string]bool
	// Bindings are the files of Files that hold step definitions in either version.
	Bindings map[string]bool
	// Initializers are the files of Files that hold an assembly initializer in either version.
	Initializers map[string]bool
	// Declared maps a file of Files to the types that either of its versions declares.
	Declared map[string][]typeDecl
}

// newSeed returns an empty seed to add to.
func newSeed() seed {
	return seed{
		Files: map[string]bool{}, Types: map[string]bool{}, Served: map[string]bool{},
		Bindings: map[string]bool{}, Initializers: map[string]bool{}, Declared: map[string][]typeDecl{},
	}
}

// seeds are the changes a derivation starts from, each under the name a reader knows it by.
type seeds map[string]seed

// at returns the seed under label, which it adds when there is none.
func (s seeds) at(label string) seed {
	if _, ok := s[label]; !ok {
		s[label] = newSeed()
	}
	return s[label]
}

// joined returns one seed that holds what every one of s holds.
func (s seeds) joined() seed {
	all := newSeed()
	for _, part := range s {
		maps.Copy(all.Files, part.Files)
		maps.Copy(all.Types, part.Types)
		maps.Copy(all.Served, part.Served)
		maps.Copy(all.Bindings, part.Bindings)
		maps.Copy(all.Initializers, part.Initializers)
		maps.Copy(all.Declared, part.Declared)
	}
	return all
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

// narrow derives the Scope of changes over the scanned sources.
// projects holds the project files the scan found, by their paths relative to the tier's `dir`.
// features are the paths of the `.feature` files, relative to it too.
// No change is the empty scope, and changes that select no test set NoTestClass.
func narrow(sources []sourceFile, projects projectTexts, features []string, changes seeds) Scope {
	if len(changes) == 0 {
		return Scope{}
	}
	s := changes.joined()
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
	tree := scannedTree{
		sources: sources, owners: owners, classes: classes, byName: byName,
		index: index, texts: projects, features: features, links: newLinkIndex(sources, owners, s.Types),
		customCategories: slices.ContainsFunc(sources, func(source sourceFile) bool { return source.CustomCategories }),
		references:       sync.OnceValue(func() map[string][]string { return projects.directReferences(everyProject) }),
	}
	selected, reason := tree.projectsOf(tree.selectedBy(s))
	if reason != "" {
		return wholeScope(reason)
	}
	if len(selected) == 0 {
		return Scope{NoTestClass: true, Unselected: sortedKeys(changes)}
	}
	scope := Scope{Projects: selected, changes: tree.selectionsOf(changes, selected)}
	scope.Unselected = scope.UnselectedUnderFilter("")
	return scope
}

// projectsOf returns the projects to run for the classes marked in selected and the projects of whole, in path order.
// The project of a marked class whose fixture has a name of its own runs whole too:
// no class term selects its tests.
// reason is why the run cannot be narrowed, empty when it can.
func (t scannedTree) projectsOf(selected []bool, whole map[string]bool) (projects []Project, reason string) {
	whole = maps.Clone(whole)
	terms := map[string][]string{}
	selectedClasses := map[string][]testClass{}
	for _, ref := range t.classes {
		if !selected[ref.index] || ref.decl.Abstract {
			continue
		}
		file := t.sources[ref.file].Rel
		switch {
		case len(t.owners[ref.file]) == 0:
			return nil, fmt.Sprintf("no .csproj holds %s", file)
		case len(t.index.nearest(file)) > 1:
			return nil, fmt.Sprintf("%s holds more than one .csproj", t.index.nearestDir(file))
		}
		class := testClass{term: filterTerm(ref.decl), tests: classTests(ref.decl, t.byName, t.customCategories)}
		renamed := isRenamedFixture(withBases([]typeDecl{ref.decl}, t.byName))
		for _, project := range t.owners[ref.file] {
			if renamed {
				whole[project] = true
			}
			terms[project] = append(terms[project], class.term)
			selectedClasses[project] = append(selectedClasses[project], class)
		}
	}
	for project := range whole {
		terms[project], selectedClasses[project] = nil, nil
	}
	for _, projectPath := range sortedKeys(terms) {
		list := terms[projectPath]
		sort.Strings(list)
		projects = append(projects, Project{Path: projectPath, Terms: slices.Compact(list), classes: selectedClasses[projectPath]})
	}
	return projects, ""
}

// selectionsOf returns what each of changes selects by itself, in the order of their labels.
// joined are the projects the changes select together, which can all be narrowed.
func (t scannedTree) selectionsOf(changes seeds, joined []Project) []changeSelection {
	labels := sortedKeys(changes)
	if len(labels) == 1 {
		return []changeSelection{{label: labels[0], projects: joined}}
	}
	selections := make([]changeSelection, len(labels))
	for i, label := range labels {
		// What one change selects is part of what all select, so no reason against narrowing comes up here.
		projects, _ := t.projectsOf(t.selectedBy(changes[label]))
		selections[i] = changeSelection{label: label, projects: projects}
	}
	return selections
}

// selectedBy marks the test classes that s selects, and returns the projects it needs run without a class filter.
func (t scannedTree) selectedBy(s seed) (selected []bool, whole map[string]bool) {
	reached := t.links.reachedBy(s)
	return selectClasses(t.owners, t.classes, t.byName, reached), t.projectsRunWhole(s, reached)
}

// wholeScope returns the Scope of a run that cannot be narrowed.
func wholeScope(reason string) Scope {
	return Scope{Whole: true, Fallback: reason}
}

// noTypeReason returns the reason of a Whole Scope for a changed or targeted file that declares no type.
func noTypeReason(file string) string {
	return fmt.Sprintf("%s declares no type", file)
}

// selectClasses marks the test classes that a change reaching the files marked in reached selects.
// A test class is selected when its file is reached.
// Every class deriving, transitively, from a selected abstract class is selected too.
// So is every test class whose tests a set-up fixture in a reached file runs around:
// a non-abstract class with a `SetUpFixture` attribute, its own or one of its base chain.
// owners holds the projects of each source.
func selectClasses(owners [][]string, classes []classRef, byName map[string][]classRef, reached []bool) []bool {
	selected := make([]bool, len(classes))
	for _, ref := range classes {
		if !reached[ref.file] {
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
	if !decl.isClass() {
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
