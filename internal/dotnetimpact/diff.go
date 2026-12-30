// diff.go declares Diff, the read of a C# working tree beside its base:
// the test methods that differ, the files that declare tests, the test projects and the projects that serve tests alone.

package dotnetimpact

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// testSDKPackage is the NuGet package every .NET test project references.
const testSDKPackage = "Microsoft.NET.Test.Sdk"

// Diff is the difference between a base and the working tree of a worktree, as its C# tests see it.
type Diff struct {
	tests []ChangedTest
	// testFiles are the `.cs` files that declare a test class in the base or in the working tree.
	testFiles map[string]bool
	// testProjects are the `.csproj` paths of the test projects of the working tree.
	testProjects map[string]bool
	// supportProjects are the `.csproj` paths of the projects that serve tests alone.
	supportProjects map[string]bool
}

// ReadDiff reads the C# sources and projects of the working tree under root, and the base's text of the changed files.
// changed are the worktree-relative slash paths that differ between the two.
// baseFile returns a path's text at the base and whether the base holds it.
func ReadDiff(root string, changed []string, baseFile func(rel string) ([]byte, bool, error)) (Diff, error) {
	head, projects, err := readTree(root)
	if err != nil {
		return Diff{}, fmt.Errorf("read the C# files: %w", err)
	}
	base := maps.Clone(head)
	for _, rel := range changed {
		if !strings.HasSuffix(rel, ".cs") {
			continue
		}
		delete(base, rel)
		data, found, err := baseFile(rel)
		if err != nil {
			return Diff{}, fmt.Errorf("read %s at the base: %w", rel, err)
		}
		if found {
			base[rel] = data
		}
		data, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			head[rel] = data
		case !errors.Is(err, fs.ErrNotExist):
			return Diff{}, fmt.Errorf("read %s: %w", rel, err)
		}
	}

	baseSources, headSources := parseSources(base), parseSources(head)
	headTestFiles := testClassFiles(headSources)
	testProjects, support, err := testAndSupportProjects(root, projects, headTestFiles)
	if err != nil {
		return Diff{}, err
	}
	testFiles := testClassFiles(baseSources)
	maps.Copy(testFiles, headTestFiles)
	return Diff{tests: changedTests(baseSources, headSources), testFiles: testFiles, testProjects: testProjects, supportProjects: support}, nil
}

// Tests returns the test methods the working tree adds or changes against the base, sorted by file and then source order.
func (d Diff) Tests() []ChangedTest {
	return d.tests
}

// DeclaresTests reports whether the `.cs` file rel declares a test class in the base or in the working tree.
// rel is a worktree-relative slash path.
func (d Diff) DeclaresTests(rel string) bool {
	return d.testFiles[rel]
}

// TestProjects returns the `.csproj` files of the test projects, as worktree-relative slash paths.
// A test project holds a test class in the working tree or references the test SDK.
func (d Diff) TestProjects() []string {
	return slices.Sorted(maps.Keys(d.testProjects))
}

// SupportProjects returns the `.csproj` files of the projects that serve tests alone, as worktree-relative slash paths.
// A word of such a project's path opens with `test`.
// Only test projects and other such projects of the working tree reference it.
func (d Diff) SupportProjects() []string {
	return slices.Sorted(maps.Keys(d.supportProjects))
}

// testClassFiles returns the paths of the sources that declare a test class.
func testClassFiles(sources []sourceFile) map[string]bool {
	_, byName := indexClasses(sources)
	files := map[string]bool{}
	for _, source := range sources {
		if slices.ContainsFunc(source.Types, func(decl typeDecl) bool { return isTestClass(decl, byName, map[string]bool{}) }) {
			files[source.Rel] = true
		}
	}
	return files
}

// testAndSupportProjects returns those of projects, `.csproj` paths relative to root, that are test projects,
// and those that serve tests alone.
// A test project holds a file of testFiles or references the test SDK.
func testAndSupportProjects(root string, projects []string, testFiles map[string]bool) (tests, support map[string]bool, err error) {
	tests = map[string]bool{}
	index := newProjectIndex(projects)
	for file := range testFiles {
		for _, project := range index.nearest(file) {
			tests[project] = true
		}
	}
	users := map[string][]string{}
	for _, project := range projects {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(project)))
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", project, err)
		}
		if slices.ContainsFunc(includedItems(data, "PackageReference"), func(name string) bool { return strings.EqualFold(name, testSDKPackage) }) {
			tests[project] = true
		}
		for _, reference := range includedItems(data, "ProjectReference") {
			used := path.Join(path.Dir(project), strings.ReplaceAll(reference, `\`, "/"))
			users[used] = append(users[used], project)
		}
	}
	return tests, impactset.TestSupport(users, func(project string) bool { return tests[project] }, impactset.NamesTests), nil
}

// includedItems returns what the `Include` attributes of a project file's items of the type item name, in file order.
// A file that is no valid XML gives the items before its fault.
func includedItems(project []byte, item string) []string {
	var included []string
	decoder := xml.NewDecoder(bytes.NewReader(project))
	for {
		token, err := decoder.Token()
		if err != nil {
			return included
		}
		element, isStart := token.(xml.StartElement)
		if !isStart || element.Name.Local != item {
			continue
		}
		for _, attr := range element.Attr {
			if attr.Name.Local != "Include" {
				continue
			}
			for _, name := range strings.Split(attr.Value, ";") {
				if name = strings.TrimSpace(name); name != "" {
					included = append(included, name)
				}
			}
		}
	}
}
