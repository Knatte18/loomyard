// testmain_test.go runs the test binary through the module's test entry point.

package farmwire_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the package's tests through the module's test entry point.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
