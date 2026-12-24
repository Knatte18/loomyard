// testmain_integration_test.go wires this package's integration test binary into the hermetic git test environment,
// since its integration tests spawn git (Test Tier Purity Invariant / Hermetic Git Test Environment Invariant).
// The binary also runs under tmux isolation.

package pairteardown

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
