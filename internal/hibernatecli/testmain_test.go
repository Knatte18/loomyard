// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main.
// The hermetic environment keeps the hub-backed integration tests off the operator's gitconfig.
// testmain.Main keeps every temp file in the process run directory.

package hibernatecli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
