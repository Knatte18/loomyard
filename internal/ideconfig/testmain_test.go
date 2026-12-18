// testmain_test.go runs the package's tests under `testmain.Main`.
// Their temp files live in the process run directory, so they go with it.

package ideconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
