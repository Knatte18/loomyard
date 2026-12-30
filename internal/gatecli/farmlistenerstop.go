// farmlistenerstop.go ends the hub's farm listener once no gate call uses it.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/lymnet/farmlisten"
)

const (
	// listenerStopPoll is how often a stop reads whether the listener is still used, or still holds its lock.
	listenerStopPoll = 200 * time.Millisecond
	// endedListenerReleaseWait bounds the wait for an ended listener's lock to come free.
	endedListenerReleaseWait = 5 * time.Second
)

// StopFarmListener ends the farm listener of the hub of location and returns what it ended.
// It waits at most wait for the gate calls that use the listener to end.
// A listener still used then is left running, and the returned error says so.
// A hub with no listener ends nothing.
// The next gate call that wants the farm starts a listener again.
func StopFarmListener(location *lymcwd.Location, wait time.Duration) ([]runproc.Ended, error) {
	paths := farmPaths(location)
	// Taking the start lock creates the farm directory, which a hub without one is left without.
	if _, err := os.Stat(filepath.Dir(paths.Lock)); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	lockPath, err := farmListenerStartLockPath(location)
	if err != nil {
		return nil, err
	}
	// Held to the end, so no other listener starts while this one ends.
	// A start under way is waited for, since its listener may not hold its lock yet.
	starting, locked, err := lock.AcquireWriteLockWithin(lockPath, wait)
	if err != nil {
		return nil, fmt.Errorf("lock the farm listener's start: %w", err)
	}
	if !locked {
		return nil, fmt.Errorf("a gate call still waits to start a farm listener (%s, %s); way forward: let it end, then run `lym beam stop --all` again", lockPath, lock.HolderNote(lockPath))
	}
	defer starting.Release()
	if held, err := farmlisten.Held(paths); err != nil || !held {
		return nil, err
	}

	var record farmlisten.State
	idle, err := pollListener(wait, func() (bool, error) {
		held, err := farmlisten.Held(paths)
		if err != nil || !held {
			return !held, err
		}
		record, _, err = farmlisten.ReadState(paths)
		return listenerUses(record) == 0, err
	})
	if err != nil {
		return nil, err
	}
	if !idle {
		return nil, listenerStillServes(record)
	}
	resume, err := holdIdleListener(paths, wait)
	if err != nil {
		return nil, err
	}
	defer resume()
	ended, err := runproc.EndRole(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid())
	if err != nil {
		return ended, err
	}
	// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
	free, err := pollListener(endedListenerReleaseWait, func() (bool, error) {
		held, err := farmlisten.Held(paths)
		return !held, err
	})
	if err == nil && !free {
		err = listenerStillHeld(paths, record, len(ended))
	}
	return ended, err
}

// holdIdleListener has the listener of paths take no new gate call until resume is called.
// It returns an error, and leaves the listener taking calls, when a gate call uses it.
// A run under way is first given wait to end.
func holdIdleListener(paths farmlisten.Paths, wait time.Duration) (resume func(), err error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	resume, err = farmlisten.HoldRuns(ctx, paths, farmlisten.HoldAnswerBound)
	if errors.Is(err, context.DeadlineExceeded) {
		record, _, err := farmlisten.ReadState(paths)
		if err != nil {
			return nil, err
		}
		return nil, listenerStillServes(record)
	}
	if err != nil {
		return nil, fmt.Errorf("hold the farm listener's runs: %w", err)
	}
	held, err := farmlisten.Held(paths)
	if err == nil && held {
		var record farmlisten.State
		record, _, err = farmlisten.ReadState(paths)
		if err == nil && listenerUses(record) > 0 {
			err = listenerStillServes(record)
		}
	}
	if err != nil {
		resume()
		return nil, err
	}
	return resume, nil
}

// listenerStillServes returns the refusal to end the listener that wrote record, since gate calls use it.
func listenerStillServes(record farmlisten.State) error {
	return fmt.Errorf("the farm listener, pid %d, is used by gate calls (%d now), so it is left running; way forward: let them end, then run `lym beam stop --all` again", record.PID, listenerUses(record))
}

// listenerStillHeld returns the error for a listener lock of paths that stays held after ended processes were ended.
func listenerStillHeld(paths farmlisten.Paths, record farmlisten.State, ended int) error {
	if ended > 0 {
		return fmt.Errorf("the farm listener, pid %d, still holds %s after its end", record.PID, paths.Lock)
	}
	pid := ""
	if record.PID > 0 {
		pid = fmt.Sprintf(", pid %d,", record.PID)
	}
	return fmt.Errorf("the farm listener%s holding %s has no process record, so it was not ended; way forward: end the hub's `lym gate farm listen` process by hand", pid, paths.Lock)
}

// listenerUses returns how many gate calls use the listener that wrote record, over every peer whose farm it holds.
func listenerUses(record farmlisten.State) int {
	calls := record.Calls
	for _, link := range record.Others {
		calls += link.Calls
	}
	return calls
}

// pollListener calls done until it reports true, and reports whether it did within wait.
func pollListener(wait time.Duration, done func() (bool, error)) (bool, error) {
	deadline := time.Now().Add(wait)
	for {
		finished, err := done()
		if err != nil || finished {
			return finished, err
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		time.Sleep(listenerStopPoll)
	}
}
