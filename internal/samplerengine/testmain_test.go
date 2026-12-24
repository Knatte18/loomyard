// testmain_test.go sets up the package's test run,
// so that the tests' temp files live in the process run directory and go with it.

package samplerengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
