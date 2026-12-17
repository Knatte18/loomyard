// removestrand_test.go enforces `PATTERN-shuttle-provider-seam`:
// a strand is removed from Go only inside the packages that own the removal.
// The scan matches the selector, so a method value handed to a wrapper is caught as well as a call.

package main

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// removeStrandAllowlist names the package directories permitted to select RemoveStrand, each with its reason.
// `internal/reedengine` and `internal/testkit/shuttlefake` declare RemoveStrand and select it nowhere.
// So they carry no entry: a stale entry fails the scan.
var removeStrandAllowlist = []scankit.Entry{
	{Key: "internal/reedcli/", Why: "reed's own remove verb"},
	{Key: "internal/shuttleengine/", Why: "the stop verb settles the run's record before it removes the strand"},
	{Key: "internal/loomcli/", Why: "removes the loom driver's strand, which no attach probe or Wait reads"},
	{Key: "internal/orchcli/", Why: "removes the orch strand, which no attach probe or Wait reads"},
	{Key: "internal/strandbroker/", Why: "the broker's end removes a strand the stop verb left listed, after that stop settled the run's record"},
}

// removeStrandSelectors returns "file:line" for every selector that selects RemoveStrand:
// non-test Go files under base's source roots, minus the files the allowlist permits.
func removeStrandSelectors(t *testing.T, base string, allow *scankit.Allowlist) []string {
	t.Helper()
	var found []string
	scankit.Walk(t, scankit.Options{Base: base, Roots: scankit.SourceRoots()}, func(f *scankit.File) {
		tree := f.AST(t, scankit.SharedMode)
		ast.Inspect(tree, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "RemoveStrand" {
				return true
			}
			if !allow.Allowed(f.Rel) {
				found = append(found, fmt.Sprintf("%s:%d", f.Rel, f.FileSet().Position(sel.Sel.Pos()).Line))
			}
			return true
		})
	})
	return found
}

// TestShuttleStop_RemoveStrandOnlyInAllowedPackages fails when a package outside removeStrandAllowlist selects RemoveStrand.
// The scan sees the selector, not whose strand it removes.
//
//lym:guard
//lym:only darn-guards finalize
func TestShuttleStop_RemoveStrandOnlyInAllowedPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("fixture tree", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		for rel, src := range map[string]string{
			"internal/rogue/call.go":  "package rogue\n\nfunc stop(r interface{ RemoveStrand() }) { r.RemoveStrand() }\n",
			"internal/rogue/value.go": "package rogue\n\nfunc wrap(r interface{ RemoveStrand() }) { run(r.RemoveStrand) }\n\nfunc run(func()) {}\n",
			"internal/orchcli/ok.go":  "package orchcli\n\nfunc stop(r interface{ RemoveStrand() }) { r.RemoveStrand() }\n",
		} {
			path := filepath.Join(base, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// Every scan root must exist, and the planted files make only internal.
		for _, root := range scankit.SourceRoots() {
			if err := os.MkdirAll(filepath.Join(base, root), 0o755); err != nil {
				t.Fatal(err)
			}
		}

		got := removeStrandSelectors(t, base, scankit.NewAllowlist(removeStrandAllowlist))
		want := []string{"internal/rogue/call.go:3", "internal/rogue/value.go:3"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("selectors = %v; want %v", got, want)
		}
	})

	t.Run("module tree", func(t *testing.T) {
		t.Parallel()
		allow := scankit.NewAllowlist(removeStrandAllowlist)
		found := removeStrandSelectors(t, scankit.Root(t), allow)
		allow.RequireNoStale(t)
		if len(found) > 0 {
			t.Errorf("`PATTERN-shuttle-provider-seam` violated: RemoveStrand is selected outside the allowlist; stop the strand through shuttle's stop verb:\n%s", strings.Join(found, "\n"))
		}
	})
}
