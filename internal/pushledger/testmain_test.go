// testmain_test.go holds the package's TestMain, which keeps the tests' temp files in the process run directory,
// so they go with it.

package pushledger_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
