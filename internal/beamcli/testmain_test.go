// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main.
// The hermetic environment keeps the hub-backed integration tests away from the operator's gitconfig,
// and every temp file lives in the process run directory.

package beamcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	// A strand name inherited from the session that runs the tests would sign the creel posts the tests check.
	// Cleared once here, it leaves those tests free to run in parallel.
	if err := os.Unsetenv(agentname.StrandNameEnv); err != nil {
		panic(err)
	}
	os.Exit(testmain.Main(m))
}
