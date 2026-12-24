// testmain_test.go runs the package's tests under a hermetic git environment,
// with every temp file in the process run directory.
// The hermetic environment keeps the hub-backed integration tests off the operator's gitconfig.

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
