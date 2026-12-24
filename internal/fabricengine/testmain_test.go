// testmain_test.go holds the entry point of the package's test binary, which isolates git and tmux.
// The git isolation keeps git worktree and clone fixtures
// from inheriting the operator's global gitconfig (see PATTERN-test-isolation).

package fabricengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs this package's tests under tmux isolation,
// with the hermetic git environment in place before any test spawns git.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
