// busy.go builds the ErrDriverBusy refusals for what outlives the end of a pair's owned processes:
// surviving processes and a driver lock still held.

package pairteardown

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// survivorNames renders each survivor as "pid (role)".
func survivorNames(survivors []runproc.Ended) string {
	names := make([]string, len(survivors))
	for i, survivor := range survivors {
		names[i] = fmt.Sprintf("%d (%s)", survivor.PID, survivor.Role)
	}
	return strings.Join(names, ", ")
}

// survivorsBusyError builds the ErrDriverBusy refusal for registered processes that survived the end.
func survivorsBusyError(slug string, survivors []runproc.Ended) error {
	return fmt.Errorf("%w: processes of pair %q survived the end: %s; retry the removal once they are gone", ErrDriverBusy, slug, survivorNames(survivors))
}

// driverLockBusyError builds the ErrDriverBusy refusal for a driver lock held after the owned processes were ended.
// retry names the step the operator retries once the holder is gone.
func (t *Teardown) driverLockBusyError(slug, retry string) error {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		return fmt.Errorf("locate the driver lock of pair %q: %w", slug, err)
	}
	lockPath := shedrun.DriverLock(pair, shedrun.SelfRunID)
	var wayForward string
	switch {
	case t.goos != "windows":
		wayForward = "find the holder in the replaced-binary part of `lym tender status` or with `ps`, end it, then retry " + retry
	default:
		if pid, found := t.driverPID(slug); found {
			wayForward = fmt.Sprintf("end the driver with `taskkill /PID %d /T /F`, then retry %s", pid, retry)
		} else {
			wayForward = fmt.Sprintf("end the `lym loom drive` process of the pair in Task Manager, the one holding %s, then retry %s", lockPath, retry)
		}
	}
	return fmt.Errorf("%w: the driver lock %s of pair %q is held by a process the owner record does not reach; %s", ErrDriverBusy, lockPath, slug, wayForward)
}
