// testmain_test.go runs the package's tests under testmain.Main,
// so their temp files are removed with the run.

package shuttlefake

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
