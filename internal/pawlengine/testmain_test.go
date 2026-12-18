// testmain_test.go runs the package's tests under testmain.Main,
// so their temp files live in the process run directory and go with it.

package pawlengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
