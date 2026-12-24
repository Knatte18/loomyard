// testmain_test.go sets up the package's tests
// so that their temp files live in the process run directory and go with it.

package shedfake

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
