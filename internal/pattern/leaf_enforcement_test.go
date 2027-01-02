// leaf_enforcement_test.go enforces the Pattern Leaf Invariant: production code in internal/pattern
// imports ONLY the standard library and the packages allowedImports lists, never a feature package.
// The check is an ALLOWLIST, so a future stray dependency is caught with no list maintenance required.

package pattern

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports are the only non-stdlib import paths production code in this package may use.
var allowedImports = []string{
	"github.com/Knatte18/loomyard/internal/codefence",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	"github.com/Knatte18/loomyard/internal/stencil",
}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/pattern", allowedImports...)
}
