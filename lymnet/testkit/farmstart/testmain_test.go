// testmain_test.go runs the test binary under the module's test main.

package farmstart

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the tests under the module's test main.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
