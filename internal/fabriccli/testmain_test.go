// testmain_test.go wires the package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test.
// The git-spawning fixtures of fabriccli never inherit the operator's global gitconfig (see PATTERN-test-isolation).
// The binary also runs under tmux isolation through testmain.Main.

package fabriccli_test

import (
	"os"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// traceSinkMu orders the tests that point the process-wide trace sink at their own hub.
// A test that only drives such a verb holds the read side, so those tests still run in parallel;
// a test that asserts where the sink points holds the write side across the verb and the assertion,
// so no parallel verb repoints the sink in between.
var traceSinkMu sync.RWMutex

// TestMain runs gitkit.HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
// The add verb's pair push runs in the foreground: a detached one would fork this test binary,
// and the tests read the pushed branches on the remote.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	fabriccli.SetPairPushForTest(func(l *lymcwd.Location) error {
		_, err := fabricengine.PushPairAnchored(l, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
		return err
	})
	os.Exit(testmain.Main(m))
}
