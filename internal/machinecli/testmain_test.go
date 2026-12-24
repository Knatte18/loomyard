// testmain_test.go gives the package's tests a hermetic git environment and a process run directory,
// so a hub-backed test never reaches the operator's gitconfig,
// and every temp file lives in that directory.

package machinecli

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
