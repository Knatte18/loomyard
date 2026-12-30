// redfirstreach.go finds the Go tests a diff adds or changes:
// those of its changed test files, and those that reach a changed helper package.

package gatecli

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/testreach"
)

// changedTestsAt returns the tests the working tree head adds or changes against the tree base.
// changed are the worktree-relative slash paths that differ between the two.
// kept holds the worktree-relative slash directories of the test-only packages with their working-tree text.
// It covers the `_test.go` files of each package of module, or of a module nested in it, that holds a changed one.
// A kept package with a changed non-test Go file adds its own test files.
// It adds those of each package that imports it too, directly or through other kept packages.
// Each test's package is under its own module's import path.
func changedTestsAt(base, head sourceTree, module goModule, changed []string, kept map[string]bool) ([]testreach.ChangedTest, error) {
	modules, err := goModulesWithNested(module)
	if err != nil {
		return nil, err
	}
	helperDirs, importerDirs, err := reachedHelpers(modules, changed, kept)
	if err != nil {
		return nil, err
	}
	dirs := changedTestDirs(module.rel, changed)
	maps.Copy(dirs, importerDirs)
	baseTests, headTests, err := readTestFiles(base, head, modules, dirs)
	if err != nil {
		return nil, err
	}
	baseHelpers, err := readHelperFiles(base, modules, helperDirs)
	if err != nil {
		return nil, err
	}
	headHelpers, err := readHelperFiles(head, modules, helperDirs)
	if err != nil {
		return nil, err
	}
	var tests []testreach.ChangedTest
	for i, holder := range modules {
		changedTests, err := testreach.ChangedTests(testreachModule(holder),
			testreach.Sources{Tests: baseTests[i], Helpers: baseHelpers},
			testreach.Sources{Tests: headTests[i], Helpers: headHelpers})
		if err != nil {
			return nil, err
		}
		tests = append(tests, changedTests...)
	}
	return tests, nil
}

// reachedHelpers returns the packages of kept that a change to a helper reaches,
// and the packages whose tests may reach one of them.
// The first are those with a changed non-test Go file and those of kept that import one, directly or through others.
// The second are the first and every package whose test files import one of them.
// modules are a module and those nested in it, by directory.
func reachedHelpers(modules []goModule, changed []string, kept map[string]bool) (helpers, testDirs map[string]bool, err error) {
	helpers, testDirs = map[string]bool{}, map[string]bool{}
	var queue []string
	reach := func(dir string) {
		if !helpers[dir] {
			helpers[dir], testDirs[dir] = true, true
			queue = append(queue, dir)
		}
	}
	for _, rel := range changed {
		if dir := path.Dir(rel); path.Ext(rel) == ".go" && !strings.HasSuffix(rel, "_test.go") && kept[dir] {
			reach(dir)
		}
	}
	if len(queue) == 0 {
		return helpers, testDirs, nil
	}
	users, _, err := goPackageImports(modules)
	if err != nil {
		return nil, nil, err
	}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		for _, user := range users[dir] {
			if testDir, isTest := strings.CutSuffix(user, goTestUnit); isTest {
				if builtByItsModule(modules, testDir) {
					testDirs[testDir] = true
				}
			} else if kept[user] {
				reach(user)
			}
		}
	}
	return helpers, testDirs, nil
}

// builtByItsModule reports whether the deepest of modules that holds the package directory dir builds it:
// no go.mod lies in dir or above it below that module's root.
func builtByItsModule(modules []goModule, dir string) bool {
	module := modules[moduleIndexOf(modules, dir)]
	for pkg := modulePackageOf(module.rel, dir); pkg != "."; pkg = path.Dir(pkg) {
		if _, err := os.Stat(filepath.Join(module.dir, filepath.FromSlash(pkg), goModFile)); err == nil {
			return false
		}
	}
	return true
}

// changedTestDirs returns the packages of the module at moduleRel that hold a changed `_test.go` file.
func changedTestDirs(moduleRel string, changed []string) map[string]bool {
	dirs := map[string]bool{}
	for _, rel := range changed {
		if dir := path.Dir(rel); strings.HasSuffix(rel, "_test.go") && isModulePackage(moduleRel, dir) {
			dirs[dir] = true
		}
	}
	return dirs
}

// moduleIndexOf returns the index of the deepest of modules that holds the directory dir.
// modules are sorted by directory, and a directory none of them holds gets the first.
func moduleIndexOf(modules []goModule, dir string) int {
	holder := 0
	for i, module := range modules {
		if inModule(module.rel, dir) {
			holder = i
		}
	}
	return holder
}

// testFileSets reads the `_test.go` files of each package of module that holds a changed one, in the trees base and head.
// changed are the worktree-relative slash paths that differ between the two.
// It returns module and the modules nested in it, and per module the files of each tree that lie in its packages,
// so a package of a nested module counts under that module.
func testFileSets(base, head sourceTree, module goModule, changed []string) ([]goModule, []testreach.FileSet, []testreach.FileSet, error) {
	modules, err := goModulesWithNested(module)
	if err != nil {
		return nil, nil, nil, err
	}
	baseFiles, headFiles, err := readTestFiles(base, head, modules, changedTestDirs(module.rel, changed))
	if err != nil {
		return nil, nil, nil, err
	}
	return modules, baseFiles, headFiles, nil
}

// readTestFiles reads the `_test.go` files of each directory of dirs, in the trees base and head.
// It returns per module of modules the files of each tree that lie in its packages.
func readTestFiles(base, head sourceTree, modules []goModule, dirs map[string]bool) ([]testreach.FileSet, []testreach.FileSet, error) {
	baseFiles, headFiles := make([]testreach.FileSet, len(modules)), make([]testreach.FileSet, len(modules))
	for i := range modules {
		baseFiles[i], headFiles[i] = testreach.FileSet{}, testreach.FileSet{}
	}
	isTestFile := func(name string) bool { return strings.HasSuffix(name, "_test.go") }
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		holder := moduleIndexOf(modules, dir)
		if err := readGoFiles(base, dir, isTestFile, baseFiles[holder]); err != nil {
			return nil, nil, err
		}
		if err := readGoFiles(head, dir, isTestFile, headFiles[holder]); err != nil {
			return nil, nil, err
		}
	}
	return baseFiles, headFiles, nil
}

// readHelperFiles returns, by import path, the non-test Go files of each directory of dirs in tree.
// A file the go command ignores for its name is left out.
func readHelperFiles(tree sourceTree, modules []goModule, dirs map[string]bool) (map[string]testreach.FileSet, error) {
	isSource := func(name string) bool {
		return !strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, ".")
	}
	packages := map[string]testreach.FileSet{}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		files := testreach.FileSet{}
		if err := readGoFiles(tree, dir, isSource, files); err != nil {
			return nil, err
		}
		if len(files) > 0 {
			module := modules[moduleIndexOf(modules, dir)]
			packages[path.Join(module.path, modulePackageOf(module.rel, dir))] = files
		}
	}
	return packages, nil
}

// readGoFiles adds to files each Go file tree holds directly in dir whose name keep accepts.
func readGoFiles(tree sourceTree, dir string, keep func(name string) bool, files testreach.FileSet) error {
	names, err := tree.goFiles(dir)
	if err != nil {
		return fmt.Errorf("list the Go files of %s: %w", dir, err)
	}
	for _, name := range names {
		if !keep(name) {
			continue
		}
		data, found, err := tree.file(path.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read %s: %w", path.Join(dir, name), err)
		}
		if found {
			files[path.Join(dir, name)] = data
		}
	}
	return nil
}
