// testmain_test.go runs the package's tests with a hermetic git environment and tmux isolation,
// so the hub fixtures never inherit the operator's global gitconfig.

package shedworktree_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in a hermetic git environment and under tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
