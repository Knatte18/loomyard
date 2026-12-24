// leaf_enforcement_test.go enforces the Discussionparser Sole-Parser Invariant's stdlib-only half:
// production code in internal/discussionparser imports the standard library and nothing else.

package discussionparser

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports is the allowlist of non-stdlib imports, empty because none are permitted.
var allowedImports = []string{}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/discussionparser", allowedImports...)
}
