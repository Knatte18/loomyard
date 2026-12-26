// leaf_enforcement_test.go enforces the Buildinfo Leaf Invariant:
// production code in internal/buildinfo imports nothing at all, not even the standard library.

package buildinfo

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeafInvariant_ImportsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/buildinfo"}}, func(f *scankit.File) {
		for _, spec := range f.AST(t, scankit.SharedMode).Imports {
			t.Errorf("%s imports %s; internal/buildinfo imports nothing, not even the standard library", f.Rel, spec.Path.Value)
		}
	})
	scankit.RequireFloor(t, scanned, 1, "import scan of internal/buildinfo")
}
