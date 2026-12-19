// relayrules_test.go tables the relay's lock wait, the judgement of its first read and the choice of channels it ensures.

package slackengine

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRelayRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("LockWait", func(t *testing.T) {
		t.Parallel()
		const grace = 250 * time.Millisecond
		tests := []struct {
			name       string
			previous   RelayState
			found      bool
			reexecWait time.Duration
			want       time.Duration
		}{
			{"FreshStartWithNoState", RelayState{}, false, 5 * time.Second, grace},
			{"FreshStartOverAnotherPidsState", RelayState{PID: 8}, true, 5 * time.Second, grace},
			{"ReexecWithAShorterWait", RelayState{PID: 7}, true, 10 * time.Millisecond, grace},
			{"ReexecWithALongerWait", RelayState{PID: 7}, true, 5 * time.Second, 5 * time.Second},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := relayLockWait(tt.previous, tt.found, 7, tt.reexecWait); got != tt.want {
					t.Errorf("relayLockWait(%+v, %v, 7, %v) = %v; want %v", tt.previous, tt.found, tt.reexecWait, got, tt.want)
				}
			})
		}
	})

	t.Run("FirstRead", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name             string
			err              error
			wantAccepted     bool
			wantInStrandPane bool
		}{
			{"ReadPassed", nil, true, false},
			{"AcceptedSentinel", fmt.Errorf("read: %w", errFirstReadAccepted), true, false},
			{"StrandPaneRefusal", fmt.Errorf("read: %w", creelengine.ErrProgramClaimInStrandPane), false, true},
			{"AnotherRefusal", errors.New("creel: no daemon answers"), false, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				accepted, inStrandPane := firstReadOutcome(tt.err)
				if accepted != tt.wantAccepted || inStrandPane != tt.wantInStrandPane {
					t.Errorf("firstReadOutcome(%v) = (%v, %v); want (%v, %v)", tt.err, accepted, inStrandPane, tt.wantAccepted, tt.wantInStrandPane)
				}
			})
		}
	})

	t.Run("ForwardedToEnsure", func(t *testing.T) {
		t.Parallel()
		channels := map[string]ChannelEntry{
			"tst:open:orch":     {ID: "C1"},
			"tst:archived:orch": {ID: "C2", Archived: true},
		}
		beams := []string{"open", "archived", "live"}
		tests := []struct {
			name        string
			orch        string
			wantStep    bool
			wantSlugErr bool
		}{
			{"OpenChannel", "tst:open:orch", false, false},
			{"ArchivedChannel", "tst:archived:orch", true, false},
			{"RetiredBeamsOrch", "tst:retired:orch", false, false},
			{"LiveBeamsOrch", "tst:live:orch", true, false},
			{"PrimesOrch", "tst:orch", true, false},
			{"UnreadableName", "nonsense", true, true},
		}
		var forwarding, wantSteps []string
		for _, tt := range tests {
			forwarding = append(forwarding, tt.orch)
			if tt.wantStep {
				wantSteps = append(wantSteps, tt.orch)
			}
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				steps := forwardedToEnsure(channels, []string{tt.orch}, beams)
				if got := len(steps) == 1; got != tt.wantStep {
					t.Fatalf("forwardedToEnsure(%q) = %+v; want a step: %v", tt.orch, steps, tt.wantStep)
				}
				if tt.wantStep && (steps[0].orch != tt.orch || (steps[0].slugErr != nil) != tt.wantSlugErr) {
					t.Errorf("forwardedToEnsure(%q) = %+v; want that orch with a slug error: %v", tt.orch, steps, tt.wantSlugErr)
				}
			})
		}

		var got []string
		for _, step := range forwardedToEnsure(channels, forwarding, beams) {
			got = append(got, step.orch)
		}
		if !slices.Equal(got, wantSteps) {
			t.Errorf("forwardedToEnsure(%q) orchs = %q; want %q in the forwarding order", forwarding, got, wantSteps)
		}
	})
}
