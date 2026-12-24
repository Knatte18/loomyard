// testmain_test.go gives the package's test binary the hermetic git environment, because a test spawns `sh`.
// It also puts the tests' temp files in the process run directory, so they go with it.

package codexengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// testLymPath is the stand-in path of the lym binary in the python guard hook under test.
const testLymPath = "/stub/lym"

// TestMain runs the tests with a hermetic git environment, set before any test spawns a process,
// and with their temp files in the process run directory.
// It gives them a stand-in path for the lym binary, since the test binary is no lym.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	LymBinary = func() (string, error) { return testLymPath, nil }
	os.Exit(testmain.Main(m))
}
