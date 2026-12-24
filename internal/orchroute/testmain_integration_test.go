// testmain_integration_test.go wires this package's tier1 test binary into the hermetic git test environment,
// since its hub fixtures spawn git.

package orchroute

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests under the hermetic git environment and tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
