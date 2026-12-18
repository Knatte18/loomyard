// testmain_test.go wires the package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test.
// It keeps burlerengine's git-spawning fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation through testmain.Main.
// Started with ExpireParentAskAnchorEnv set, it is a second writer process of the parent-review ask record.
// That process runs no test.

package burlerengine

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// ExpireParentAskAnchorEnv names the environment variable that makes the test binary expire a parent-review ask.
// The ask is the latest of the run anchored at the variable's value.
// The binary then exits without running a test.
const ExpireParentAskAnchorEnv = "BURLERENGINE_TEST_EXPIRE_PARENT_ASK_ANCHOR"

// expireLatestParentAsk expires the latest parent-review ask of the run anchored at anchorPath, long past any deadline.
// It returns the process exit code: zero when it found an ask and the update succeeded.
func expireLatestParentAsk(anchorPath string) int {
	_, found, err := ExpireParentAsk(ParentReviewFilesOf(anchorPath), time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !found {
		fmt.Fprintln(os.Stderr, "the run holds no parent-review ask")
		return 1
	}
	return 0
}

// TestMain runs gitkit.HermeticGitEnv() before any test in the package spawns git.
// It then runs the tests under testmain.Main.
// With ExpireParentAskAnchorEnv set it only expires that run's latest parent-review ask.
func TestMain(m *testing.M) {
	if anchorPath := os.Getenv(ExpireParentAskAnchorEnv); anchorPath != "" {
		os.Exit(expireLatestParentAsk(anchorPath))
	}
	gitkit.HermeticGitEnv()
	// The test binary is no lym, so a launch the tests prepare names a stand-in lym path in the python guard hook.
	claudeengine.LymBinary = func() (string, error) { return "/stub/lym", nil }
	os.Exit(testmain.Main(m))
}
