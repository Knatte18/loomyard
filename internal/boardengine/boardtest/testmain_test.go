// testmain_test.go sets up the package's test binary.
// gitkit.HermeticGitEnv runs once before any test.
// It keeps git-spawning fixtures from inheriting the operator's global gitconfig; see PATTERN-test-isolation.
// The binary also runs under tmux isolation through testmain.Main.

package boardtest

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain sets the hermetic git environment, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
