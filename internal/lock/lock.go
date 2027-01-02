// lock.go holds lym processes' advisory file locks, exclusive and shared, and names an exclusive lock's recorded holder.
// Every acquire refuses a lock path inside a tracked lym directory or a tracked directory of the Bolt checkout.
// That keeps every lock file out of the changes a commit stages.

package lock

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/lock/oslock"
	"github.com/Knatte18/loomyard/internal/proc"
)

// ProbeGrace is how long an acquirer waits on a held lock before it refuses.
// A read-only probe takes the lock only briefly, to learn whether it is held.
// The wait keeps the acquirer from refusing over that probe.
const ProbeGrace = 250 * time.Millisecond

// FileLock is a held file-based advisory lock, exclusive or shared.
type FileLock = oslock.Lock

// AcquireWriteLock acquires an exclusive lock, blocking until available.
func AcquireWriteLock(lockPath string) (*FileLock, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, err
	}
	return oslock.AcquireWrite(lockPath)
}

// AcquireWriteLockContext acquires an exclusive lock, blocking until it is available or ctx ends.
func AcquireWriteLockContext(ctx context.Context, lockPath string) (*FileLock, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, err
	}
	return oslock.AcquireWriteContext(ctx, lockPath)
}

// TryAcquireWriteLock attempts to acquire an exclusive lock without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when already held (not an error).
func TryAcquireWriteLock(lockPath string) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.TryAcquireWrite(lockPath)
}

// Held reports whether any holder, exclusive or shared, has the lock at lockPath.
// It never waits, and a lock file or directory that does not exist reads as not held and is not created.
// A free lock is taken for an instant, so another caller that tries it then finds it held.
func Held(lockPath string) (bool, error) {
	if _, err := os.Stat(lockPath); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	probe, acquired, err := TryAcquireWriteLock(lockPath)
	if err != nil || !acquired {
		return err == nil, err
	}
	return false, probe.Release()
}

// HeldPastProbe reports whether any holder, exclusive or shared, keeps the lock at lockPath for grace or longer.
// A zero grace means ProbeGrace.
// A holder that releases it sooner, as a read-only probe does, reads as none.
// A lock file or directory that does not exist reads as not held and is not created.
// A free lock is taken for an instant, so another caller that tries it then finds it held.
func HeldPastProbe(lockPath string, grace time.Duration) (bool, error) {
	if _, err := os.Stat(lockPath); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	probe, acquired, err := AcquireWriteLockWithin(lockPath, cmp.Or(grace, ProbeGrace))
	if err != nil || !acquired {
		return err == nil, err
	}
	return false, probe.Release()
}

// AcquireWriteLockWithin acquires an exclusive lock, waiting at most wait for it.
// It reports (lock, true, nil) on success.
// It reports (nil, false, nil) when the lock is still held once wait runs out, and that is not an error.
// A free lock is acquired however short wait is.
func AcquireWriteLockWithin(lockPath string, wait time.Duration) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.AcquireWriteWithin(lockPath, wait)
}

// AcquireReadLock acquires a shared lock, blocking until available.
func AcquireReadLock(lockPath string) (*FileLock, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, err
	}
	return oslock.AcquireRead(lockPath)
}

// TryAcquireReadLock attempts to acquire a shared lock without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when an exclusive holder has it (not an error).
func TryAcquireReadLock(lockPath string) (*FileLock, bool, error) {
	if err := refuseTrackedTree(lockPath); err != nil {
		return nil, false, err
	}
	return oslock.TryAcquireRead(lockPath)
}

// HolderNote returns a clause naming the process that holds the lock at lockPath.
// It names the recorded holder's pid, command line and the time it took the lock.
// The pid is the one the caller sees.
// A record from a PID namespace the caller cannot look into yields a clause saying its pid could not be checked.
// A lock file with no record, as a free lock and shared holders leave it, yields a clause saying no holder is recorded.
// So does a record whose process has exited, and that clause names the exited pid.
// A holder is recorded on Linux only.
func HolderNote(lockPath string) string {
	holder, recorded := oslock.ReadHolder(lockPath)
	if !recorded {
		return "no holder is recorded"
	}
	pid, visible := visiblePID(holder)
	if !visible {
		return fmt.Sprintf("the last record names pid %d running `%s`, a pid of another PID namespace that could not be checked", holder.PID, holder.Command)
	}
	if !stillRuns(holder, pid) {
		return fmt.Sprintf("no holder is recorded; the last record names pid %d running `%s`, which has exited", holder.PID, holder.Command)
	}
	return fmt.Sprintf("held by pid %d running `%s` since %s", pid, holder.Command, holder.Since.UTC().Format(time.RFC3339))
}

// RunningHolder returns the process recorded as the holder of the lock at lockPath, by the pid the caller sees.
// The start time tells the process from a later one under the same pid.
// It reports false when no holder is recorded, when the recorded process has exited or when its pid could not be checked.
// A holder is recorded on Linux only.
func RunningHolder(lockPath string) (pid int, startTime string, found bool) {
	holder, recorded := oslock.ReadHolder(lockPath)
	if !recorded {
		return 0, "", false
	}
	pid, visible := visiblePID(holder)
	if !visible || !stillRuns(holder, pid) {
		return 0, "", false
	}
	return pid, holder.StartTime, true
}

// visiblePID returns the pid the caller sees holder's process under.
// It reports false for a process of a PID namespace the caller cannot look into.
func visiblePID(holder oslock.Holder) (int, bool) {
	if namespace, _ := proc.PIDNamespace(); holder.PIDNamespace == "" || holder.PIDNamespace == namespace {
		return holder.PID, true
	}
	pid, found, err := proc.PIDInNamespace(holder.PIDNamespace, holder.PID)
	return pid, err == nil && found
}

// stillRuns reports whether pid, the one the caller sees holder's process under, is still that process.
func stillRuns(holder oslock.Holder, pid int) bool {
	startTime, readable := proc.StartTime(pid)
	reused := readable && holder.StartTime != "" && startTime != holder.StartTime
	return !reused && proc.IsAlive(pid)
}
