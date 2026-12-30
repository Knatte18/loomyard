// wholeprojects.go finds the projects to run whole, where a change may reach classes that cannot be told.
// Such are those of F# and Visual Basic code, which is not read,
// and those of C# files with unsettled conditional branches.

package dotnetimpact

import (
	"path"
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
}

// projectsRunWhole returns the projects that a change of s, which reaches reached, needs run without a class filter.
// They are test projects and every F# or Visual Basic project over the change.
func (t scannedTree) projectsRunWhole(s seed, reached reach) map[string]bool {
	candidates := t.projectsThroughOtherLanguages(t.changedProjects(s))
	// A set-up fixture selects test classes by their namespace, which an unsettled file does not tell.
	fixtures := t.setUpFixtureProjects(s, reached)
	for i, source := range t.sources {
		if source.Unsettled && (s.Files[source.Rel] || reached.holds(source, t.owners[i]) ||
			slices.ContainsFunc(t.owners[i], func(project string) bool { return fixtures[project] })) {
			for _, project := range t.owners[i] {
				candidates[project] = true
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	holding := t.projectsHoldingTests()
	whole := map[string]bool{}
	for project := range candidates {
		// The source of an F# or Visual Basic project is not read, so it may hold tests whatever its project file says.
		if slices.Contains(otherLanguageExtensions, path.Ext(project)) ||
			holding[project] || impactset.NamesTests(project) || referencesTestPackage(t.texts[project]) {
			whole[project] = true
		}
	}
	return whole
}

// setUpFixtureProjects returns the projects of the set-up fixtures that s and reached select.
// Such a fixture is a non-abstract class whose file is a seed file of s or names something reached.
func (t scannedTree) setUpFixtureProjects(s seed, reached reach) map[string]bool {
	projects := map[string]bool{}
	for _, ref := range t.classes {
		source := t.sources[ref.file]
		if !s.Files[source.Rel] && !reached.holds(source, t.owners[ref.file]) {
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
	var projects, others []string
	for _, file := range sortedKeys(t.texts) {
		if path.Ext(file) == sharedItemsExtension {
			continue
		}
		projects = append(projects, file)
		if slices.Contains(otherLanguageExtensions, path.Ext(file)) {
			others = append(others, file)
		}
	}
	if len(others) == 0 {
		return through
	}
	references := map[string][]string{}
	for _, project := range projects {
		references[project] = t.texts.references(project, projects)
	}
	for _, project := range others {
		if referencesAny(project, references, changed, map[string]bool{}) {
			through[project] = true
		}
	}
	users := map[string]bool{}
	for _, project := range projects {
		if through[project] || referencesAny(project, references, through, map[string]bool{}) {
			users[project] = true
		}
	}
	return users
}

// references returns those of projects that project references directly.
// A reference whose path cannot be resolved counts as one to every project.
func (t projectTexts) references(project string, projects []string) []string {
	var referenced []string
	for _, include := range includedItems(t[project], "ProjectReference") {
		item, ok := resolveItem(project, project, include)
		if !ok {
			return projects
		}
		expression := globExpression(item)
		for _, candidate := range projects {
			if expression.MatchString(candidate) {
				referenced = append(referenced, candidate)
			}
		}
	}
	return referenced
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
