// seam_enforcement_test.go enforces this package's import allowlist: production code in internal/shedtransient may import only the stdlib and the packages whose classifications it translates,
// so shedengine imports none of those packages and no other package does this translation.

package shedtransient

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shedtransientAllowedImports are the only non-stdlib import paths production code in this package may use.
var shedtransientAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/boardengine",
	"github.com/Knatte18/loomyard/internal/gitexec",
	"github.com/Knatte18/loomyard/internal/githubclient",
	"github.com/Knatte18/loomyard/internal/proc",
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	"github.com/Knatte18/loomyard/internal/websterengine",
}

// TestImportAllowlistOnly verifies that every non-test .go file imports only stdlib or an entry in shedtransientAllowedImports.
func TestImportAllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/shedtransient", shedtransientAllowedImports...)
}
