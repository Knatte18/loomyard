// testmain_test.go runs the test binary under the hermetic git environment and tmux isolation.
// It serves every tier's tests, since the package's one test binary holds them all.

package tierlint_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests under the hermetic git environment and tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
