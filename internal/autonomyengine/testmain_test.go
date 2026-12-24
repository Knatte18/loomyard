// testmain_test.go puts the temp files of the package's tests in the process run directory,
// so they go with it.

package autonomyengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
