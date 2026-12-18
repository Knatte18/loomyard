// testmain_test.go runs the package's tests under testmain.Main.
// It places their temp files in the process run directory, so they go with it.

package clihelp

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
