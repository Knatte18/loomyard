// networkowner_test.go holds each base concern of the network module to its one owner package:
// JSON records, locks, temp directories, file watches, process starts and git.
// The scan sees the static shape in one file.
// JSON encoded in one file and written by another therefore passes, as does a program name held in a variable.
// So does a file that takes spawn.Command's unstarted command and runs it itself, unlogged.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The owner directory of each concern of the module.
const (
	networkRecordsOwner = scankit.NetworkModuleDir + "/internal/records"
	networkLockOwner    = scankit.NetworkModuleDir + "/internal/filelock"
	networkTempOwner    = scankit.NetworkModuleDir + "/internal/tempdir"
	networkWatchOwner   = scankit.NetworkModuleDir + "/internal/watch"
	networkSpawnOwner   = scankit.NetworkModuleDir + "/spawn"
	networkGitOwner     = scankit.NetworkModuleDir + "/internal/gitstore"
)

// networkJSONFinding words the JSON records break, the one break an allowlist entry admits.
const networkJSONFinding = "encodes JSON and writes a file itself"

// networkOwnedCalls maps each call, as `<import path>.<function>`, to the directory that alone may make it.
var networkOwnedCalls = map[string]string{
	"syscall.Flock":          networkLockOwner,
	"os.MkdirTemp":           networkTempOwner,
	"os/exec.Command":        networkSpawnOwner,
	"os/exec.CommandContext": networkSpawnOwner,
	"os.StartProcess":        networkSpawnOwner,
	"syscall.ForkExec":       networkSpawnOwner,
}

// allowedNetworkEncoders admits the files outside the records owner that encode JSON and write a file.
var allowedNetworkEncoders = []scankit.Entry{
	{Key: scankit.NetworkModuleDir + "/peerengine/policy.go", Why: "the policy is derived whole from the peer record at every change and holds no key of its own to keep"},
	{Key: scankit.NetworkModuleDir + "/peerengine/offer.go", Why: "it encodes what a machine says of itself and writes key files, never a record"},
	{Key: scankit.NetworkModuleDir + "/farmlisten/repin.go", Why: "it encodes onto a socket and writes an unrelated file"},
	{Key: scankit.NetworkModuleDir + "/farmserve/entry.go", Why: "it encodes onto a pipe and writes an unrelated file"},
	{Key: scankit.NetworkModuleDir + "/farmserve/runsession.go", Why: "it encodes onto a socket and writes an unrelated file"},
	{Key: scankit.NetworkModuleDir + "/farmserve/peerruns.go", Why: "the status record is derived whole at every change and holds no key to keep"},
}

// networkOwnedImport returns the directory that alone may import importPath, or "" when any file may.
func networkOwnedImport(importPath string) string {
	switch {
	case importPath == "github.com/gofrs/flock":
		return networkLockOwner
	case importPath == "github.com/fsnotify/fsnotify":
		return networkWatchOwner
	case strings.HasPrefix(importPath, "github.com/go-git/"):
		return networkGitOwner
	}
	return ""
}

// networkOwnerFindings returns a line per concern that one production file of the module handles outside its owner.
// Each line carries the break's position and the owner to use.
// rel is the file's slash-separated path in the repository and fset the file set holding file's positions.
func networkOwnerFindings(rel string, fset *token.FileSet, file *ast.File) []string {
	var findings []string
	report := func(pos token.Pos, what, owner string) {
		if !strings.HasPrefix(rel, owner+"/") {
			findings = append(findings, fmt.Sprintf("%s:%d: %s; use %s", rel, fset.Position(pos).Line, what, owner))
		}
	}

	imported := map[string]string{}
	for _, spec := range file.Imports {
		importPath := strings.Trim(spec.Path.Value, `"`)
		if owner := networkOwnedImport(importPath); owner != "" {
			report(spec.Pos(), "imports "+importPath, owner)
		}
		name := path.Base(importPath)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imported[name] = importPath
	}

	encoder, writes := token.NoPos, false
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}
		qualifier, isIdent := selector.X.(*ast.Ident)
		if !isIdent {
			return true
		}
		called := imported[qualifier.Name] + "." + selector.Sel.Name
		if owner, owned := networkOwnedCalls[called]; owned {
			report(call.Pos(), "calls "+called, owner)
		}
		switch called {
		case "encoding/json.Marshal", "encoding/json.MarshalIndent", "encoding/json.NewEncoder":
			encoder = call.Pos()
		case "os.WriteFile", "os.Create", "os.CreateTemp", "os.OpenFile", "os.Rename",
			scankit.NetworkModulePath + "/internal/records.WriteFile":
			writes = true
		case scankit.NetworkModulePath + "/spawn.Command":
			if len(call.Args) > 1 && isStringLiteral(call.Args[1], "git") {
				report(call.Pos(), "starts git", networkGitOwner)
			}
		}
		return true
	})
	if encoder.IsValid() && writes {
		report(encoder, networkJSONFinding, networkRecordsOwner)
	}
	return findings
}

// isStringLiteral reports whether expr is a string literal holding value.
func isStringLiteral(expr ast.Expr, value string) bool {
	literal, isLiteral := expr.(*ast.BasicLit)
	if !isLiteral || literal.Kind != token.STRING {
		return false
	}
	unquoted, err := strconv.Unquote(literal.Value)
	return err == nil && unquoted == value
}

// TestNetworkModule_EachConcernHasItsOwner fails each production file of the module that does an owner's work itself.
// It also proves on source text which breaks are found and that each owner passes.
//
//lym:guard
//lym:only darn-guards finalize
func TestNetworkModule_EachConcernHasItsOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Sources", func(t *testing.T) {
		t.Parallel()
		spawnImport := `import "` + scankit.NetworkModulePath + `/spawn"` + "\n"
		recordsImport := `import "` + scankit.NetworkModulePath + `/internal/records"` + "\n"
		tests := []struct {
			name  string
			src   string
			owner string
		}{
			{"JSONWrittenByOs", "import (\n\"encoding/json\"\n\"os\"\n)\nfunc f() { json.Marshal(1); os.WriteFile(\"a\", nil, 0) }", networkRecordsOwner},
			{"JSONWrittenRawByRecords", recordsImport + "import \"encoding/json\"\nfunc f() { json.NewEncoder(nil); records.WriteFile(\"a\", nil, 0) }", networkRecordsOwner},
			{"FlockImport", `import _ "github.com/gofrs/flock"`, networkLockOwner},
			{"SyscallFlock", "import \"syscall\"\nfunc f() { syscall.Flock(1, 2) }", networkLockOwner},
			{"MkdirTemp", "import \"os\"\nfunc f() { os.MkdirTemp(\"d\", \"x\") }", networkTempOwner},
			{"FsnotifyImport", `import _ "github.com/fsnotify/fsnotify"`, networkWatchOwner},
			{"ExecCommand", "import \"os/exec\"\nfunc f() { exec.Command(\"x\") }", networkSpawnOwner},
			{"ExecCommandContextUnderAnAlias", "import run \"os/exec\"\nfunc f() { run.CommandContext(nil, \"x\") }", networkSpawnOwner},
			{"StartProcess", "import \"os\"\nfunc f() { os.StartProcess(\"x\", nil, nil) }", networkSpawnOwner},
			{"ForkExec", "import \"syscall\"\nfunc f() { syscall.ForkExec(\"x\", nil, nil) }", networkSpawnOwner},
			{"SpawnedGit", spawnImport + "func f() { spawn.Command(nil, \"git\") }", networkGitOwner},
			{"GoGitImport", `import _ "github.com/go-git/go-git/v5"`, networkGitOwner},
			{"DecodedJSONAndWrittenTar", "import (\n\"archive/tar\"\n\"encoding/json\"\n\"os\"\n)\nfunc f() { json.Unmarshal(nil, nil); tar.NewWriter(nil); os.Create(\"a\") }", ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, "a.go", "package p\n"+tt.src, scankit.SharedMode)
				if err != nil {
					t.Fatal(err)
				}
				got := networkOwnerFindings(scankit.NetworkModuleDir+"/p/a.go", fset, file)
				if tt.owner == "" {
					if len(got) != 0 {
						t.Errorf("networkOwnerFindings(elsewhere) = %q; want none", got)
					}
					return
				}
				if len(got) != 1 || !strings.HasSuffix(got[0], "; use "+tt.owner) {
					t.Errorf("networkOwnerFindings(elsewhere) = %q; want one finding naming %s", got, tt.owner)
				}
				if got := networkOwnerFindings(tt.owner+"/a.go", fset, file); len(got) != 0 {
					t.Errorf("networkOwnerFindings(owner) = %q; want none", got)
				}
			})
		}
	})

	t.Run("Tree", func(t *testing.T) {
		t.Parallel()
		allowed := scankit.NewAllowlist(allowedNetworkEncoders)
		var failures []string
		scanned := scankit.Walk(t, scankit.Options{Roots: []string{scankit.NetworkModuleDir}}, func(f *scankit.File) {
			file := f.AST(t, scankit.SharedMode)
			findings := networkOwnerFindings(f.Rel, f.FileSet(), file)
			failures = append(failures, slices.DeleteFunc(findings, func(finding string) bool {
				return strings.Contains(finding, networkJSONFinding) && allowed.Allowed(f.Rel)
			})...)
		})
		scankit.RequireFloor(t, scanned, 20, "network module owner guard")
		allowed.RequireNoStale(t)
		if len(failures) > 0 {
			t.Errorf("a concern of the network module is handled outside its owner:\n%s", strings.Join(failures, "\n"))
		}
	})
}
