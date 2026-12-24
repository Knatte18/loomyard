// testmain_test.go sets up the package's test run:
// every temp file lives in the process run directory and goes with it.

package actionconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
