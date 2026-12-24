// testmain_test.go holds the entry point of the package's tests.
// Their temp files live in the process run directory, so they go with it.

package configreg

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
