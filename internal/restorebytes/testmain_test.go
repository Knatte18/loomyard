// testmain_test.go runs the package's tests under testmain.Main, so every temp file lives in the process run directory.

package restorebytes_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
