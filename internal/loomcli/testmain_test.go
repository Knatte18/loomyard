// testmain_test.go keeps this package's tests, the git-spawning tier1 tests included,
// from inheriting the operator's global gitconfig.

package loomcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in a hermetic git environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	// The test binary is no lym, so a launch the tests prepare names a stand-in lym path.
	claudeengine.LymBinary = func() (string, error) { return "/stub/lym", nil }
	os.Exit(testmain.Main(m))
}
