// pausestall.go reads the stall of a run that a pause lym set on its own judgment covers.
// No one chose such a pause, so the stall watch chases it once it stands, where any other pause holds the run quiet.

package dobbyengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// pauseReasonMax is the most characters of a pause's reason a pause stall names.
// The reason ends in its way forward, so the cut is past the length of the reasons lym writes.
const pauseReasonMax = 600

// readPauseStall returns the stall of the run that pause covers at now, and whether one stands.
// Only a pause that lym alone set opens one, read from pause's lym reason.
// It opens once the pause has stood the run notices' quiet window of awake time; a zero quiet window opens none.
// It carries over the recorded stall of its key; a new one takes the place child stands at and begins now.
func (d *daemon) readPauseStall(now time.Time, child ChildReading, pause pauserecord.Coverage, recorded []StallState, sleeps []pauserecord.Interval) (StallState, bool) {
	quiet := d.deps.RunNotices.Quiet
	if pause.LymReason == "" || quiet == 0 || pauserecord.AwakeSince(pause.Entry.PausedAt, now, sleeps) < quiet {
		return StallState{}, false
	}
	stall := StallState{
		Key: fmt.Sprintf("pause-%d", pause.Entry.PausedAt.Unix()), Kind: stallKindPause, Row: child.CurrentProducer,
		Place: stallPlace(child), Since: now,
	}
	if i := slices.IndexFunc(recorded, func(held StallState) bool { return held.Kind == stallKindPause && held.Key == stall.Key }); i >= 0 {
		// Another pause over the run held it; the lym pause stands alone again.
		stall = liftStall(recorded[i], now)
	}
	stall.detail = fmt.Sprintf("paused by lym since %s: %s",
		pause.Entry.PausedAt.UTC().Format(time.RFC3339), oneLineCut(pause.LymReason, pauseReasonMax))
	return stall, true
}
