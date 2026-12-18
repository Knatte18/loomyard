// testmain_test.go runs the package's tests under testmain.Main, so their temp files live in the process run directory.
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
