// testmain_test.go gives the package's test binary an isolated tmux socket directory through testmain.Main.
// The package carries an `integration` test file (see PATTERN-test-isolation).
// That file spawns processes, so the binary also runs in the hermetic git test environment.

package shellguard

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test spawns a process, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
