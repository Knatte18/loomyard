// emptytier.go fails a passing go-json tier run in which a package that holds a test of the tier ran none.
// A tier command that lacks the tier's build tag runs such a package empty.

package gatecli

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// filterFlags are the go test flags whose filter may match nothing in a package,
// so a run that carries one cannot tell a missing tag from an empty match.
var filterFlags = []string{"run", "skip", "list", "bench"}

// costFlags are the go test flags that multiply or cut a run's cost without filtering its tests.
var costFlags = []string{"count", "race", "short", "cpu", "cover", "covermode", "coverpkg", "coverprofile", "msan"}

// changesCost reports whether args, a call's words after `--`, hold one of costFlags.
// A count of 1, which only turns the test cache off, does not count.
func changesCost(args []string) bool {
	for i, arg := range args {
		name := testFlagName(arg)
		if !slices.Contains(costFlags, name) {
			continue
		}
		_, value, joined := strings.Cut(arg, "=")
		if !joined && i+1 < len(args) {
			value = args[i+1]
		}
		if name != "count" || value != "1" {
			return true
		}
	}
	return false
}

// emptyTierFailure returns the failure line of a passing go-json tier run whose package ran no test.
// Such a package holds a Test function in a file that matches the tier's tag `tierN` on the host's GOOS and GOARCH.
// It returns "" when no package does.
// ran is the per-package count of tests that ran, keyed by import path.
// root is the worktree root that the invocation directories resolve against.
// A package belongs to the module, among those the invocations run in, with the longest module path that prefixes it.
// args are the call's own words after `--`.
// A filter among them exempts the run, since it may match nothing in a package.
// The run's args are not read, as the guard step appends its own `-run` filter there.
// A test the run's watch skip names does not count toward a package's tests.
// A run with no counts, such as a vstest one, has nothing to check.
func emptyTierFailure(run tierRun, root string, ran map[string]int, args []string) string {
	if len(ran) == 0 || slices.ContainsFunc(args, isFilterFlag) {
		return ""
	}
	modules := runModules(run, root)

	tag := tierName(run.number)
	tagged := build.Default
	tagged.BuildTags = []string{tag}
	var empty []string
	for pkg, count := range ran {
		if count > 0 {
			continue
		}
		dir := packageDir(modules, pkg)
		if dir != "" && holdsTierTest(tagged, dir, run.skip) {
			empty = append(empty, pkg)
		}
	}
	if len(empty) == 0 {
		return ""
	}
	sort.Strings(empty)
	return fmt.Sprintf("gate test: %s ran no test in %s although it holds tests under the build tag %s; the tier's command lacks its tag; way forward: add -tags %s to the tier's command with \"lym config gate\" from the prime%s", tag, strings.Join(empty, ", "), tag, tag, roleClause)
}

// isFilterFlag reports whether arg is one of filterFlags.
// It accepts one or two dashes, with or without the `test.` prefix and with or without an `=` value.
func isFilterFlag(arg string) bool {
	return slices.Contains(filterFlags, testFlagName(arg))
}

// testFlagName returns the name of the flag arg sets, without its dashes, `test.` prefix and `=` value.
// It returns "" for an arg that is no flag.
func testFlagName(arg string) string {
	if !strings.HasPrefix(arg, "-") {
		return ""
	}
	name := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "test.")
	name, _, _ = strings.Cut(name, "=")
	return name
}

// runModules returns the modules run's invocations run in: each module path, its go.mod's, mapped to its directory.
// root is the worktree root the invocation directories resolve against; a directory with no readable go.mod is left out.
func runModules(run tierRun, root string) map[string]string {
	modules := map[string]string{}
	for _, invocation := range run.invocations {
		dir := resolveRunDir(root, invocation.dir)
		if path := impactset.ModulePath(dir); path != "" {
			modules[path] = dir
		}
	}
	return modules
}

// moduleOf returns the module path of modules that holds the package with import path pkg, or "" when none does.
// modules maps module paths to directories, and the longest module path that prefixes pkg wins.
func moduleOf(modules map[string]string, pkg string) string {
	best := ""
	for path := range modules {
		if (pkg == path || strings.HasPrefix(pkg, path+"/")) && len(path) > len(best) {
			best = path
		}
	}
	return best
}

// packageDir returns the directory of the package with import path pkg, looked up in modules as moduleOf does.
// It returns "" when no module holds pkg.
func packageDir(modules map[string]string, pkg string) string {
	module := moduleOf(modules, pkg)
	if module == "" {
		return ""
	}
	return filepath.Join(modules[module], filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")))
}

// holdsTierTest reports whether a `_test.go` file in dir matches the build tags of tagged and declares a Test function.
// A Test function named in skipped does not count.
// A file that cannot be matched or parsed is left out: a build failure already failed the run.
func holdsTierTest(tagged build.Context, dir string, skipped []string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		if matches, err := tagged.MatchFile(dir, name); err != nil || !matches {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && isTestName(fn.Name.Name) && !slices.Contains(skipped, fn.Name.Name) {
				return true
			}
		}
	}
	return false
}

// isTestName reports whether name is a Test function name go test runs:
// `Test` followed by no lowercase letter, with `TestMain` apart.
func isTestName(name string) bool {
	rest, found := strings.CutPrefix(name, "Test")
	if !found || name == "TestMain" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(first)
}
