// testmain_test.go runs the package's tests,
// so their temp files live in the process run directory and go with it.

package pawlengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests with their temp files in the process run directory.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
