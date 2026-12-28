// leaf_enforcement_test.go enforces the Fswatch Leaf Invariant.
// Production code in internal/fswatch imports only the standard library and the network module's file watcher.

package fswatch

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/fswatch", scankit.NetworkModulePath+"/filewatch")
}
