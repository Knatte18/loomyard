// drivewait.go holds the driver's wait at a network stop.
// It keeps the wait record a waiting driver writes, the record's reader, and the wait itself before a re-step.

package sheddriver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// DriveWait records that a driver is waiting out a network failure.
// It stands from the first wait of a network stop and across the re-steps between its waits.
// The driver removes it when it settles a stop that is no network failure, and when it ends.
type DriveWait struct {
	// Producer is the row the run stopped at.
	Producer string `json:"producer"`
	// Class is the transient class of the failure.
	Class string `json:"class"`
	// Since is when the first wait started.
	Since time.Time `json:"since"`
}

// driveWaitLock returns the lock path guarding the wait record at recordPath.
func driveWaitLock(recordPath string) string {
	return recordPath + ".lock"
}

// ReadDriveWait reads the wait record at recordPath and whether a driver still holds the lock at driverLockPath.
// standing is true while the record exists, and driverGone is true when it stands with the lock free: its driver died.
// A missing record reads as not standing, and a record that does not read or decode returns its error.
// The lock is only probed, by a non-blocking shared try released at once.
func ReadDriveWait(recordPath, driverLockPath string) (wait DriveWait, standing, driverGone bool, err error) {
	// The lock is probed before the record is read: a driver removes its record before it releases the lock,
	// so a free lock never pairs with the record of a driver that ended on its own.
	free, err := driverLockFree(driverLockPath)
	if err != nil {
		return DriveWait{}, false, false, err
	}
	wait, standing, err = state.ReadJSON[DriveWait](recordPath, driveWaitLock(recordPath))
	if err != nil {
		return DriveWait{}, false, false, fmt.Errorf("sheddriver: read the wait record %s: %w", recordPath, err)
	}
	return wait, standing, standing && free, nil
}

// driverLockFree reports whether no process holds the driver lock at path.
// A lock whose directory does not exist was never taken.
func driverLockFree(path string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	probe, free, err := lock.TryAcquireReadLock(path)
	if err != nil {
		return false, fmt.Errorf("sheddriver: probe the driver lock %s: %w", path, err)
	}
	if !free {
		return false, nil
	}
	if err := probe.Release(); err != nil {
		return false, fmt.Errorf("sheddriver: release the driver lock probe %s: %w", path, err)
	}
	return true, nil
}

// noteWait writes the wait record for a wait at the network stop, keeping the first wait's start time.
// A failed write is logged and the driver waits all the same.
func (d *goDriver) noteWait(stop Stop) {
	if d.deps.WaitRecordPath == "" {
		return
	}
	if d.waitSince.IsZero() {
		d.waitSince = d.deps.Now()
	}
	record := DriveWait{Producer: stop.CurrentProducer, Class: stop.Transient, Since: d.waitSince}
	if err := state.WriteJSON(d.deps.WaitRecordPath, driveWaitLock(d.deps.WaitRecordPath), record); err != nil {
		logger.Warn("sheddriver: drive: writing the wait record failed", "run", d.deps.RunID, "error", err)
	}
}

// endWait removes the wait record this driver wrote, and does nothing when it keeps none.
func (d *goDriver) endWait() {
	if d.waitSince.IsZero() {
		return
	}
	d.waitSince = time.Time{}
	d.removeWaitRecord()
}

// removeWaitRecord removes whatever record stands at the wait record's path, an absent one ignored.
func (d *goDriver) removeWaitRecord() {
	if d.deps.WaitRecordPath == "" {
		return
	}
	if err := os.Remove(d.deps.WaitRecordPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("sheddriver: drive: removing the wait record failed", "run", d.deps.RunID, "error", err)
	}
}

// wait waits delay before a re-step through the Wait seam, or on the real clock when it is unwired.
// A context that ends first returns its error.
func (d *goDriver) wait(ctx context.Context, delay time.Duration) error {
	logger.Info("sheddriver: drive: waiting for the remote before a re-step", "run", d.deps.RunID, "delay", delay)
	if d.deps.Wait != nil {
		return d.deps.Wait(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
