// testmain_test.go runs the package's tests in a hermetic git environment,
// which keeps the hub-backed integration tests away from the operator's gitconfig.
// Every temp file lives in the process run directory.
// It also serves the child process that holds a lock for the hub stop's test.

package beamcli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

const (
	// holdLockEnv names the lock file the re-executed test binary holds.
	holdLockEnv = "BEAMCLI_TEST_HOLD_LOCK"
	// holdLockBound ends a holder whose test died before it could end it.
	holdLockBound = 5 * time.Minute
)

// holdLock holds the lock at path until the process is ended or holdLockBound has passed, and returns the exit code.
func holdLock(path string) int {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	held, err := lock.AcquireWriteLock(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer held.Release()
	<-time.After(holdLockBound)
	return 0
}

func TestMain(m *testing.M) {
	if path := os.Getenv(holdLockEnv); path != "" {
		os.Exit(holdLock(path))
	}
	gitkit.HermeticGitEnv()
	// A strand name inherited from the session that runs the tests would sign the creel posts the tests check.
	// Cleared once here, it leaves those tests free to run in parallel.
	if err := os.Unsetenv(agentname.StrandNameEnv); err != nil {
		panic(err)
	}
	// An inherited tent mark would keep the tests of the daemon start from reaching the spawn.
	if err := os.Unsetenv(agentname.TentEnv); err != nil {
		panic(err)
	}
	os.Exit(testmain.Main(m))
}
