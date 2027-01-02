// heldlocks.go finds the locks of a hub that were taken for a short step and have been held for long.
// It also implements the prime dobby's watch, which tells the orch once of each and ends no holder.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// longHoldAfter is how long the machine is awake under a hold before a lock meant to be held briefly counts as held long.
const longHoldAfter = 10 * time.Minute

// LongHeldLock is a lock meant to be held briefly that a running process has held for long.
type LongHeldLock struct {
	lock.HeldLock
	// Line says in words which lock it is, who holds it, for how long, and who waits.
	Line string `json:"line"`
}

// LongHeldLocks returns the locks below dir that are held long at now, oldest first.
// The time in sleeps does not count as held.
func LongHeldLocks(dir string, sleeps []pauserecord.Interval, now time.Time) ([]LongHeldLock, error) {
	held, err := lock.BriefLocksBelow(dir)
	if err != nil {
		return nil, err
	}
	var long []LongHeldLock
	for _, hold := range held {
		if awake := pauserecord.AwakeSince(hold.Since, now, sleeps); awake >= longHoldAfter {
			long = append(long, LongHeldLock{HeldLock: hold, Line: longHoldLine(hold, awake)})
		}
	}
	return long, nil
}

// longHoldLine returns the line about hold, which has lasted for the time awake.
func longHoldLine(hold lock.HeldLock, awake time.Duration) string {
	waiting := "no process is seen waiting for it"
	if len(hold.Waiters) > 0 {
		var waiters []string
		for _, waiter := range hold.Waiters {
			waiters = append(waiters, processText(waiter))
		}
		waiting = "waiting for it: " + strings.Join(waiters, ", ")
	}
	return fmt.Sprintf("the lock %s has been held for %s, since %s, by %s; %s",
		hold.Path, durfmt.FormatTwoUnits(awake), hold.Since.UTC().Format(time.RFC3339), processText(hold.Holder), waiting)
}

// processText returns the words that name process in a line.
func processText(process lock.Process) string {
	return fmt.Sprintf("pid %d running `%s`", process.PID, process.Command)
}

// watchHeldLocks tells the orch of each lock below Deps.LockDir that is held long, once for each hold.
// It reads on a probe tick alone, and only on a dobby told Deps.LockDir.
// A line that could not be sent is tried again at the next probe.
func (d *daemon) watchHeldLocks(ctx context.Context, now time.Time) error {
	if d.deps.LockDir == "" || !d.probeDue {
		return nil
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	held, err := LongHeldLocks(d.deps.LockDir, current.Sleeps, now)
	if err != nil {
		return err
	}
	var told []ToldLock
	for _, hold := range held {
		key := ToldLock{Path: hold.Path, PID: hold.Holder.PID, Since: hold.Since}
		if slices.ContainsFunc(current.LocksTold, key.sameHold) || d.tellHeldLock(ctx, now, hold) {
			told = append(told, key)
		}
	}
	told = append(told, unreadToldLocks(current.LocksTold, held)...)
	if slices.EqualFunc(told, current.LocksTold, ToldLock.sameHold) {
		return nil
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.LocksTold = told
		return nil
	})
}

// sameHold reports whether both name one hold.
func (t ToldLock) sameHold(other ToldLock) bool {
	// A time read back from JSON carries no time zone pointer of the one it was written with.
	return t.Path == other.Path && t.PID == other.PID && t.Since.Equal(other.Since)
}

// unreadToldLocks returns the told holds that held lacks and whose lock file still names the same running process.
// One reading of the kernel's lock table can miss a lock that stays held.
func unreadToldLocks(told []ToldLock, held []LongHeldLock) []ToldLock {
	var unread []ToldLock
	for _, earlier := range told {
		if slices.ContainsFunc(held, func(hold LongHeldLock) bool { return hold.Path == earlier.Path }) {
			continue
		}
		if pid, _, found := lock.RunningHolder(earlier.Path); found && pid == earlier.PID {
			unread = append(unread, earlier)
		}
	}
	return unread
}

// tellHeldLock tells the orch of hold and reports whether the line went out.
func (d *daemon) tellHeldLock(ctx context.Context, now time.Time, hold LongHeldLock) bool {
	line := "[lock held] " + hold.Line
	if !d.post(ctx, line+"; way forward: find out from its command and its log whether the holder still works, "+
		"and when it hangs, ask the operator whether to end it; nothing ends it by itself, and `lym beam status` shows the lock while it is held") {
		return false
	}
	d.logLine(now, line+"; told the orch")
	return true
}
