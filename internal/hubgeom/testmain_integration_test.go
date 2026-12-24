// testmain_integration_test.go wires the package's tests into the hermetic git test environment.
// It keeps the integration tests' hub fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation.

package hubgeom_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git test environment and under tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
