package testmain_test

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/testkit/testmain"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestMain(m *testing.M) {
	if os.Getenv(leftoverRoleEnv) != "" {
		os.Exit(runLeftoverRole())
	}
	// Stand-ins for the operator's paths, which the entry point must replace.
	for _, name := range []string{"LYM_STATE_HOME", "XDG_STATE_HOME", "GIT_CONFIG_GLOBAL"} {
		if err := os.Setenv(name, filepath.Join(string(filepath.Separator), "operator", name)); err != nil {
			panic(err)
		}
	}
	os.Exit(testmain.Main(m))
}

func TestAPositionalArgumentRunsNoTest(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	var stderr bytes.Buffer
	ran := false
	code := testmain.Run(&stderr, []string{"reed", "watchdog"}, time.Millisecond, func() int {
		ran = true
		return 0
	})
	if code != 2 || ran {
		t.Errorf("Run = %d, ran the tests = %v; want 2, false", code, ran)
	}
	if want := `["reed" "watchdog"]`; !strings.Contains(stderr.String(), want) {
		t.Errorf("Run wrote %q; want it to name %s", stderr.String(), want)
	}
}

func TestTheRunIsCutOffFromTheOperatorsFiles(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dir := os.Getenv("TMPDIR")
	if root := filepath.Base(filepath.Dir(dir)); root != "lymnet-"+strconv.Itoa(os.Getuid()) || !strings.HasPrefix(filepath.Base(dir), "r") {
		t.Fatalf("TMPDIR = %q; want a run directory under the user's root", dir)
	}
	got := map[string]string{
		"GIT_CONFIG_GLOBAL": filepath.Dir(os.Getenv("GIT_CONFIG_GLOBAL")),
	}
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "GIT_CEILING_DIRECTORIES"} {
		got[name] = os.Getenv(name)
	}
	for name, value := range got {
		if value != dir {
			t.Errorf("%s places its files in %q; want %q", name, value, dir)
		}
	}
	if value, set := os.LookupEnv("LYM_STATE_HOME"); set {
		t.Errorf("LYM_STATE_HOME = %q; want it unset", value)
	}
	for name, want := range map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0"} {
		if value := os.Getenv(name); value != want {
			t.Errorf("%s = %q; want %q", name, value, want)
		}
	}
}

func TestEveryTestPackageCallsTheTestMain(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("TheModule", func(t *testing.T) {
		t.Parallel()
		failures, err := testPackageFailures(moduleRoot(t))
		if err != nil {
			t.Fatal(err)
		}
		for _, failure := range failures {
			t.Error(failure)
		}
	})

	const withCall = "package p_test\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"github.com/Knatte18/lymnet/testkit/testmain\"\n)\n\n" +
		"func TestMain(m *testing.M) { os.Exit(testmain.Main(m)) }\n"
	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{name: "WithTheCall", files: map[string]string{"p/a_test.go": "package p_test\n", "p/main_test.go": withCall}},
		{name: "WithoutATestMain", files: map[string]string{"p/a_test.go": "package p_test\n"}, want: []string{"p: no TestMain"}},
		{
			name:  "WithABareTestMain",
			files: map[string]string{"p/main_test.go": "package p_test\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n"},
			want:  []string{"p: no TestMain"},
		},
		{
			name: "ImportingTheOuterModule",
			files: map[string]string{
				"p/main_test.go": withCall,
				"p/b_test.go":    "package p_test\n\nimport _ \"github.com/Knatte18/loomyard/internal/testkit/lymbin\"\n",
			},
			want: []string{"p/b_test.go: imports"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, content := range tt.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			failures, err := testPackageFailures(root)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(failures, tt.want, strings.HasPrefix) {
				t.Errorf("testPackageFailures = %q; want failures starting %q", failures, tt.want)
			}
		})
	}
}

// moduleRoot returns the nearest directory above the working directory that holds a go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil {
			return dir
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(dir) == dir {
			t.Fatalf("find the module root: %v", err)
		}
		dir = filepath.Dir(dir)
	}
}

// testPackageFailures returns the sorted failures of the test packages under root.
// A test package that declares no TestMain calling testmain.Main is one failure.
// A test file that imports the outer module is another, since the code that builds its binary or starts tmux lives there.
// A `testdata` directory is left out.
func testPackageFailures(root string) ([]string, error) {
	const outerModule = "github.com/Knatte18/loomyard"
	var failures []string
	callsMain := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "testdata" {
			return fs.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if imported == outerModule || strings.HasPrefix(imported, outerModule+"/") {
				failures = append(failures, relative+": imports "+imported+"; a test of this module uses the module's own kits")
			}
		}
		dir := filepath.ToSlash(filepath.Dir(relative))
		callsMain[dir] = callsMain[dir] || declaresTestMainCallingMain(file)
		return nil
	})
	for dir, calls := range callsMain {
		if !calls {
			failures = append(failures, dir+": no TestMain calls testmain.Main; add a testmain_test.go that does")
		}
	}
	slices.Sort(failures)
	return failures, err
}

// declaresTestMainCallingMain reports whether file declares a TestMain whose body calls testmain.Main.
func declaresTestMainCallingMain(file *ast.File) bool {
	calls := false
	for _, decl := range file.Decls {
		function, ok := decl.(*ast.FuncDecl)
		if !ok || function.Recv != nil || function.Name.Name != "TestMain" {
			continue
		}
		ast.Inspect(function, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "Main" {
					qualifier, ok := selector.X.(*ast.Ident)
					calls = calls || ok && qualifier.Name == "testmain"
				}
			}
			return true
		})
	}
	return calls
}
