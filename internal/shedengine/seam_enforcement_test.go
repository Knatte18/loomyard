// seam_enforcement_test.go enforces the Shed Producer-Seam Invariant with an allowlist of direct imports:
// production code in internal/shedengine imports only the standard library, internal/state and internal/lock.

package shedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shedengineAllowedImports are the only non-stdlib import paths production code in this package
// may use.
var shedengineAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/lock",
}

func TestProducerSeamInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/shedengine", shedengineAllowedImports...)
}
