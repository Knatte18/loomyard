// testmain_test.go runs the package's test binary under tmux isolation and in a hermetic git environment,
// which keeps git-spawning fixtures from inheriting the operator's global gitconfig.
// Started with ExpireParentAskAnchorEnv set, it runs no test and is a second writer of the parent-review ask record.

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

// TestMain runs the package's tests in a hermetic git environment and under tmux isolation.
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
