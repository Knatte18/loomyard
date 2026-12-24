// testmain_test.go runs the package's tests in a hermetic git environment, set up once before any test,
// and under tmux isolation.
// The git environment keeps the llm-tier smoke's fixture hub from inheriting the operator's global gitconfig.

package seatengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs this package's tests in a hermetic git environment, set up before any test spawns git,
// and under tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	// The test binary is no lym, so a launch the tests prepare names a stand-in lym path in the python guard hook.
	claudeengine.LymBinary = func() (string, error) { return "/stub/lym", nil }
	os.Exit(testmain.Main(m))
}
