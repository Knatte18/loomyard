// testmain_test.go sets up the package's test run
// so that the tests' temp files live in the process run directory and are removed with it.

package loomcore_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
