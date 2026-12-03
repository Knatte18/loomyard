// testmain_integration_test.go wires this package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv runs once before any test, since the lifecycle tests spawn git through hubforge fixtures.
// The binary also runs under tmux isolation through tmuxkit.Main.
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
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// pairPushCounter counts the pair pushes spawned per worktree path.
// It is safe for concurrent use, since parallel tests share the one TestMain seam.
type pairPushCounter struct {
	mutex  sync.Mutex
	counts map[string]int
}

func (counter *pairPushCounter) record(worktreePath string) {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	if counter.counts == nil {
		counter.counts = map[string]int{}
	}
	counter.counts[worktreePath]++
}

func (counter *pairPushCounter) count(worktreePath string) int {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	return counter.counts[worktreePath]
}

var pairPushCounts pairPushCounter

// seedAccountHome points HOME at a new home under the process run directory that holds Claude account 1 with a login.
// tmuxkit.Main points the per-user state directory at that run directory.
// It does so through XDG_STATE_HOME, or on Windows through LOCALAPPDATA.
// The empty account registry there seeds itself from HOME on its first read.
// A worktree made on auto then runs on account 1 whatever accounts the machine running the tests registers.
// The login is a credentials file alone, which is all the account pick reads.
func seedAccountHome() error {
	home, err := lymtemp.MkdirTemp("home")
	if err != nil {
		return fmt.Errorf("create the test home: %w", err)
	}
	if err := accountkit.SeedLoggedInAccount(home); err != nil {
		return err
	}
	return os.Setenv("HOME", home)
}

// TestMain runs HermeticGitEnv before any test spawns git.
// It seeds the test home before any test reads an account.
// It then runs the tests under tmuxkit.Main.
// A pair push runs in the foreground: a detached one would fork this test binary.
// The tests read the pushed branches on the remote.
// Each push is also counted per worktree path,
// so a parallel test asserts how often its own pair was pushed without swapping the seam.
// A run whose selection is tier0 alone installs a refusing seam instead,
// so a tier0 test that reaches a pair push in such a run fails rather than pushing for real.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	if err := seedAccountHome(); err != nil {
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
	os.Exit(tmuxkit.Main(m))
}
