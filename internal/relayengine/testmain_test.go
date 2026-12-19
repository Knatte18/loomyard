// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main.
// The hermetic environment keeps the hub-backed test away from the operator's gitconfig,
// and every temp file lives in the process run directory.

package relayengine_test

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
