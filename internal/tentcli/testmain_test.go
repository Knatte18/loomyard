// testmain_test.go runs the package's tests in the hermetic git environment.
// Every temp file lives in the process run directory and goes with it.

package tentcli_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	// A launch prepared in the test process names a stand-in path, since the test binary is no lym.
	claudeengine.LymBinary = func() (string, error) { return "/stub/lym", nil }
	os.Exit(testmain.Main(m))
}
