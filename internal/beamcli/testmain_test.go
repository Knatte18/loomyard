// testmain_test.go runs the package's tests in a hermetic git environment,
// which keeps the hub-backed integration tests away from the operator's gitconfig.
// Every temp file lives in the process run directory.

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
	// An inherited tent mark would keep the tests of the daemon start from reaching the spawn.
	if err := os.Unsetenv(agentname.TentEnv); err != nil {
		panic(err)
	}
	os.Exit(testmain.Main(m))
}
