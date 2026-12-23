// testmain_test.go runs the test binary isolated from the operator's files and processes.

package farmlisten_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
