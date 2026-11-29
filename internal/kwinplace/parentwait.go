// parentwait.go waits for the parent window's placement to finish.

package kwinplace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"time"
)

// The wait re-reads the places file from the floor, doubling to the ceiling while the file is unchanged.
const (
	parentPollFloor   = time.Second
	parentPollCeiling = 8 * time.Second
)

// awaitParent waits until the entry of parent in the places file at placesPath is settled.
// It gives up at deadline or when ctx ends.
// The flow's absent bound is counted from the call.
// It also gives up when the file holds no entry of parent after that bound has passed.
// A parent whose window was never placed has no entry, and none comes.
// It returns nil once the entry is settled, and otherwise why it gave up.
func (f Flow) awaitParent(ctx context.Context, placesPath, parent string, deadline time.Time) error {
	// An unreadable file compares as empty; ReadPlaces below logs why it cannot be read.
	contents := func() []byte {
		data, err := os.ReadFile(placesPath)
		if err != nil {
			return nil
		}
		return data
	}
	absentDeadline := f.now().Add(f.parentAbsentWait)
	wait := parentPollFloor
	previous := contents()
	for {
		entry, found := ReadPlaces(placesPath)[parent]
		if found && entry.Settled() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining := deadline.Sub(f.now())
		if remaining <= 0 {
			return fmt.Errorf("the placement of the window of %q did not finish within %s", parent, f.parentWait)
		}
		if !found {
			absentLeft := absentDeadline.Sub(f.now())
			if absentLeft <= 0 {
				return fmt.Errorf("the places file holds no entry of %q at least %s after the wait began", parent, f.parentAbsentWait)
			}
			remaining = min(remaining, absentLeft)
		}
		f.sleep(ctx, min(wait, remaining))
		current := contents()
		if bytes.Equal(current, previous) {
			wait = min(2*wait, parentPollCeiling)
		} else {
			wait = parentPollFloor
		}
		previous = current
	}
}
