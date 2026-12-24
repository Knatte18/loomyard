// testmain_test.go gives the package's test binary an isolated tmux socket directory.
// The package carries an `integration` test file (see PATTERN-test-isolation).
// That file spawns processes, so the binary also runs in the hermetic git test environment.

package shellguard

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git test environment, with an isolated tmux socket directory.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
