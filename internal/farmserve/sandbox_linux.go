// sandbox_linux.go holds the core dump limit a run's processes inherit from their runner,
// and the clearing of the runner's ambient capabilities before it starts them.

package farmserve

import (
	"errors"
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// clearAmbientCapabilities empties the ambient capability set of the calling goroutine's thread.
// It keeps the goroutine on that thread for good.
// A process this goroutine starts afterwards runs as a uid other than 0 with no capability.
// So it cannot unmount the runner's masks.
// The set belongs to a thread, and a process starts from the thread of the goroutine that starts it.
func clearAmbientCapabilities() error {
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("farmserve: clear the runner's ambient capabilities: %w", err)
	}
	return nil
}

// coreDumpLimit is the core file size, in bytes, of the server, its runners and every process of a run.
// The kernel ignores a limit of 0 for a core dump piped to a helper, but aborts any dump at a limit of 1.
const coreDumpLimit = 1

// LimitCoreDumps sets the core file size of this process to coreDumpLimit, soft and hard.
// Neither it nor any process it starts then writes a core dump.
// A process that may not raise its hard limit fails with that error.
// A caller that may keep a lower limit, as the test-only mode's server and runners do, sets keepLowerHardLimit.
// Then a hard limit below coreDumpLimit is kept as both limits instead.
func LimitCoreDumps(keepLowerHardLimit bool) error {
	limit := unix.Rlimit{Cur: coreDumpLimit, Max: coreDumpLimit}
	err := unix.Setrlimit(unix.RLIMIT_CORE, &limit)
	if keepLowerHardLimit && errors.Is(err, unix.EPERM) {
		var current unix.Rlimit
		if readErr := unix.Getrlimit(unix.RLIMIT_CORE, &current); readErr == nil && current.Max < coreDumpLimit {
			err = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{Cur: current.Max, Max: current.Max})
		}
	}
	if err != nil {
		return fmt.Errorf("farmserve: set the core file size to %d: %w", coreDumpLimit, err)
	}
	return nil
}
