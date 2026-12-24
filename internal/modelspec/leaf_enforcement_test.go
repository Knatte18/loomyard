// leaf_enforcement_test.go enforces the Modelspec Leaf Invariant:
// production code in internal/modelspec imports only the standard library, internal/configengine, and gopkg.in/yaml.v3.
// The check is an allowlist, so a stray dependency is caught with no list maintenance.

package modelspec

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports are the only non-stdlib import paths production code in this package may use.
var allowedImports = []string{
	"github.com/Knatte18/loomyard/internal/configengine",
	"gopkg.in/yaml.v3",
}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/modelspec", allowedImports...)
}
