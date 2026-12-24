// testmain_test.go sets up the package's test run so that its temp files live in the process run directory.
// The files are removed with that directory.

package stencilstore

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
