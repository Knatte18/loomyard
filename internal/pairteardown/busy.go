// busy.go ends a pair's owned processes ahead of its session end.
// It builds the ErrDriverBusy refusals for surviving processes and for a driver lock still held.

package pairteardown

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// endOwnedBeforeSession ends the pair's registered processes.
// With the task worktree present, it then re-checks the driver lock those processes should have released.
// The lock still held means a process the owner record could not reach, such as one an older binary started.
func (t *Teardown) endOwnedBeforeSession(res *SessionResult, req Request, gone bool) error {
	ended, err := t.endOwned(req.Slug)
	res.EndedProcesses = ended
	var survivors *runproc.SurvivorsError
	facts := ownedEndFacts{refuseWhenBusy: req.RefuseWhenBusy, gone: gone}
	facts.survivors = errors.As(err, &survivors)
	facts.endFailed = err != nil && !facts.survivors
	if facts.survivors {
		res.Survivors = survivors.Survivors
	}
	step := ownedEndAnswer(facts)
	switch step {
	case ownedEndRefuseSurvivors:
		return survivorsBusyError(req.Slug, survivors.Survivors)
	case ownedEndFail:
		return fmt.Errorf("end the pair's registered processes: %w", err)
	}
	if facts.survivors {
		logger.Warn("pairteardown: processes of the pair survived the end", "slug", req.Slug, "survivors", survivorNames(survivors.Survivors))
	}
	if step != ownedEndReadDriverLock {
		return nil
	}

	facts.lockHeld, err = t.driverLockHeld(req.Slug)
	if err != nil {
		return err
	}
	facts.lockRead = true
	switch ownedEndAnswer(facts) {
	case ownedEndRefuseDriverLock:
		return t.driverLockBusyError(req.Slug, "the removal")
	case ownedEndPastDriverLock:
		logger.Warn("pairteardown: ending a pair whose driver lock is still held", "slug", req.Slug)
		res.DriverWasLive = true
	}
	return nil
}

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
