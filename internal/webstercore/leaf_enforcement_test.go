// leaf_enforcement_test.go enforces that internal/webstercore stays a leaf:
// the standard library alone, and no import of it that reaches the disk, a process or the network.

package webstercore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:guard
//lym:watch internal/webstercore/*.go internal/testkit/scankit/*.go
func TestLeafInvariant_StandardLibraryOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.AssertImportAllowlistNoStale(t, "internal/webstercore")
	scankit.AssertNoImports(t, "internal/webstercore", "os", "os/...", "io/ioutil", "io/fs", "syscall", "net", "net/...")
}
