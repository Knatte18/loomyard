// testmain_test.go wires the package's test binary into the hermetic git test environment and tmux isolation:
// one of its tests spawns git through a hub fixture (see PATTERN-test-isolation).

package hardencli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests in a hermetic git environment, set up before any test spawns git.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
