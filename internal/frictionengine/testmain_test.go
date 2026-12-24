// testmain_test.go holds the package's TestMain.
// The tests' temp files live in the process run directory and go with it.

package frictionengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
