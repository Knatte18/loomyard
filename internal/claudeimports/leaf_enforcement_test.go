// leaf_enforcement_test.go enforces internal/claudeimports's import cap from PATTERN-leaf-packages:
// its production code imports the standard library and the packages of allowedImports, nothing else.

package claudeimports

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports is the allowlist of non-stdlib imports: the fence scanner, itself standard library only.
var allowedImports = []string{"github.com/Knatte18/loomyard/internal/codefence"}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/claudeimports", allowedImports...)
}
