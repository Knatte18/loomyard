// agentfolderwrite_test.go keeps lym's own files out of the folders agents write in, which internal/agentdirs names.
// A policy that confines an agent leaves its folder open, so a file of lym's there could be changed by that agent.
// The scan follows a path by name from an agentdirs folder to a call that writes a file.
// On the way it goes through functions that return the path, fields and local names that hold it, and parameters.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// agentFolderFuncs are the functions of internal/agentdirs that return an agent's folder.
var agentFolderFuncs = []string{
	"Hooks", "Markers", "Verdict", "Review", "DriftExpectation", "DriftJudgement", "RaddleProposal", "WeaverReports",
	"Plan", "Parts", "Discussion", "Project", "Landing", "Friction", "DescribeReview",
	"FixReview", "MergeFixer", "AheadAlign", "ConflictResolution", "AheadCheck", "FixerReply", "Handoffs",
}

// fileWriters maps each function that writes a file to the index of its path argument.
var fileWriters = map[string]int{
	"os.WriteFile": 0, "os.Create": 0, "os.OpenFile": 0, "os.Rename": 1, "os.Link": 1,
	"fsx.AtomicWriteBytes": 0, "fsx.AtomicWriteInExistingDir": 0, "fsx.AtomicWrite": 0,
	"state.WriteJSON": 0, "state.WriteFile": 0,
}

// agentFolderWriteAllowlist maps each function that may write in an agent's folder to the reason it may.
// A key is the file and the function.
var agentFolderWriteAllowlist = []scankit.Entry{
	{Key: "internal/shedadapters/bouncer.go ensureFocus", Why: "stands in for the focus file that the ended judge or seed left out or malformed"},
	{Key: "internal/shedadapters/bouncerverify.go writeLedger", Why: "corrects the ledger of the ended judge by the verifier's rulings"},
	{Key: "internal/driftengine/amend.go restoreFailed", Why: "puts back the sealed expectation, on the operator's word, after the agent ended"},
	{Key: "internal/shuttleengine/claudeengine/batchingnudge.go seedBatchingNudgeState", Why: "seeds the batching record, which the goal places in the hook folder, before the session starts"},
	{Key: "internal/shuttleengine/codexengine/batchingnudge.go seedBatchingNudgeState", Why: "seeds the batching record, which the goal places in the hook folder, before the session starts"},
	{Key: "internal/loomshed/partcheck.go JoinParts", Why: "joins the parts' plans into the plan the planning agent would else write, after checking each part again"},
	{Key: "internal/planparser/overlay.go RewriteRefs", Why: "corrects the references of a plan after its agent ended, and the plan is parsed again before use"},
	{Key: "internal/weaverengine/reset.go restorePlanFiles", Why: "puts back the plan of a commit, on the operator's word, after the agent ended"},
	{Key: "internal/shuttleparity/seats.go buildPartsPlan", Why: "writes a stand-in parts file into a stand-in worktree that no agent runs in"},
	{Key: "internal/shuttleengine/forktarget.go MarkForkStart", Why: "the session's own hook writes the marks, confined as the session is"},
	{Key: "internal/shuttleengine/forktarget.go markForkEnd", Why: "the session's own wait on its forks writes the marks, confined as the session is"},
}

// agentFolderScan holds what a scan of the source knows of the paths that lie in an agent's folder.
// Every key names a function or field as `<package>.<name>`.
type agentFolderScan struct {
	returns map[string]bool
	fields  map[string]bool
	writers map[string]int
	found   map[string]string
	changed bool
}

// newAgentFolderScan returns a scan that knows the folder functions and the file writers alone.
func newAgentFolderScan() *agentFolderScan {
	scan := &agentFolderScan{returns: map[string]bool{}, fields: map[string]bool{}, writers: maps.Clone(fileWriters), found: map[string]string{}}
	for _, name := range agentFolderFuncs {
		scan.returns["agentdirs."+name] = true
	}
	return scan
}

// agentFolderFile is one parsed source file and its module-relative path.
type agentFolderFile struct {
	rel  string
	fset *token.FileSet
	ast  *ast.File
}

// run follows the paths through files until it learns nothing more.
// It returns each write into an agent's folder, keyed by the file and function that names the path, with its position.
func (s *agentFolderScan) run(files []agentFolderFile) map[string]string {
	for s.changed = true; s.changed; {
		s.changed = false
		for _, file := range files {
			imports := map[string]bool{}
			for _, spec := range file.ast.Imports {
				imports[path.Base(strings.Trim(spec.Path.Value, `"`))] = true
			}
			for _, decl := range file.ast.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					s.function(file, fn, pathScope{pkg: path.Base(path.Dir(file.rel)), imports: imports, locals: map[string]bool{}})
				}
			}
		}
	}
	return s.found
}

// pathScope is what the names in one function stand for:
// its package, the packages its file imports, and the local names that hold a path in an agent's folder.
type pathScope struct {
	pkg     string
	imports map[string]bool
	locals  map[string]bool
}

// qualified returns the function, field or type that expr names as `<package>.<name>`.
// It takes a method or field of a value for one of the scope's own package.
func (p pathScope) qualified(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return p.pkg + "." + expr.Name
	case *ast.SelectorExpr:
		if from, ok := expr.X.(*ast.Ident); ok && p.imports[from.Name] {
			return from.Name + "." + expr.Sel.Name
		}
		return p.pkg + "." + expr.Sel.Name
	}
	return ""
}

// function learns from one function: whether it returns such a path, which fields hold one, and where it writes one.
func (s *agentFolderScan) function(file agentFolderFile, fn *ast.FuncDecl, scope pathScope) {
	params := map[string]int{}
	index := 0
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			params[name.Name] = index
			index++
		}
	}
	// joined maps each local name assigned a path under a parameter to that parameter's index.
	joined := map[string]int{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			s.assignment(scope, node, params, joined)
		case *ast.CompositeLit:
			owner, _, _ := strings.Cut(scope.qualified(node.Type), ".")
			for _, element := range node.Elts {
				if pair, ok := element.(*ast.KeyValueExpr); ok {
					if name, ok := pair.Key.(*ast.Ident); ok && s.inFolder(scope, pair.Value) {
						s.learn(s.fields, owner+"."+name.Name)
					}
				}
			}
		case *ast.ReturnStmt:
			if len(node.Results) > 0 && s.inFolder(scope, node.Results[0]) {
				s.learn(s.returns, scope.pkg+"."+fn.Name.Name)
			}
		case *ast.CallExpr:
			at, writes := s.writers[scope.qualified(node.Fun)]
			if !writes || at >= len(node.Args) {
				return true
			}
			if s.inFolder(scope, node.Args[at]) {
				s.found[file.rel+" "+fn.Name.Name] = file.fset.Position(node.Pos()).String()
			}
			param, ok := joinedParam(scope, params, node.Args[at])
			if name, isName := node.Args[at].(*ast.Ident); isName {
				if param, ok = params[name.Name]; !ok {
					param, ok = joined[name.Name]
				}
			}
			writer := scope.pkg + "." + fn.Name.Name
			if _, known := s.writers[writer]; ok && !known {
				s.writers[writer], s.changed = param, true
			}
		}
		return true
	})
}

// assignment learns which names and fields node gives a path in an agent's folder.
// It also learns which local names node gives a path under one of params.
func (s *agentFolderScan) assignment(scope pathScope, node *ast.AssignStmt, params, joined map[string]int) {
	if len(node.Lhs) != len(node.Rhs) {
		return
	}
	for i, left := range node.Lhs {
		switch left := left.(type) {
		case *ast.Ident:
			if s.inFolder(scope, node.Rhs[i]) {
				scope.locals[left.Name] = true
			}
			if at, ok := joinedParam(scope, params, node.Rhs[i]); ok {
				joined[left.Name] = at
			}
		case *ast.SelectorExpr:
			if s.inFolder(scope, node.Rhs[i]) {
				s.learn(s.fields, scope.qualified(left))
			}
		}
	}
}

// joinedParam returns the index of the parameter that expr joins a name onto, when it does.
func joinedParam(scope pathScope, params map[string]int, expr ast.Expr) (int, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || scope.qualified(call.Fun) != "filepath.Join" || len(call.Args) == 0 {
		return 0, false
	}
	name, ok := call.Args[0].(*ast.Ident)
	if !ok {
		return 0, false
	}
	at, ok := params[name.Name]
	return at, ok
}

// learn adds key to known.
func (s *agentFolderScan) learn(known map[string]bool, key string) {
	if !known[key] {
		known[key], s.changed = true, true
	}
}

// inFolder reports whether expr is a path in an agent's folder.
func (s *agentFolderScan) inFolder(scope pathScope, expr ast.Expr) bool {
	switch expr := expr.(type) {
	case *ast.Ident:
		return scope.locals[expr.Name]
	case *ast.SelectorExpr:
		return s.fields[scope.qualified(expr)]
	case *ast.CallExpr:
		name := scope.qualified(expr.Fun)
		if s.returns[name] {
			return true
		}
		// The directory of a folder itself is lym's, so only the directory of a path under one is in it.
		if name == "filepath.Dir" && len(expr.Args) > 0 {
			if inner, ok := expr.Args[0].(*ast.CallExpr); ok && slices.Contains(agentFolderFuncs, strings.TrimPrefix(scope.qualified(inner.Fun), "agentdirs.")) {
				return false
			}
		}
		return (name == "filepath.Join" || name == "filepath.Dir") && len(expr.Args) > 0 && s.inFolder(scope, expr.Args[0])
	}
	return false
}

// TestAgentFolders_HoldNoFileOfLyms names each production function that writes a file into an agent's folder.
//
//lym:guard
//lym:only darn-guards finalize
func TestAgentFolders_HoldNoFileOfLyms(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("detector", func(t *testing.T) {
		t.Parallel()
		const paths = "func verdictPath(dir string) string { return filepath.Join(agentdirs.Verdict(dir), \"verdict.yaml\") }\n" +
			"func put(path string, data []byte) error { return os.WriteFile(path, data, 0o644) }\n"
		tests := []struct {
			name string
			src  string
			want []string
		}{
			{"a new file beside the verdict", "func mark(dir string) error { return os.WriteFile(filepath.Join(agentdirs.Verdict(dir), \"applied\"), nil, 0o644) }", []string{"internal/p/p.go mark"}},
			{"through a path function and a writing helper", "func mark(dir string) error { to := verdictPath(dir); return put(to, nil) }", []string{"internal/p/p.go mark"}},
			{"through a field", "func mark(dir string) error { p := paths{Verdict: verdictPath(dir)}; return put(p.Verdict, nil) }", []string{"internal/p/p.go mark"}},
			{"through the directory of a file in the folder", "func mark(dir string) error { return put(filepath.Join(filepath.Dir(verdictPath(dir)), \"applied\"), nil) }", []string{"internal/p/p.go mark"}},
			{"through an assigned field", "func mark(dir string) error { var p paths; p.Verdict = verdictPath(dir); return put(p.Verdict, nil) }", []string{"internal/p/p.go mark"}},
			{"through a helper that joins a name", "func applied(dir string) error { to := filepath.Join(dir, \"applied\"); return put(to, nil) }\nfunc mark(dir string) error { return applied(agentdirs.Verdict(dir)) }", []string{"internal/p/p.go mark"}},
			{"beside the folder", "func mark(dir string) error { return put(filepath.Join(dir, \"applied\"), nil) }", nil},
			{"beside the folder through its directory", "func mark(dir string) error { return put(filepath.Join(filepath.Dir(agentdirs.Verdict(dir)), \"applied\"), nil) }", nil},
			{"a read", "func read(dir string) ([]byte, error) { return os.ReadFile(verdictPath(dir)) }", nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, "p.go", "package p\n\nimport (\n\t\"internal/agentdirs\"\n\t\"os\"\n\t\"path/filepath\"\n)\n\n"+paths+tt.src+"\n", scankit.SharedMode)
				if err != nil {
					t.Fatal(err)
				}
				found := newAgentFolderScan().run([]agentFolderFile{{rel: "internal/p/p.go", fset: fset, ast: file}})
				if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, tt.want) {
					t.Errorf("found = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("production files write in no agent's folder", func(t *testing.T) {
		t.Parallel()
		allow := scankit.NewAllowlist(agentFolderWriteAllowlist)
		var files []agentFolderFile
		scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
			if strings.HasPrefix(f.Rel, "internal/") && !strings.HasPrefix(f.Rel, "internal/agentdirs/") {
				files = append(files, agentFolderFile{rel: f.Rel, fset: f.FileSet(), ast: f.AST(t, scankit.SharedMode)})
			}
		})
		scankit.RequireFloor(t, scanned, tolerantRecordsMinScannedFiles, "agent-folder guard")

		found := newAgentFolderScan().run(files)
		var failures []string
		for _, key := range slices.Sorted(maps.Keys(found)) {
			if !allow.Allowed(key) {
				failures = append(failures, fmt.Sprintf("%s (%s)", key, found[key]))
			}
		}
		allow.RequireNoStale(t)
		if len(failures) > 0 {
			t.Errorf("lym writes a file of its own in a folder an agent may write in; way forward: keep the file beside the folder, "+
				"or, for a file of the agent's that lym replaces after that agent ended, add an agentFolderWriteAllowlist entry with the reason:\n%s",
				strings.Join(failures, "\n"))
		}
	})
}
