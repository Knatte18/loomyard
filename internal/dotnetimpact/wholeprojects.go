// wholeprojects.go finds the projects to run whole, where a change may reach classes that cannot be told.
// Such are those of F# and Visual Basic code, which is not read.
// So are those of C# files with unsettled conditional branches and those generated from `.feature` files.

package dotnetimpact

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// testPackageWords are the words of which the package of a test framework or its SDK holds one.
var testPackageWords = []string{"test", "xunit", "nunit", "tunit", "expecto"}

// scannedTree is the scanned sources of a tree with what is indexed of them.
type scannedTree struct {
	sources []sourceFile
	// owners holds the projects of each source.
	owners  [][]string
	classes []classRef
	byName  map[string][]classRef
	index   projectIndex
	texts   projectTexts
	// features are the paths of the `.feature` files.
	features []string
	links    linkIndex
	// customCategories is set when a source declares a test category attribute of its own.
	customCategories bool
	// references holds the direct references of each project;
	// nil for a tree with no `.feature` file and no F# or Visual Basic project.
	references map[string][]string
}

// projectsRunWhole returns the projects that a change of s needs run without a class filter.
// reached marks the files the change reaches.
// They are test projects, every F# or Visual Basic project over the change,
// and every project of `.feature` files whose step definitions the change reaches.
func (t scannedTree) projectsRunWhole(s seed, reached []bool) map[string]bool {
	candidates := t.projectsThroughOtherLanguages(t.changedProjects(s))
	// A set-up fixture selects test classes by their namespace, which an unsettled file does not tell.
	fixtures := t.setUpFixtureProjects(reached)
	for i, source := range t.sources {
		if source.Unsettled && (reached[i] ||
			slices.ContainsFunc(t.owners[i], func(project string) bool { return fixtures[project] })) {
			for _, project := range t.owners[i] {
				candidates[project] = true
			}
		}
	}
	whole := t.featureProjects(s, reached)
	if len(candidates) == 0 {
		return whole
	}
	holding := t.projectsHoldingTests()
	for project := range candidates {
		// The source of an F# or Visual Basic project is not read, so it may hold tests whatever its project file says.
		if slices.Contains(otherLanguageExtensions, path.Ext(project)) ||
			holding[project] || impactset.NamesTests(project) || referencesTestPackage(t.texts[project]) {
			whole[project] = true
		}
	}
	return whole
}

// featureProjects returns the projects of the `.feature` files that may run step definitions a change reaches.
// Those are the step definitions of the files marked in reached and of the Bindings of s.
// A `.feature` file belongs to the project in the nearest directory above it.
// It may run the steps of that project and of every project it references, directly or through others.
func (t scannedTree) featureProjects(s seed, reached []bool) map[string]bool {
	running := map[string]bool{}
	bound := map[string]bool{}
	bind := func(projects []string) {
		for _, project := range projects {
			bound[project] = true
		}
	}
	for file := range s.Bindings {
		bind(t.index.owners(file))
	}
	for i, source := range t.sources {
		if source.Binding && reached[i] {
			bind(t.owners[i])
		}
	}
	if len(bound) == 0 || len(t.features) == 0 {
		return running
	}
	for _, feature := range t.features {
		for _, project := range t.index.nearest(feature) {
			if !running[project] && (bound[project] || referencesAny(project, t.references, bound, map[string]bool{})) {
				running[project] = true
			}
		}
	}
	return running
}

// setUpFixtureProjects returns the projects of the set-up fixtures in the files marked in reached.
// Such a fixture is a non-abstract class.
func (t scannedTree) setUpFixtureProjects(reached []bool) map[string]bool {
	projects := map[string]bool{}
	for _, ref := range t.classes {
		if !reached[ref.file] {
			continue
		}
		if ref.decl.Abstract || !isSetUpFixture(ref.decl, t.byName, map[string]bool{}) {
			continue
		}
		for _, project := range t.owners[ref.file] {
			projects[project] = true
		}
	}
	return projects
}

// changedProjects returns the projects that compile a file of s or a file declaring a type of s.
func (t scannedTree) changedProjects(s seed) map[string]bool {
	changed := map[string]bool{}
	add := func(projects []string) {
		for _, project := range projects {
			changed[project] = true
		}
	}
	for file := range s.Files {
		add(t.index.owners(file))
	}
	for i, source := range t.sources {
		if slices.ContainsFunc(source.declaredNames(), func(name string) bool { return s.Types[name] }) {
			add(t.owners[i])
		}
	}
	return changed
}

// projectsThroughOtherLanguages returns the projects that may use a project of changed through F# or Visual Basic code.
// They are the projects of those languages that reference one of changed, directly or through others,
// and every project that so references one of them.
func (t scannedTree) projectsThroughOtherLanguages(changed map[string]bool) map[string]bool {
	through := map[string]bool{}
	projects := t.texts.projects()
	others := slices.DeleteFunc(slices.Clone(projects), func(project string) bool {
		return !slices.Contains(otherLanguageExtensions, path.Ext(project))
	})
	if len(others) == 0 {
		return through
	}
	for _, project := range others {
		if referencesAny(project, t.references, changed, map[string]bool{}) {
			through[project] = true
		}
	}
	users := map[string]bool{}
	for _, project := range projects {
		if through[project] || referencesAny(project, t.references, through, map[string]bool{}) {
			users[project] = true
		}
	}
	return users
}

// projects returns the paths of the project files, of every .NET language, in path order.
func (t projectTexts) projects() []string {
	return slices.DeleteFunc(sortedKeys(t), func(file string) bool { return path.Ext(file) == sharedItemsExtension })
}

// directReferences returns the projects that each project references directly.
// unresolved returns the expression of the projects that a reference counts for when its path cannot be resolved.
func (t projectTexts) directReferences(unresolved func(include string) *regexp.Regexp) map[string][]string {
	projects := t.projects()
	references := map[string][]string{}
	for _, project := range projects {
		references[project] = t.references(project, projects, unresolved)
	}
	return references
}

// everyProject returns the expression that matches every project, whatever the reference to it reads.
func everyProject(string) *regexp.Regexp {
	return globExpression("**")
}

// projectsEndingAs returns the expression of the projects whose path ends as include does after its last property.
// It matches every project when include holds no property, or when that ending cannot be told either.
func projectsEndingAs(include string) *regexp.Regexp {
	include = strings.ReplaceAll(include, `\`, "/")
	closing := strings.LastIndex(include, ")")
	ending := include[closing+1:]
	if closing < 0 || ending == "" || strings.ContainsAny(ending, untoldCharacters) {
		return everyProject(include)
	}
	ending = path.Clean(ending)
	if strings.HasPrefix(ending, "../") {
		// The folder that the parent steps lead to is not known, so only what follows them is left.
		ending = path.Clean("/" + ending)
	}
	return globExpression("**" + ending)
}

// references returns those of projects that project references directly.
// unresolved returns the expression of those that a reference counts for when its path cannot be resolved.
func (t projectTexts) references(project string, projects []string, unresolved func(include string) *regexp.Regexp) []string {
	var referenced []string
	for _, include := range includedItems(t[project], "ProjectReference") {
		expression := unresolved(include)
		if item, ok := resolveItem(project, project, include); ok {
			expression = globExpression(item)
		}
		for _, candidate := range projects {
			if expression.MatchString(candidate) {
				referenced = append(referenced, candidate)
			}
		}
	}
	return referenced
}

// projectReferencingOutside returns the first project, in path order, that references one above the top of the tree.
// It returns "" when none does.
func (t projectTexts) projectReferencingOutside() string {
	for _, project := range t.projects() {
		for _, include := range includedItems(t[project], "ProjectReference") {
			if item, ok := resolveItem(project, project, include); ok && strings.HasPrefix(item, "../") {
				return project
			}
		}
	}
	return ""
}

// referencesAny reports whether project references one of targets, directly or through other projects.
// references holds the direct references of each project, and visited the projects already searched.
func referencesAny(project string, references map[string][]string, targets, visited map[string]bool) bool {
	visited[project] = true
	return slices.ContainsFunc(references[project], func(referenced string) bool {
		return targets[referenced] || !visited[referenced] && referencesAny(referenced, references, targets, visited)
	})
}

// projectsHoldingTests returns the `.csproj` paths of the projects that compile a test class.
func (t scannedTree) projectsHoldingTests() map[string]bool {
	holding := map[string]bool{}
	for _, ref := range t.classes {
		if isTestClass(ref.decl, t.byName, map[string]bool{}) {
			for _, project := range t.owners[ref.file] {
				holding[project] = true
			}
		}
	}
	return holding
}

// referencesTestPackage reports whether the text of a project file names a test framework as a package or its SDK.
func referencesTestPackage(project []byte) bool {
	names := append(includedItems(project, "PackageReference"), attributeValues(project, "Project", "Sdk")...)
	return slices.ContainsFunc(names, func(name string) bool {
		name = strings.ToLower(name)
		return slices.ContainsFunc(testPackageWords, func(word string) bool { return strings.Contains(name, word) })
	})
}
