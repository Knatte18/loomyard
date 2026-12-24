// leaf_enforcement_test.go enforces the Selfexec Leaf Invariant.
// Production code in internal/selfexec imports only the standard library and internal/logger.

package selfexec

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports admits internal/logger, for the package's logging.
var allowedImports = []string{"github.com/Knatte18/loomyard/internal/logger"}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/selfexec", allowedImports...)
}
