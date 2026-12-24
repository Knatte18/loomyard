// testmain_test.go wires the package's test binary into the hermetic git test environment.
// A hub fixture's git therefore never reads the operator's global gitconfig.
// Every temp file of the tests lives in the process run directory.

package claudecli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
