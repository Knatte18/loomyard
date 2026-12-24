// testmain_test.go gives the package's test binary an isolated tmux socket directory.
// The package carries `integration` test files, and they spawn processes;
// the binary therefore also runs in the hermetic git test environment.

package claudeengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// testLymPath is the stand-in path of the lym binary in the package's tests.
const testLymPath = "/stub/lym"

// TestMain runs the package's tests with an isolated tmux socket directory,
// in the hermetic git test environment, which is set up before any test spawns a process.
// The lym binary resolves to a stand-in path in them, since the test binary is no lym.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	LymBinary = func() (string, error) { return testLymPath, nil }
	os.Exit(testmain.Main(m))
}
