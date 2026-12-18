// baretemp_test.go enforces the Lym Temp Root Invariant:
// no Go file outside the temp owners creates a temp file or directory directly in the bare system temp directory.
// A creation goes through lymtemp.MkdirTemp or lymtemp.CreateTemp, or tempdir.Make in the network module,
// so it lands in the process run directory and is removed with it.
// The allowlist admits each exception with its reason.
// Failures cite `PATTERN-lym-files`.

package main

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedBareTemp is the Lym Temp Root Invariant allowlist, keyed `<file>:<call>`, for example `internal/x/y.go:os.MkdirTemp`.
// An entry admits one creation call in one file,
// and its reason names the obstacle to creating it through lymtemp.
// An admitted site removes what it creates on normal exit, unless its reason says what else does.
var allowedBareTemp = []scankit.Entry{
	{
		Key: "internal/tenting/tenting.go:os.CreateTemp",
		Why: "the stand-in login file of a start made inside a tent: the agent policy grants lym's temp root, " +
			"and tenter refuses a login file a grant reaches. The file goes with the session's private /tmp",
	},
}

// lymtempDir is the temp package's own directory, whose files create the run directories and so call the bare forms.
const lymtempDir = "internal/lymtemp/"

// moduleTempDir is the network module's temp owner, whose files call the bare forms for the same reason.
const moduleTempDir = scankit.NetworkModuleDir + "/internal/tempdir/"

// osImportName returns the name the file binds the "os" import to, or "" when it does not import os under a usable name.
func osImportName(file *ast.File) string {
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) != "os" {
			continue
		}
		if imp.Name == nil {
			return "os"
		}
		if imp.Name.Name == "_" || imp.Name.Name == "." {
			return ""
		}
		return imp.Name.Name
	}
	return ""
}

// isBareTempDirArg reports whether the expression is the empty string literal or a call of osName.TempDir().
func isBareTempDirArg(expr ast.Expr, osName string) bool {
	switch arg := expr.(type) {
	case *ast.BasicLit:
		return arg.Value == `""` || arg.Value == "``"
	case *ast.CallExpr:
		sel, ok := arg.Fun.(*ast.SelectorExpr)
		if !ok || len(arg.Args) != 0 || sel.Sel.Name != "TempDir" {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		return ok && pkg.Name == osName
	}
	return false
}

// bareTempFailures walks the Go files under opts and returns the failure lines and the number of files scanned.
// A failure is an osName.MkdirTemp or osName.CreateTemp call that the allowlist does not admit:
// its directory argument is the bare system temp directory.
func bareTempFailures(t *testing.T, opts scankit.Options, allow *scankit.Allowlist) (failures []string, scanned int) {
	t.Helper()
	opts.Filter = scankit.All
	scanned = scankit.Walk(t, opts, func(f *scankit.File) {
		rel := filepath.ToSlash(f.Rel)
		if strings.HasPrefix(rel, lymtempDir) || strings.HasPrefix(rel, moduleTempDir) {
			return
		}
		fix := "lymtemp.MkdirTemp or lymtemp.CreateTemp"
		if underNetworkModule(rel) {
			fix = "tempdir.Make"
		}
		file := f.AST(t, scankit.SharedMode)
		osName := osImportName(file)
		if osName == "" {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "MkdirTemp" && sel.Sel.Name != "CreateTemp") {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != osName || !isBareTempDirArg(call.Args[0], osName) {
				return true
			}
			name := "os." + sel.Sel.Name
			if allow.Allowed(rel + ":" + name) {
				return true
			}
			failures = append(failures, fmt.Sprintf("%s:%d: %s with the bare system temp directory; create it through %s", rel, f.FileSet().Position(call.Pos()).Line, name, fix))
			return true
		})
	})
	sort.Strings(failures)
	return failures, scanned
}

// TestBareTemp_NoCreationInTheBareSystemTempDirectory fails on every bare temp creation outside the temp owners.
// A creation is bare when its directory is "" or os.TempDir(); the allowlist admits the exceptions.
//
//lym:guard
//lym:only darn-guards finalize
func TestBareTemp_NoCreationInTheBareSystemTempDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(allowedBareTemp)
	failures, scanned := bareTempFailures(t, scankit.Options{}, allow)
	scankit.RequireFloor(t, scanned, 1, "bare temp scan")
	allow.RequireNoStale(t)
	if len(failures) > 0 {
		t.Errorf("`PATTERN-lym-files` violated:\n%s", strings.Join(failures, "\n"))
	}
}

func TestBareTemp_FixtureTrees(t *testing.T) {
	tiergate.Require(t, 0)
	const header = "package p\n\nimport \"os\"\n\n"
	cases := []struct {
		name     string
		files    map[string]string
		wantFail int
	}{
		{"MkdirTemp with an empty dir", map[string]string{"p/a.go": header + "func f() { os.MkdirTemp(\"\", \"x\") }\n"}, 1},
		{"MkdirTemp with a raw empty dir", map[string]string{"p/a.go": header + "func f() { os.MkdirTemp(``, \"x\") }\n"}, 1},
		{"CreateTemp with an empty dir", map[string]string{"p/a.go": header + "func f() { os.CreateTemp(\"\", \"x\") }\n"}, 1},
		{"MkdirTemp with os.TempDir", map[string]string{"p/a.go": header + "func f() { os.MkdirTemp(os.TempDir(), \"x\") }\n"}, 1},
		{"CreateTemp with os.TempDir", map[string]string{"p/a.go": header + "func f() { os.CreateTemp(os.TempDir(), \"x\") }\n"}, 1},
		{"aliased os import", map[string]string{"p/a.go": "package p\n\nimport sys \"os\"\n\nfunc f() { sys.MkdirTemp(\"\", \"x\") }\n"}, 1},
		{"test file is scanned", map[string]string{"p/a_test.go": header + "func f() { os.MkdirTemp(\"\", \"x\") }\n"}, 1},
		{"mention in a comment", map[string]string{"p/a.go": header + "// os.MkdirTemp(\"\", \"x\") is bare.\nfunc f() { _ = os.Args }\n"}, 0},
		{"mention in a string", map[string]string{"p/a.go": header + "var s = `os.MkdirTemp(\"\", \"x\")`\n"}, 0},
		{"t.TempDir", map[string]string{"p/a_test.go": "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestX(t *testing.T) { os.MkdirTemp(t.TempDir(), \"x\") }\n"}, 0},
		{"named dir", map[string]string{"p/a.go": header + "func f(dir string) { os.MkdirTemp(dir, \"x\"); os.CreateTemp(os.Getenv(\"D\"), \"x\") }\n"}, 0},
		{"bare call inside lymtemp", map[string]string{"internal/lymtemp/a.go": header + "func f() { os.MkdirTemp(\"\", \"x\") }\n"}, 0},
		{"bare call inside the module's temp owner", map[string]string{"lymnet/internal/tempdir/a.go": header + "func f() { os.MkdirTemp(\"\", \"x\") }\n"}, 0},
		{"bare call elsewhere in the module", map[string]string{"lymnet/p/a.go": header + "func f() { os.MkdirTemp(\"\", \"x\") }\n"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			for rel, body := range tc.files {
				path := filepath.Join(base, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			failures, _ := bareTempFailures(t, scankit.Options{Base: base}, scankit.NewAllowlist(nil))
			if len(failures) != tc.wantFail {
				t.Fatalf("failures = %v; want %d", failures, tc.wantFail)
			}
		})
	}
}
