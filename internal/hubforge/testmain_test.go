// testmain_test.go runs every tier's tests, the integration suite included, under tmux isolation
// and in a hermetic git environment, so that git-spawning fixtures never inherit the operator's global gitconfig.
// Keep the call to `gitkit.HermeticGitEnv()`: PATTERN-test-isolation requires exactly it where tests spawn git.

package hubforge

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs this package's tests in a hermetic git environment, set up before any test spawns git.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
