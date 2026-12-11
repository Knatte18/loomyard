// testmain_test.go runs the test binary under tmux isolation and a hermetic git environment.
// A test binary started as the tent peer runs its body first and never reaches the tests.

package farmlisten_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMain runs the tests under tmuxkit.Main with the git environment isolated.
func TestMain(m *testing.M) {
	runTentPeerWhenAsked()
	gitkit.HermeticGitEnv()
	os.Exit(tmuxkit.Main(m))
}
