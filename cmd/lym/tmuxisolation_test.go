// tmuxisolation_test.go enforces the Tmux Test Isolation Invariant (`PATTERN-test-isolation`):
// every test package runs its tests through the `Main` of `internal/testkit/testmain`,
// or of the network module's own kit in that module, under every tag set and platform that builds its test files.

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"io"
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedNoTmuxMain is the Tmux Test Isolation Invariant allowlist, keyed by package directory with a trailing "/".
// An entry names one package and a reason naming why that package's TestMain cannot call `testmain.Main`.
// An exempt TestMain removes the process run directory after m.Run through `lymtemp.Remove`.
// What the entry lets through is the package's tmux isolation and its `t.TempDir` trees;
// after a kill, those trees stay in the bare system temp directory.
// "Does not start tmux" is not a reason: that has no static shape,
// and a package's `t.TempDir` trees belong in the process run directory,
// so the rule covers every test package, at the cost of one run directory per test binary.
var allowedNoTmuxMain = []scankit.Entry{}

// isolationTagSets are the tag sets a package's test files are compiled under:
// untagged, each `tierN` tag alone, and every `tierN` tag together.
var isolationTagSets = [][]string{
	nil, {"tier0"}, {"tier1"}, {"tier2"}, {"tier3"}, {"tier0", "tier1", "tier2", "tier3"},
}

// isolationPlatforms are the platforms each tag set is checked on.
var isolationPlatforms = []struct{ goos, goarch string }{
	{"linux", "amd64"}, {"windows", "amd64"}, {"darwin", "arm64"},
}

// isolationFile is the evidence collected for one test file.
type isolationFile struct {
	rel          string
	data         []byte
	testMain     bool
	callsKitMain bool
}

// compilesUnder reports whether the file compiles under the tag set on the platform.
func (f isolationFile) compilesUnder(t *testing.T, tags []string, goos, goarch string) bool {
	t.Helper()
	context := build.Default
	context.GOOS, context.GOARCH, context.CgoEnabled, context.BuildTags = goos, goarch, true, tags
	context.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(f.data)), nil }
	dir, name := path.Split(f.rel)
	compiles, err := context.MatchFile(dir, name)
	if err != nil {
		t.Fatalf("MatchFile(%s) = %v; want nil", f.rel, err)
	}
	return compiles
}

const (
	testmainImportPath = "github.com/Knatte18/loomyard/internal/testkit/testmain"
	// testmainDir is the kit's own directory, whose tests call the entry point unqualified since they cannot import it.
	testmainDir = "internal/testkit/testmain"
)

// underNetworkModule reports whether the slash-separated path is the network module's directory or lies under it.
func underNetworkModule(rel string) bool {
	return rel == scankit.NetworkModuleDir || strings.HasPrefix(rel, scankit.NetworkModuleDir+"/")
}

// testMainKitOf returns the test main kit the package directory must run through:
// its import path, and its own directory when the kit's tests call it unqualified.
func testMainKitOf(dir string) (importPath, kitDir string) {
	if underNetworkModule(dir) {
		return scankit.NetworkModulePath + "/testkit/testmain", ""
	}
	return testmainImportPath, testmainDir
}

// kitImportName returns the name the file binds the kit's import path to, or "" when it does not import the kit.
func kitImportName(file *ast.File, importPath string) string {
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) != importPath {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return path.Base(importPath)
	}
	return ""
}

// declaresTestMain reports whether the file, in package directory dir, declares TestMain;
// and whether that function calls the Main of the directory's test main kit.
func declaresTestMain(file *ast.File, dir string) (declared, callsKitMain bool) {
	importPath, kitDir := testMainKitOf(dir)
	kitName := kitImportName(file, importPath)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "TestMain" || fn.Body == nil {
			continue
		}
		declared = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); ok && kitName != "" && pkg.Name == kitName && fun.Sel.Name == "Main" {
					callsKitMain = true
				}
			case *ast.Ident:
				if dir == kitDir && fun.Name == "Main" {
					callsKitMain = true
				}
			}
			return true
		})
	}
	return declared, callsKitMain
}

// tmuxIsolationFailures walks the test files under opts and returns the failure lines of the violating packages.
// It also returns the number of files scanned.
// Every package with a test file is checked, tagged or not.
func tmuxIsolationFailures(t *testing.T, opts scankit.Options, allow *scankit.Allowlist) (failures []string, scanned int) {
	t.Helper()
	opts.Filter = scankit.Test
	packages := map[string][]isolationFile{}
	scanned = scankit.Walk(t, opts, func(f *scankit.File) {
		dir := path.Dir(f.Rel)
		declared, calls := declaresTestMain(f.AST(t, scankit.SharedMode), dir)
		packages[dir] = append(packages[dir], isolationFile{rel: f.Rel, data: f.Data, testMain: declared, callsKitMain: calls})
	})

	for dir, files := range packages {
		if allow.Allowed(dir + "/") {
			continue
		}
		importPath, _ := testMainKitOf(dir)
		kitMain := path.Base(importPath) + ".Main"
		for _, f := range files {
			if f.testMain && !f.callsKitMain {
				failures = append(failures, fmt.Sprintf("%s: TestMain in %s does not call %s", dir, f.rel, kitMain))
			}
		}
		for _, tags := range isolationTagSets {
			var missing []string
			for _, platform := range isolationPlatforms {
				compiled, hasTestMain := 0, false
				for _, f := range files {
					if f.compilesUnder(t, tags, platform.goos, platform.goarch) {
						compiled++
						hasTestMain = hasTestMain || f.testMain
					}
				}
				if compiled > 0 && !hasTestMain {
					missing = append(missing, platform.goos)
				}
			}
			if len(missing) > 0 {
				failures = append(failures, fmt.Sprintf("%s: no TestMain calling %s compiles under tags [%s] on %s", dir, kitMain, strings.Join(tags, ","), strings.Join(missing, ", ")))
			}
		}
	}
	sort.Strings(failures)
	return failures, scanned
}

// TestTmuxIsolation_EveryTestPackageRunsThroughTestmainMain enforces that every test package runs through its kit's Main.
// A package fails unless a TestMain compiles under each tag set and platform its test files compile for,
// and every TestMain in it calls that Main.
//
//lym:guard
//lym:only darn-guards finalize
func TestTmuxIsolation_EveryTestPackageRunsThroughTestmainMain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(allowedNoTmuxMain)
	failures, scanned := tmuxIsolationFailures(t, scankit.Options{}, allow)
	scankit.RequireFloor(t, scanned, 1, "tmux isolation scan")
	allow.RequireNoStale(t)
	if len(failures) > 0 {
		t.Errorf("`PATTERN-test-isolation` violated:\n%s\nadd a TestMain calling os.Exit of the Main each line names, compiled under every tag set the package's tests compile under", strings.Join(failures, "\n"))
	}
}

func TestTmuxIsolation_FixtureTrees(t *testing.T) {
	tiergate.Require(t, 0)
	const withMain = "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/testmain\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(testmain.Main(m)) }\n"
	const bareMain = "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n"
	const taggedTest = "//go:build tier1\n\npackage p\n"
	const untaggedTest = "package p\n"
	const aliasedMain = "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\tkit \"github.com/Knatte18/loomyard/internal/testkit/testmain\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(kit.Main(m)) }\n"
	const unrelatedMain = "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"example.com/testmain\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(testmain.Main(m)) }\n"
	const unqualifiedMain = "package testmain\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(Main(m)) }\n"
	const kitTaggedTest = "//go:build tier1\n\npackage testmain\n"
	const moduleMain = "package p_test\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"github.com/Knatte18/lymnet/testkit/testmain\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(testmain.Main(m)) }\n"

	cases := []struct {
		name     string
		files    map[string]string
		wantFail int
	}{
		{"main in every set", map[string]string{"p/main_test.go": withMain, "p/i_test.go": taggedTest}, 0},
		{"missing kit call", map[string]string{"p/main_test.go": bareMain, "p/i_test.go": taggedTest}, 1},
		{"no TestMain at all", map[string]string{"p/a_test.go": untaggedTest, "p/i_test.go": taggedTest}, 6},
		{"tier1-only main", map[string]string{"p/main_test.go": "//go:build tier1\n\n" + withMain, "p/a_test.go": untaggedTest}, 4},
		{"untagged package without TestMain", map[string]string{"p/a_test.go": untaggedTest}, 6},
		{"untagged package with the kit's TestMain", map[string]string{"p/a_test.go": untaggedTest, "p/main_test.go": withMain}, 0},
		{"main confined by constraint to another platform", map[string]string{"p/main_test.go": "//go:build windows\n\n" + withMain, "p/i_test.go": "//go:build tier1 && linux\n\npackage p\n"}, 2},
		{"main confined by file name to another platform", map[string]string{"p/main_windows_test.go": withMain, "p/i_test.go": "//go:build tier1 && linux\n\npackage p\n"}, 2},
		{"main confined by file name to another architecture", map[string]string{"p/main_arm64_test.go": withMain, "p/a_test.go": untaggedTest}, 6},
		{"main confined by file name to another architecture of its platform", map[string]string{"p/main_windows_arm64_test.go": withMain, "p/a_windows_test.go": untaggedTest}, 6},
		{"main in a file named for a platform with no prefix", map[string]string{"p/linux_test.go": withMain, "p/a_test.go": untaggedTest}, 0},
		{"main on every platform its tests compile on", map[string]string{"p/main_linux_test.go": withMain, "p/i_linux_test.go": taggedTest}, 0},
		{"aliased kit import", map[string]string{"p/main_test.go": aliasedMain, "p/i_test.go": taggedTest}, 0},
		{"another package imported as testmain", map[string]string{"p/main_test.go": unrelatedMain, "p/i_test.go": taggedTest}, 1},
		{"kit's own unqualified call", map[string]string{"internal/testkit/testmain/main_test.go": unqualifiedMain, "internal/testkit/testmain/i_test.go": kitTaggedTest}, 0},
		{"unqualified call outside the kit", map[string]string{"p/main_test.go": unqualifiedMain, "p/i_test.go": kitTaggedTest}, 1},
		{"tier2-only tag with the paired mains", map[string]string{"p/main_test.go": "//go:build !tier1\n\n" + withMain, "p/main_tier1_test.go": "//go:build tier1\n\n" + withMain, "p/t_test.go": "//go:build tier2\n\npackage p\n"}, 0},
		{"tier0 and tier2 files without a TestMain", map[string]string{"p/a_test.go": "//go:build tier0\n\npackage p\n", "p/t_test.go": "//go:build tier2\n\npackage p\n"}, 3},
		{"tier0 and tier2 files with a main confined to them", map[string]string{"p/main_test.go": "//go:build tier0 || tier2\n\n" + withMain, "p/a_test.go": "//go:build tier0\n\npackage p\n", "p/t_test.go": "//go:build tier2\n\npackage p\n"}, 0},
		{"module package with the module's main", map[string]string{"lymnet/p/a_test.go": untaggedTest, "lymnet/p/main_test.go": moduleMain}, 0},
		{"module package with a bare TestMain", map[string]string{"lymnet/p/main_test.go": bareMain}, 1},
		{"the module's main outside the module", map[string]string{"p/main_test.go": moduleMain}, 1},
		{"tier2-only tag without the !tier1 main", map[string]string{"p/main_tier1_test.go": "//go:build tier1\n\n" + withMain, "p/t_test.go": "//go:build tier2\n\npackage p\n"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			filekit.WriteTree(t, base, tc.files)
			failures, _ := tmuxIsolationFailures(t, scankit.Options{Base: base}, scankit.NewAllowlist(nil))
			if len(failures) != tc.wantFail {
				t.Fatalf("failures = %v; want %d failure(s)", failures, tc.wantFail)
			}
		})
	}
}
