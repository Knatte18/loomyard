// testmain_test.go runs the package's tests under testmain.Main, in the hermetic git environment its hub fixtures need.
// Their temp files then live in the process run directory and go with it.
// It also serves the child process that holds a pusher lock for a takeover test.

package runpusher

import (
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

const (
	// holdLockEnv names the hub whose pusher lock the re-executed test binary holds.
	holdLockEnv = "RUNPUSHER_TEST_HOLD_LOCK"
	// recordHolderEnv makes that child record itself as the lock's holder.
	recordHolderEnv = "RUNPUSHER_TEST_RECORD_HOLDER"
	// lockHeldLine is what the child prints once it holds the lock.
	lockHeldLine = "held\n"
)

func TestMain(m *testing.M) {
	if hub := os.Getenv(holdLockEnv); hub != "" {
		os.Exit(holdPusherLock(hub, os.Getenv(recordHolderEnv) != ""))
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}

// heldTarget is the pair target of hub whose pusher lock the child holds.
func heldTarget(hub string) Target {
	return Target{Location: &lymcwd.Location{HubPath: hub, WorktreeName: "task"}, Slug: "task", Pair: true}
}

// holdPusherLock holds the pusher lock of heldTarget until its stdin closes, which also covers a parent that died.
func holdPusherLock(hub string, recorded bool) int {
	target := heldTarget(hub)
	take := func() (func(), bool, error) { return tryLock(LockPath(target)) }
	if recorded {
		take = func() (func(), bool, error) { return lockAsHolder(target) }
	}
	release, acquired, err := take()
	if err != nil || !acquired {
		fmt.Fprintf(os.Stderr, "take the pusher lock: acquired %v, %v\n", acquired, err)
		return 1
	}
	defer release()
	fmt.Print(lockHeldLine)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}
