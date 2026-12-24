// testmain_test.go runs the test binary under the module's test main.
// A copy of the binary started with a farm mode serves that mode instead.

package farmserve_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the tests under the module's test main, and hands the farm the facts of the shipped languages.
func TestMain(m *testing.M) {
	farmstart.ServeRole(serveFarmMode)
	farmserve.UseLanguages(netkit.ShippedFarmLanguages())
	os.Exit(testmain.Main(m))
}
