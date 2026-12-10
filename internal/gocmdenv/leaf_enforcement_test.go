// leaf_enforcement_test.go enforces internal/gocmdenv's import cap from PATTERN-leaf-packages:
// production code in internal/gocmdenv imports the standard library alone.

package gocmdenv_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeafInvariant_StandardLibraryOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/gocmdenv")
}
