// testmain_test.go sets up the package's test run, so its tests' temp files live in the process run directory.

package runfsm_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
