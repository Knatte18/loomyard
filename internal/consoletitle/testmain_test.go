// testmain_test.go holds the package's TestMain,
// so the tests' temp files live in the process run directory and go with it.

package consoletitle_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
