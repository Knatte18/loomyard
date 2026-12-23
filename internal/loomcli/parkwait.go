// parkwait.go holds the wait `lym loom start` and `lym loom resume` make for a run's driver to park,
// and the answer both give while a Go driver waits out a network failure.
// It also holds how long the calling role's waits last, a plan check's wait for a gate slot included.

package loomcli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// parkWaitBase and parkWaitCeiling bound one pause of the park wait:
// the first pause is the base, and each later one doubles up to the ceiling.
const (
	parkWaitBase    = time.Second
	parkWaitCeiling = 8 * time.Second
)

// parkWaitSeams holds what the park wait reads: its cap, its clock and its pause.
// The zero value waits not at all, so a verb refuses at once.
type parkWaitSeams struct {
	// cap resolves the longest the wait lasts, the keep-warm cap of the caller's role.
	cap func() time.Duration
	// now is the clock the cap is judged against.
	now func() time.Time
	// sleep pauses d, returning early with ctx's error when ctx ends.
	sleep func(ctx context.Context, d time.Duration) error
}

// parkWaiter is one verb call's wait for the run's driver to park.
// A verb's attempt asks it whether it may wait instead of refusing,
// and the verb pauses through it, with the bootstrap lock released, before the next attempt.
// A nil parkWaiter waits not at all.
type parkWaiter struct {
	seams parkWaitSeams
	// noWait is set by --no-wait, by seams with no cap, and by a pause that ctx cut short.
	noWait bool
	// deadline is when the wait ends, zero until an attempt first asks to wait.
	deadline time.Time
	// pause is the length of the next pause.
	pause time.Duration
}

// callerWaitCap is the keep-warm cap of the calling strand's role.
// It bounds a wait the calling agent blocks on, such as the park wait.
// It is zero for a role whose engine keeps nothing warm.
// A caller that is no strand, such as the operator's shell, gets the resolver's fallback cap, logged at Debug.
func (c *loomCLI) callerWaitCap() time.Duration {
	answer := shuttleengines.KeepWarm(fabricengine.ConfigDirs(c.location), os.Getenv(agentname.StrandNameEnv))
	if answer.Fallback != nil {
		logger.Debug("loom: the verb's wait takes the fallback keep-warm cap", "cap", answer.Cap, "cause", answer.Fallback)
	}
	return answer.Cap
}

// planSlotWait returns how long one type load of a plan check waits for a gate slot, a duration above zero.
// It is the keep-warm cap of the calling strand's role, or the default await cap where that role has none.
func (c *loomCLI) planSlotWait() time.Duration {
	if waitCap := c.callerWaitCap(); waitCap > 0 {
		return waitCap
	}
	return shuttleengine.DefaultAwaitCap
}

// sharedPlanSlotWait returns how long the next type load of one verb call waits for a gate slot.
// The first call starts a budget of one such wait.
// Each later call returns what is left of that budget, never less than a second, so a free slot is still taken.
func (c *loomCLI) sharedPlanSlotWait() time.Duration {
	if c.planSlotDeadline.IsZero() {
		c.planSlotDeadline = time.Now().Add(c.planSlotWait())
	}
	return max(time.Until(c.planSlotDeadline).Round(time.Second), time.Second)
}

// newParkWaiter returns the wait of one verb call over seams; noWait makes every attempt refuse at once.
func newParkWaiter(seams parkWaitSeams, noWait bool) *parkWaiter {
	return &parkWaiter{seams: seams, noWait: noWait || seams.cap == nil, pause: parkWaitBase}
}

// mayWait reports whether an attempt whose driver has not parked may wait for the park instead of refusing.
// The first call resolves the cap and starts the wait,
// so a call whose driver is parked or absent resolves no cap.
func (w *parkWaiter) mayWait() bool {
	if w == nil || w.noWait {
		return false
	}
	if w.deadline.IsZero() {
		w.deadline = w.seams.now().Add(w.seams.cap())
	}
	return w.seams.now().Before(w.deadline)
}

// pauseBeforeRetry pauses before the next attempt for the current pause, cut to what is left of the cap,
// and doubles the pause after it up to parkWaitCeiling.
// A pause that ctx cuts short ends the wait, so the next attempt refuses as it would past the cap.
func (w *parkWaiter) pauseBeforeRetry(ctx context.Context) {
	var d time.Duration
	d, w.pause = loomcore.ParkPause(w.pause, w.deadline.Sub(w.seams.now()), parkWaitCeiling)
	if err := w.seams.sleep(ctx, d); err != nil {
		w.noWait = true
	}
}

// drivingDriverWait returns the wait record of a Go driver that holds its driver lock and waits out a network failure.
// It reports false when driverLockHeld is false or no record stands for a live driver.
// A record that does not read is warned and read as none, so the verb goes on as it would without one.
func (c *loomCLI) drivingDriverWait(driverLockHeld bool) (sheddriver.DriveWait, bool) {
	if !driverLockHeld {
		return sheddriver.DriveWait{}, false
	}
	wait, standing, driverGone, err := sheddriver.ReadDriveWait(shedrun.DriveWaitRecord(c.location, c.runID), shedrun.DriverLock(c.location, c.runID))
	if err != nil {
		logger.Warn("loom: the driver's wait record is unreadable; reading the driver as not waiting", "cause", err)
		return sheddriver.DriveWait{}, false
	}
	return wait, standing && !driverGone
}

// drivingMessage answers a verb called while the run's Go driver waits out the network failure wait records.
// The driver steps again once the wait ends; outcome says what the verb did about it.
func drivingMessage(wait sheddriver.DriveWait, outcome string) string {
	return fmt.Sprintf("the run's Go driver drives the run: it waits out a %s failure at %s since %s and steps again once the wait ends; %s",
		wait.Class, wait.Producer, wait.Since.UTC().Format(time.RFC3339), outcome)
}
