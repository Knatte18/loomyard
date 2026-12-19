// gostatements.go refuses go statements in a package's production files.

package scankit

import (
	"go/ast"
	"testing"
)

// RequireNoGoStatements fails t for each go statement in the production files directly inside dir.
// dir and the keys of exempt are slash paths relative to the module root.
// A file exempt names may hold them, and an entry that matches no go statement fails as stale.
// Each failure ends with advice.
func RequireNoGoStatements(t testing.TB, dir string, exempt []Entry, advice string) {
	t.Helper()
	allowed := NewAllowlist(exempt)
	scanned := Walk(t, Options{Roots: []string{dir}, Shallow: true}, func(f *File) {
		ast.Inspect(f.AST(t, SharedMode), func(node ast.Node) bool {
			statement, ok := node.(*ast.GoStmt)
			if ok && !allowed.Allowed(f.Rel) {
				t.Errorf("%s:%d: go statement; %s", f.Rel, f.FileSet().Position(statement.Pos()).Line, advice)
			}
			return true
		})
	})
	RequireFloor(t, scanned, 1, dir+" go-statement scan")
	allowed.RequireNoStale(t)
}
