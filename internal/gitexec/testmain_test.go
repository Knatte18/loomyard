// testmain_test.go wires the package's test binary into the hermetic git test environment.
// It keeps gitexec's git-spawning fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation.

package gitexec_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git test environment, set up before any test spawns git,
// and under tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
