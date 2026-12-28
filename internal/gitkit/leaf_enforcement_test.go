// leaf_enforcement_test.go enforces the gitkit Leaf Invariant.
// Production code in internal/gitkit imports only the standard library and the packages in allowedImports.
// It never imports internal/configreg or any feature package, such as boardengine or ideengine.

package gitkit

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports are the only non-stdlib import paths production code in this package may use.
var allowedImports = []string{
	"github.com/Knatte18/loomyard/internal/dotgit",
	"github.com/Knatte18/loomyard/internal/lymtemp",
}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/gitkit", allowedImports...)
}
