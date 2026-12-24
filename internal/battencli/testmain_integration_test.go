// testmain_integration_test.go wires this package's test binary into the hermetic git test environment.
// The binary also runs under tmux isolation.
// HOME points at a home of its own that holds one Claude login.

package battencli

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pairPushCounter counts the pair pushes spawned per worktree path.
// It is safe for concurrent use.
type pairPushCounter struct {
	mutex  sync.Mutex
	counts map[string]int
}

// record adds one pair push to the count of worktreePath.
func (counter *pairPushCounter) record(worktreePath string) {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	if counter.counts == nil {
		counter.counts = map[string]int{}
	}
	counter.counts[worktreePath]++
}

// count returns the number of pair pushes recorded for worktreePath.
func (counter *pairPushCounter) count(worktreePath string) int {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	return counter.counts[worktreePath]
}

var pairPushCounts pairPushCounter

// TestMain runs the tests in a hermetic git environment, with a seeded test home,
// so a worktree made on auto runs on account 1 whatever accounts the machine running the tests registers.
// A pair push runs in the foreground: a detached one would fork this test binary.
// The tests read the pushed branches on the remote.
// Each push is also counted per worktree path,
// so a parallel test asserts how often its own pair was pushed without swapping the seam.
// In a run whose selection is tier0 alone, a pair push is refused instead,
// so a tier0 test that reaches a pair push in such a run fails rather than pushing for real.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "battencli: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "battencli: %v\n", err)
		}
		os.Exit(1)
	}
	selection, err := tiergate.Selected()
	if err == nil && selection.Low == 0 && selection.High == 0 {
		spawnPairPush = func(*lymcwd.Location) error {
			return errors.New("unit tests push no pair")
		}
	} else {
		spawnPairPush = func(l *lymcwd.Location) error {
			pairPushCounts.record(l.WorktreePath())
			_, err := fabricengine.PushPairAnchored(l, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
			return err
		}
	}
	os.Exit(testmain.Main(m))
}
