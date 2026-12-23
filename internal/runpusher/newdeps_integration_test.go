// newdeps_integration_test.go drives the wait NewDeps fills.

package runpusher

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewDeps_WaitWakesOnAPushNowMarkOrAMilestone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	write := func(t *testing.T, deps Deps, entry pushledger.Entry) {
		t.Helper()
		err := pushledger.Update(deps.HubPath, deps.Key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
			return entry, true, nil
		})
		if err != nil {
			t.Fatalf("write the ledger entry: %v", err)
		}
	}
	tests := []struct {
		name string
		wake func(t *testing.T, deps Deps)
	}{
		{name: "APushNowMark", wake: func(t *testing.T, deps Deps) {
			write(t, deps, pushledger.Entry{FirstOwed: time.Now(), PushNow: true})
		}},
		{name: "AMilestoneOfTheHub", wake: func(t *testing.T, deps Deps) {
			if err := pushledger.MarkMilestone(deps.HubPath, time.Now()); err != nil {
				t.Fatalf("MarkMilestone() = %v; want nil", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := NewDeps(t.Context(), pairTargetIn(t), fabricengine.PushTiming{})
			write(t, deps, pushledger.Entry{FirstOwed: time.Now()})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- deps.Wait(ctx, time.Hour, nil) }()

			write(t, deps, pushledger.Entry{FirstOwed: time.Now(), IntervalS: 120})
			// Longer than the wake floor, so a wake on the unmarked write would have ended the wait by now.
			select {
			case err := <-done:
				t.Fatalf("Wait() = %v after a write with no mark; want it still waiting", err)
			case <-time.After(markWakeFloor + markWakeFloor/2):
			}

			tt.wake(t, deps)
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Wait() = %v after the wake; want nil", err)
				}
			case <-time.After(time.Minute):
				t.Fatal("Wait() did not return after the wake")
			}
		})
	}
}
