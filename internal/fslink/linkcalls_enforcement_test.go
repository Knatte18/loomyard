// linkcalls_enforcement_test.go enforces `PATTERN-lym-files`:
// no production Go file outside the link owners calls `os.Symlink` or `os.Link` unless allowlisted.
// A link is created through fslink.CreateDirLink or fslink.CreateFileLink, or links.Create in the network module.
// The scan lives in this package's small test binary, so every task gate can afford to run it.

package fslink_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedLinkCalls is the `PATTERN-lym-files` allowlist, keyed `<file>:<call>`, for example `internal/x/y.go:os.Symlink`.
// An entry admits one link call in one file, and its reason names the obstacle to creating the link through fslink.
var allowedLinkCalls = []scankit.Entry{
	{Key: "docs/research/platform/seccomp-connect-probe/main.go:os.Symlink", Why: "a //go:build ignore research probe that records one measured run links to Unix sockets in its scratch directory to measure a connect through a symlink; it makes no lym link"},
	{Key: "internal/shedadapters/circling.go:os.Link", Why: "publishes a fully written temp file under its final name with a hard link, which refuses a name already taken; fslink makes only symbolic links and junctions, which cannot publish a file whole and exclusively"},
	{Key: "docs/research/platform/seccomp-connect-probe/main.go:os.Symlink", Why: "a study's standalone probe, built only by go run, links to Unix sockets, which fslink's directory links cannot name"},
	{Key: "docs/research/platform/account-dir-trials/", Why: "the account-directory trials are //go:build ignore binaries built only by their run.sh; they link a stand-in account directory's files and a shared directory in their scratch directory to measure a session's and a restricted child's file access, and make no lym link"},
	{Key: "docs/research/platform/landlock-trials/", Why: "the Landlock trials are //go:build ignore binaries built only by their run.sh; they link to Unix sockets and to a stand-in account directory's files in their scratch directory to measure Landlock through a symlink, and make no lym link"},
}

// fslinkDir is the link package's own directory, whose files make the raw link calls.
const fslinkDir = "internal/fslink/"

// moduleLinkDir is the network module's link owner, whose files make the raw link calls too.
const moduleLinkDir = scankit.NetworkModuleDir + "/internal/links/"

// osImportName returns the name file binds the os package to, or "" when it imports os blank, dot or not at all.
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

// linkCallFailures walks the production Go files under opts.
// It returns a failure line for each osName.Symlink or osName.Link call outside the link owners.
// It also returns how many files it scanned.
func linkCallFailures(t *testing.T, opts scankit.Options, allow *scankit.Allowlist) (failures []string, scanned int) {
	t.Helper()
	scanned = scankit.Walk(t, opts, func(f *scankit.File) {
		rel := filepath.ToSlash(f.Rel)
		if strings.HasPrefix(rel, fslinkDir) || strings.HasPrefix(rel, moduleLinkDir) {
			return
		}
		fix := "outside internal/fslink; create the link through fslink.CreateDirLink"
		if strings.HasPrefix(rel, scankit.NetworkModuleDir+"/") {
			fix = "outside " + strings.TrimSuffix(moduleLinkDir, "/") + "; create the link through links.Create"
		}
		file := f.AST(t, parser.SkipObjectResolution)
		for _, imp := range file.Imports {
			if imp.Name != nil && imp.Name.Name == "." && strings.Trim(imp.Path.Value, `"`) == "os" {
				failures = append(failures, fmt.Sprintf("%s:%d: dot import of os hides link calls; import os by name", rel, f.FileSet().Position(imp.Pos()).Line))
			}
		}
		osName := osImportName(file)
		if osName == "" {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Symlink" && sel.Sel.Name != "Link") {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != osName {
				return true
			}
			name := "os." + sel.Sel.Name
			if allow.Allowed(rel + ":" + name) {
				return true
			}
			failures = append(failures, fmt.Sprintf("%s:%d: %s %s", rel, f.FileSet().Position(call.Pos()).Line, name, fix))
			return true
		})
	})
	sort.Strings(failures)
	return failures, scanned
}

// TestFslinkOnly_NoRawLinkCalls fails for every production os.Symlink or os.Link call outside the link owners.
// Calls named in allowedLinkCalls are exempt.
//
//lym:guard
func TestFslinkOnly_NoRawLinkCalls(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(allowedLinkCalls)
	failures, scanned := linkCallFailures(t, scankit.Options{}, allow)
	scankit.RequireFloor(t, scanned, 20, "fslink-only scan")
	allow.RequireNoStale(t)
	if len(failures) > 0 {
		t.Errorf("`PATTERN-lym-files` violated:\n%s", strings.Join(failures, "\n"))
	}
}

func TestFslinkOnly_FixtureTrees(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const header = "package p\n\nimport \"os\"\n\n"
	tests := []struct {
		name     string
		files    map[string]string
		wantFail int
	}{
		{"Symlink", map[string]string{"p/a.go": header + "func f() { os.Symlink(\"t\", \"l\") }\n"}, 1},
		{"Link", map[string]string{"p/a.go": header + "func f() { os.Link(\"t\", \"l\") }\n"}, 1},
		{"aliased os import", map[string]string{"p/a.go": "package p\n\nimport sys \"os\"\n\nfunc f() { sys.Symlink(\"t\", \"l\") }\n"}, 1},
		{"dot import of os", map[string]string{"p/a.go": "package p\n\nimport . \"os\"\n\nfunc f() { Symlink(\"t\", \"l\") }\n"}, 1},
		{"blank import of os", map[string]string{"p/a.go": "package p\n\nimport _ \"os\"\n"}, 0},
		{"call inside fslink", map[string]string{"internal/fslink/a.go": header + "func f() { os.Symlink(\"t\", \"l\") }\n"}, 0},
		{"mention in a comment", map[string]string{"p/a.go": header + "// os.Symlink(\"t\", \"l\") is raw.\nfunc f() { _ = os.Args }\n"}, 0},
		{"call inside the module's link owner", map[string]string{"lymnet/internal/links/a.go": header + "func f() { os.Symlink(\"t\", \"l\") }\n"}, 0},
		{"call elsewhere in the module", map[string]string{"lymnet/p/a.go": header + "func f() { os.Symlink(\"t\", \"l\") }\n"}, 1},
		{"Readlink", map[string]string{"p/a.go": header + "func f() { os.Readlink(\"l\") }\n"}, 0},
		{"test file is not scanned", map[string]string{"p/a_test.go": header + "func f() { os.Symlink(\"t\", \"l\") }\n"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			for rel, body := range tt.files {
				path := filepath.Join(base, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			failures, _ := linkCallFailures(t, scankit.Options{Base: base}, scankit.NewAllowlist(nil))
			if len(failures) != tt.wantFail {
				t.Errorf("linkCallFailures() = %v; want %d failures", failures, tt.wantFail)
			}
		})
	}
}
