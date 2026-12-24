// testmain_test.go runs the package's tests with hermetic git and under tmux isolation.

package viewcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain gives every test in this package a hermetic git environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
