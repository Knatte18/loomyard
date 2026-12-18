// testmain_test.go runs the test binary under the hermetic git environment and tmux isolation.
// It carries no build tag, so it compiles into every tag set.

package typescriptimpact_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain installs the hermetic git environment and runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
