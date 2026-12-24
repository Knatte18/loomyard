// testmain_test.go sets up the run of the package's tests,
// so their temp files live in the process run directory and go with it.

package hostwait_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
