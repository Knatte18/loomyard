// testmain_test.go holds the package's TestMain, which puts the tests' temp files in the process run directory,
// so they are removed with it.

package runproc

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
