// pushlockwait.go retries a landing push that finds the push lock busy and keeps the record of that wait,
// so `lym loom status` and the checklist pane can name the wait.

package loomcli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
)

// landingPushRetryPauses are the growing pauses between the attempts of a landing push whose push lock stays held.
// Another session's push holds the lock only while git runs,
// so the attempts ride out such contention for minutes before the row halts.
var landingPushRetryPauses = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}

// pushRidingOutBusyLock runs push, and while its error wraps fabricengine.ErrPushLockBusy, retries it.
// Each retry logs the error and sleeps the next of pauses first.
// It returns nil once a push lands, the first error that is no busy lock, and the last busy error once pauses run out.
// From the first busy lock until the retry ends, a wait record at waitPath names the wait.
// The record dates the wait from the start of the first push.
func pushRidingOutBusyLock(push func() error, pauses []time.Duration, sleep func(time.Duration), waitPath string, now func() time.Time) error {
	started := now()
	err := push()
	if !errors.Is(err, fabricengine.ErrPushLockBusy) {
		return err
	}
	writePushLockWait(waitPath, started)
	defer removePushLockWait(waitPath)
	for _, pause := range pauses {
		logger.Info("loomcli: the task branch push found the push lock held; retrying after a pause", "pause", pause, "cause", err)
		sleep(pause)
		err = push()
		if !errors.Is(err, fabricengine.ErrPushLockBusy) {
			return err
		}
	}
	return err
}

// pushLockWaitName is the push lock wait record's file name in the run's loom scratch directory.
const pushLockWaitName = "push-lock-wait.json"

// pushLockWait records that a landing push waits for a busy push lock.
// PID and StartTime name the waiting process, so a record left by a dead step is recognisable.
// Started is when the push's first attempt began, since that attempt already waited for the lock.
type pushLockWait struct {
	PID       int       `json:"pid"`
	StartTime string    `json:"start_time"`
	Started   time.Time `json:"started"`
}

// pushLockWaitPath returns the path of the push lock wait record of the worktree at l.
func pushLockWaitPath(l *lymcwd.Location) string {
	return filepath.Join(loomengine.LoomScratchDir(l), pushLockWaitName)
}

// pushLockWaitLock returns the lock path guarding the record at path.
func pushLockWaitLock(path string) string {
	return path + ".lock"
}

// writePushLockWait records the calling process's push lock wait, started at started, at path.
// A failure is logged: the record only names the wait.
func writePushLockWait(path string, started time.Time) {
	pid := os.Getpid()
	startTime, _ := proc.StartTime(pid)
	if err := state.WriteJSON(path, pushLockWaitLock(path), pushLockWait{PID: pid, StartTime: startTime, Started: started}); err != nil {
		logger.Warn("loomcli: could not write the push lock wait record", "path", path, "cause", err)
	}
}

// removePushLockWait removes the record at path, an absent one ignored.
// A failure is logged: the record only names the wait.
func removePushLockWait(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("loomcli: could not remove the push lock wait record", "path", path, "cause", err)
	}
}

// readPushLockWait returns the push lock wait record at path.
// found is false when the record is absent or when alive reports that its writer is not running.
func readPushLockWait(path string, alive func(pid int, startTime string) bool) (wait pushLockWait, found bool, err error) {
	wait, found, err = state.ReadJSON[pushLockWait](path, pushLockWaitLock(path))
	if err != nil || !found {
		return pushLockWait{}, false, err
	}
	if !alive(wait.PID, wait.StartTime) {
		return pushLockWait{}, false, nil
	}
	return wait, true, nil
}
