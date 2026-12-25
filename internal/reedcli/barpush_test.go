// barpush_test.go drives the watchdog's bar push on a fake clock.
// Its sources are stand-ins, its push records each call and its signal watch is a channel the test feeds.

package reedcli

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyStateWords_TellTheLevelAndWhereItComesFrom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The bar's auto toggle reads these words.
	tests := []struct {
		name     string
		level    dobbyengine.AutonomyLevel
		worktree string
		from     string
		isPrime  bool
		want     string
	}{
		{"PrimeOff", dobbyengine.AutonomyOff, "main", "main", true, "autonomy-off"},
		{"PrimeOn", dobbyengine.AutonomyOn, "main", "main", true, "autonomy-on"},
		{"BeamOwn", dobbyengine.AutonomyOn, "beam-b", "beam-b", false, "autonomy-on autonomy-beam"},
		{"BeamInherited", dobbyengine.AutonomyOff, "beam-b", "main", false, "autonomy-off autonomy-beam autonomy-inherited"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			state := hubgeom.AutonomyState{
				Reading:  stopclass.Reading{Level: tt.level, Read: true},
				Worktree: tt.worktree, From: tt.from, IsPrime: tt.isPrime,
			}
			if got := autonomyStateWordsOf(state); got != tt.want {
				t.Errorf("autonomyStateWordsOf(%+v) = %q; want %q", state, got, tt.want)
			}
		})
	}
}

func TestRunBarPush_PushesOnItsCadenceAndAtOnceOnASignal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		autonomy := reedengine.AutonomyOffWord
		sources := barSources{
			sync: func(hubPath string, _ time.Time) string { return "sync of " + hubPath },
			farm: func(hubPath string, _ time.Time) string { return "farm of " + hubPath },
			slack: func(orchDir string) string {
				if orchDir == "" {
					return ""
				}
				return "slack-on away-off"
			},
			autonomy: func(orchDir string) string {
				if orchDir == "" {
					return ""
				}
				mu.Lock()
				defer mu.Unlock()
				return autonomy
			},
		}
		// pushCall is one recorded call of the push.
		type pushCall struct {
			at   time.Duration
			knew bool
			// held names the sessions the push is told it set before.
			held []string
			next reedengine.BarState
		}
		var calls []pushCall
		start := time.Now()
		push := func(pushed *reedengine.BarState, next reedengine.BarState) reedengine.BarState {
			mu.Lock()
			defer mu.Unlock()
			var held []string
			if pushed != nil {
				held = slices.Sorted(maps.Keys(pushed.Sessions))
			}
			calls = append(calls, pushCall{at: time.Since(start), knew: pushed != nil, held: held, next: next})
			return next
		}
		events := make(chan fswatch.Event)
		open := func(string, ...string) (<-chan fswatch.Event, func() error, error) {
			return events, func() error { return nil }, nil
		}
		roster := newBarRoster()
		roster.enter("loomyard", "/hub/loomyard")
		roster.enter("task-a", "")
		pusher := barPusher{
			sources: sources,
			push:    push,
			timing:  barPushTiming{Base: 5 * time.Second, Ceiling: 20 * time.Second, Floor: time.Second},
			open:    open,
			now:     time.Now,
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			runBarPush(ctx, "/hub", roster, pusher)
			close(done)
		}()

		// Unchanged runs at 0s, 5s and 15s; the next would come at 35s.
		time.Sleep(16 * time.Second)
		synctest.Wait()
		mu.Lock()
		autonomy = reedengine.AutonomyOnWord
		mu.Unlock()
		// A signal a second after the 15s run runs it at once, at 16s, and the base brings the next to 21s.
		events <- fswatch.Event{Name: reedengine.BarSignalFileName, Op: "write"}
		time.Sleep(5500 * time.Millisecond)
		synctest.Wait()
		// A signal half a second after the 21s run waits out the floor, to 22s.
		events <- fswatch.Event{Name: reedengine.BarSignalFileName, Op: "write"}
		time.Sleep(time.Second)
		synctest.Wait()
		// A cold boot's discover signal half a second after the 22s run pushes everything again, at 23s.
		events <- fswatch.Event{Name: reedengine.DiscoverSignalFileName, Op: "create"}
		time.Sleep(time.Second)
		synctest.Wait()
		// The signal's removal runs nothing, so no push comes before the re-entry's, at 24.5s.
		events <- fswatch.Event{Name: reedengine.DiscoverSignalFileName, Op: "remove"}
		time.Sleep(time.Second)
		synctest.Wait()
		roster.leave("task-a")
		roster.enter("task-a", "")
		// The unchanged run of the re-entry backs the next one off to 34.5s.
		time.Sleep(5500 * time.Millisecond)
		synctest.Wait()
		roster.enter("beam-b", "/hub/beam-b")
		time.Sleep(time.Second)
		synctest.Wait()
		cancel()
		<-done

		off := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Sessions: map[string]reedengine.SessionBarState{
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyOffWord},
			"task-a":   {},
		}}
		on := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Sessions: map[string]reedengine.SessionBarState{
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyOnWord},
			"task-a":   {},
		}}
		withBeam := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Sessions: map[string]reedengine.SessionBarState{
			"beam-b":   {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyOnWord},
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyOnWord},
			"task-a":   {},
		}}
		both := []string{"loomyard", "task-a"}
		want := []pushCall{
			{at: 0, knew: false, next: off},
			{at: 5 * time.Second, knew: true, held: both, next: off},
			{at: 15 * time.Second, knew: true, held: both, next: off},
			{at: 16 * time.Second, knew: true, held: both, next: on},
			{at: 21 * time.Second, knew: true, held: both, next: on},
			{at: 22 * time.Second, knew: true, held: both, next: on},
			{at: 23 * time.Second, knew: false, next: on},
			{at: 24500 * time.Millisecond, knew: true, held: []string{"loomyard"}, next: on},
			{at: 30 * time.Second, knew: true, held: both, next: withBeam},
		}
		if diff := cmp.Diff(want, calls, cmp.AllowUnexported(pushCall{})); diff != "" {
			t.Errorf("runBarPush pushes mismatch (-want +got):\n%s", diff)
		}
	})
}
