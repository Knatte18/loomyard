// actions_test.go pins what holds the start of the board's next action, and which of those holds the settling too.

package dobbyengine

import (
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestActionStep_HoldsTheStartButSettles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	unreadable := errors.New("unreadable")
	tests := []struct {
		name            string
		hold            func(h *passHarness)
		settleErr       error
		settles, starts int
		// startsAction makes the start return the step of a started action.
		// The tick after it must then settle with no word of the earlier failed re-exec.
		startsAction bool
	}{
		{name: "NothingHoldsAScheduledTick", hold: func(*passHarness) {}, settles: 1, starts: 1},
		{name: "AnAdoptHoldKeepsTheWholeStepBack", hold: func(h *passHarness) { h.d.adoptHolds = true }},
		{name: "APauseOfTheHub", hold: func(h *passHarness) { h.fake.covers[""] = true }, settles: 1},
		{name: "AReplacedBinary", hold: func(h *passHarness) { h.d.deps.BinaryReplaced = func() bool { return true } }, settles: 1},
		{name: "AnOwedCatchUp", hold: func(h *passHarness) { h.d.catchUpOwed = true }, settles: 1},
		{name: "AFailedSettling", hold: func(*passHarness) {}, settleErr: unreadable, settles: 1},
		{name: "AReexecThatFailedBeforeTheStart", hold: func(h *passHarness) { h.d.reexecFailed, h.d.reexecFailedSinceAction = true, true }, settles: 1, starts: 1, startsAction: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t)
			settles, starts := 0, 0
			toldFailed := false
			h.d.deps.Actions = ActionDeps{
				SettleRunning: func(_ time.Time, reexecFailed bool) (ActionStep, error) {
					settles++
					toldFailed = reexecFailed
					return ActionStep{}, tt.settleErr
				},
				StartNext: func(time.Time) (ActionStep, error) {
					starts++
					if tt.startsAction {
						return ActionStep{Slug: "ship", Event: hubevents.KindActionStart}, nil
					}
					return ActionStep{}, nil
				},
			}
			tt.hold(h)
			h.tick(true)
			if settles != tt.settles || starts != tt.starts {
				t.Errorf("settled %d times and started %d times; want %d and %d", settles, starts, tt.settles, tt.starts)
			}
			if !tt.startsAction {
				return
			}
			h.tick(true)
			if toldFailed {
				t.Error("the settling of the new action was told of a re-exec that failed before its start")
			}
		})
	}
}
