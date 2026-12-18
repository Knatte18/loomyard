// driveverb.go runs a recipe's drive verb under its driver lock,
// so a second driver never stacks on a run and the lock is released exactly once.

package sheddriver

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/output"
)

// DriveLock names the driver lock a recipe's drive verb holds, and what it says when another driver holds it.
type DriveLock struct {
	// Path is the driver lock file.
	Path string
	// Stale are the files removed once the lock is held, an absent one ignored.
	Stale []string
	// Refusal is the refusal printed when another driver holds the lock.
	Refusal string
	// RefusalExit is the exit code of that refusal, 1 when zero.
	// A caller that reads exit codes tells by it a run another driver settles from a pass that failed.
	RefusalExit int
	// RetryClause ends the way forward of every transient failure, naming what the operator re-runs.
	RetryClause string
}

// DriveVerb runs a driver under its driver lock and returns the exit code.
// It waits lock.ProbeGrace for the lock and refuses with the lock's refusal exit when another driver still holds it,
// so a second driver never stacks and a momentary probe never refuses one.
// With the lock held it removes each stale file, ignoring an absent one, and calls run.
// run receives release, which lets a hand-over free the lock early.
// The lock is released exactly once, whether run released it early or not, and a panic of run releases it too.
// run returns the fields of the success envelope; a recipe whose verb prints its own envelope reuses the lock handling.
func DriveVerb(out io.Writer, driveLock DriveLock, run func(release func() error) (map[string]any, error)) int {
	transient := "; way forward: transient, " + driveLock.RetryClause
	if err := os.MkdirAll(filepath.Dir(driveLock.Path), 0o755); err != nil {
		return output.Err(out, "sheddriver: drive: create the driver lock directory: "+err.Error()+transient)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(driveLock.Path, lock.ProbeGrace)
	if err != nil {
		return output.Err(out, "sheddriver: drive: take the driver lock: "+err.Error()+transient)
	}
	if !acquired {
		code := output.Err(out, driveLock.Refusal)
		if driveLock.RefusalExit != 0 {
			return driveLock.RefusalExit
		}
		return code
	}
	released := false
	release := func() error {
		if released {
			return nil
		}
		released = true
		return held.Release()
	}
	// A driver run inside a longer-lived process, as a dobby's pass is, must not keep the run locked past a panic.
	defer func() { _ = release() }()

	for _, path := range driveLock.Stale {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = release()
			return output.Err(out, "sheddriver: drive: remove the stale file "+path+": "+err.Error()+transient)
		}
	}

	fields, runErr := run(release)
	releaseErr := release()
	switch {
	case runErr != nil:
		return output.Err(out, runErr.Error())
	case releaseErr != nil:
		return output.Err(out, "sheddriver: drive: release the driver lock: "+releaseErr.Error())
	}
	return output.Ok(out, fields)
}
