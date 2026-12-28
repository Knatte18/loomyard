// seam_enforcement_test.go enforces this package's Told-Geometry Invariant membership:
// production code takes every absolute path from its caller
// and has no direct import of internal/lymcwd.

package parentlock

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parentlockAllowedImports are the only non-stdlib import paths production code in this package may use.
var parentlockAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/fswatch",
	"github.com/Knatte18/loomyard/internal/fsx",
	"github.com/Knatte18/loomyard/internal/lock",
	"github.com/Knatte18/loomyard/internal/proc",
	"github.com/Knatte18/loomyard/internal/lymdirs",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/pacedwait",
}

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/parentlock", parentlockAllowedImports...)
}
