// leaf_enforcement_test.go enforces that internal/landingcore stays a leaf:
// only standard-library imports, and none that reaches the disk, a process or the network.

package landingcore

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:guard
//lym:watch internal/landingcore/*.go internal/testkit/scankit/*.go
func TestLeafInvariant_StandardLibraryOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.AssertImportAllowlistNoStale(t, "internal/landingcore")
	scankit.AssertNoImports(t, "internal/landingcore", "os", "os/...", "io/ioutil", "io/fs", "syscall", "net", "net/...")
}
