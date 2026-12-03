// testmain_test.go wires the package's test binary into the hermetic git test environment.
// A hub fixture's git therefore never reads the operator's global gitconfig.
// The tests run under tmuxkit.Main, so every temp file lives in the process run directory.

package claudecli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMain sets the hermetic git environment, then runs the tests under tmuxkit.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(tmuxkit.Main(m))
}
