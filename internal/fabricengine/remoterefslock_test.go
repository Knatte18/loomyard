// remoterefslock_test.go enforces `PATTERN-gitrepo-client-boundary` for internal/fabricengine.
// A fetch there that writes remote-tracking refs goes through gitrepo, which takes the remote-refs lock.
// The scan finds every git argument list holding "fetch" and lacking "--refmap=", which writes no tracking ref.
// It also finds every reference to gitrepo's fetch that takes no remote-refs lock, called or taken as a value.
// It fails on each one outside the allowlist.

package fabricengine_test

import (
	"go/ast"
	"go/token"
	"strconv"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// remoteRefsLockFetchAllowlist lists the files whose unlocked fetch is deliberate.
// An entry is an internal/fabricengine file, or "<file>:<function>" for one function.
var remoteRefsLockFetchAllowlist = []scankit.Entry{
	{Key: "internal/fabricengine/clone.go:tagsOriginLacksByTree", Why: "passes --refmap=, so the fetch writes FETCH_HEAD alone"},
	{Key: "internal/fabricengine/originreconcile.go:fetchMovedHeads", Why: "runs inside the reconcile's moved-heads read, under the remote-refs locks its phase lock holds"},
	{Key: "internal/fabricengine/recordsprobe.go:fetchWeftBranchTip", Why: "fetches into a throwaway probe clone that only its own call writes"},
	{Key: "internal/fabricengine/remoteleftover.go:probeWeftLeftover", Why: "passes --refmap=, so the fetch writes FETCH_HEAD alone"},
	{Key: "internal/fabricengine/remoteleftover.go:probeLiveLocalWeft", Why: "passes --refmap=, so the fetch writes FETCH_HEAD alone"},
}

// unlockedFetchMethod is the name of gitrepo's fetch that takes no remote-refs lock.
const unlockedFetchMethod = "FetchUnderHeldRemoteRefs"

// remoteRefsLockMinScannedFiles is the vacuous-scan floor for the walk of internal/fabricengine.
const remoteRefsLockMinScannedFiles = 20

// TestRemoteRefsLock_FabricengineFetchesWritingTrackingRefsGoThroughGitrepo fails on each violating fetch.
// Two things violate it outside the allowlist.
// One is an argument list holding "fetch" without "--refmap=".
// The other is a reference to the unlocked fetch.
// The scan covers the non-test source of internal/fabricengine.
// A narrowed gate runs it only when a file of internal/fabricengine or scankit changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/fabricengine/*.go internal/testkit/scankit/*.go
func TestRemoteRefsLock_FabricengineFetchesWritingTrackingRefsGoThroughGitrepo(t *testing.T) {
	tiergate.Require(t, 0)
	allowlist := scankit.NewAllowlist(remoteRefsLockFetchAllowlist)

	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/fabricengine"}, Shallow: true}, func(f *scankit.File) {
		file := f.AST(t, 0)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				violation := ""
				switch n := node.(type) {
				case *ast.CompositeLit:
					if holdsFetchArgument(n) && !holdsString(n, "--refmap=") {
						violation = "runs a git fetch that writes tracking refs outside gitrepo"
					}
				case *ast.SelectorExpr:
					if n.Sel.Name == unlockedFetchMethod {
						violation = "uses " + unlockedFetchMethod + ", which takes no remote-refs lock"
					}
				}
				if violation == "" {
					return true
				}
				if !allowlist.Allowed(f.Rel) && !allowlist.Allowed(f.Rel+":"+fn.Name.Name) {
					position := f.FileSet().Position(node.Pos())
					t.Errorf("`PATTERN-gitrepo-client-boundary` violated: %s:%d %s; use gitrepo's FetchWithArgs, which takes the remote-refs lock", f.Rel, position.Line, violation)
				}
				return true
			})
		}
	})

	scankit.RequireFloor(t, scanned, remoteRefsLockMinScannedFiles, "remote-refs lock fetch guard")
	allowlist.RequireNoStale(t)
}

// holdsFetchArgument reports whether literal is a []string with the string "fetch" among its elements.
func holdsFetchArgument(literal *ast.CompositeLit) bool {
	array, ok := literal.Type.(*ast.ArrayType)
	if !ok {
		return false
	}
	if element, ok := array.Elt.(*ast.Ident); !ok || element.Name != "string" {
		return false
	}
	return holdsString(literal, "fetch")
}

// holdsString reports whether any element of literal is the string value want.
func holdsString(literal *ast.CompositeLit, want string) bool {
	for _, element := range literal.Elts {
		if stringValue(element) == want {
			return true
		}
	}
	return false
}

// stringValue returns the value of a string literal expression, or "" for any other expression.
func stringValue(expr ast.Expr) string {
	basic, ok := expr.(*ast.BasicLit)
	if !ok || basic.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(basic.Value)
	if err != nil {
		return ""
	}
	return value
}
