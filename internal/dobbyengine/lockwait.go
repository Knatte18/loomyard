// lockwait.go picks how long a starting dobby waits for its lock.

package dobbyengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
)

// lockWait returns how long a start waits for the dobby lock.
// A re-exec waits reexecWait, any other start waits fresh,
// and a zero duration takes that start's default.
func lockWait(reexec bool, fresh, reexecWait time.Duration) time.Duration {
	wait, fallback := fresh, lock.ProbeGrace
	if reexec {
		wait, fallback = reexecWait, reexecLockWait
	}
	if wait == 0 {
		return fallback
	}
	return wait
}
