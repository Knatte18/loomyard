// leaf_enforcement_test.go enforces internal/secretform's import cap from PATTERN-leaf-packages:
// production code in internal/secretform imports the standard library alone.

package secretform

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeafInvariant_StandardLibraryOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.AssertImportAllowlist(t, "internal/secretform")
}
