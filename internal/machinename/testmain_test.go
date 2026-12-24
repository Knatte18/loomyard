// testmain_test.go gives the package's tests a process run directory,
// so their temp files live in it and go with it.

package machinename

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
