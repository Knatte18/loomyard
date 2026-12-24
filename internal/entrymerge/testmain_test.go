// testmain_test.go sets up the package's test run,
// so that its temp files live in the process run directory and go with it.
// The package spawns no git, so it calls no hermetic git environment.

package entrymerge_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
