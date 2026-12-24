// testmain_test.go holds the package's TestMain.
// The tests' temp files live in the process run directory, so they go with it.

package ideconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
