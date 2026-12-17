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
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAutonomyButtonWords_DrawsEachLevel pins the word the bar draws for each beam.autonomy level.
// It also pins the word the bar draws for each tenting state.
func TestAutonomyButtonWords_DrawsEachLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		level dobbyengine.AutonomyLevel
		want  string
	}{
		{"Off", dobbyengine.AutonomyOff, "autonomy-off"},
		{"Halts", dobbyengine.AutonomyHalts, "autonomy-halts"},
		{"Full", dobbyengine.AutonomyFull, "autonomy-full"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := autonomyButtonWords[tt.level]; got != tt.want {
				t.Errorf("autonomyButtonWords[%v] = %q; want %q", tt.level, got, tt.want)
			}
		})
	}

	tentingTests := []struct {
		name  string
		state shuttleengine.TentingState
		want  string
	}{
		{"TentingOn", shuttleengine.TentingOn, "tenting-on"},
		{"TentingShim", shuttleengine.TentingShim, "tenting-shim"},
		{"TentingOff", shuttleengine.TentingOff, "tenting-off"},
		{"TentingNotApplicable", shuttleengine.TentingNotApplicable, "tenting-n/a"},
	}
	for _, tt := range tentingTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tentingStateWords[tt.state]; got != tt.want {
				t.Errorf("tentingStateWords[%q] = %q; want %q", tt.state, got, tt.want)
			}
		})
	}
}

// TestRunBarPush_PushesOnItsCadenceAndAtOnceOnASignal drives the push through its cadence and a signal.
// The first run pushes knowing no field.
// While nothing changes the wait doubles from the base up to the ceiling.
// A bar refresh signal runs it at once and returns the wait to the base,
// and a signal within the floor of the previous run waits out the floor.
// A discover signal's write makes the next push know no field, and its removal wakes nothing.
// A session that left and entered again between two wakes holds no pushed state,
// and a session entering during a backed-off wait is pushed at once.
// Each session's lines come from its orch directory, and a session with none gets the away word alone.
func TestRunBarPush_PushesOnItsCadenceAndAtOnceOnASignal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		autonomy := reedengine.AutonomyButtonHalts
		sources := barSources{
			sync:    func(hubPath string, _ time.Time) string { return "sync of " + hubPath },
			farm:    func(hubPath string, _ time.Time) string { return "farm of " + hubPath },
			tenting: func(hubPath string) string { return "tenting of " + hubPath },
			slack: func(orchDir string) string {
				if orchDir == "" {
					return "away-off"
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
		autonomy = reedengine.AutonomyButtonFull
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

		halts := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Tenting: "tenting of /hub", Sessions: map[string]reedengine.SessionBarState{
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyButtonHalts},
			"task-a":   {Slack: "away-off"},
		}}
		full := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Tenting: "tenting of /hub", Sessions: map[string]reedengine.SessionBarState{
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyButtonFull},
			"task-a":   {Slack: "away-off"},
		}}
		withBeam := reedengine.BarState{Sync: "sync of /hub", Farm: "farm of /hub", Tenting: "tenting of /hub", Sessions: map[string]reedengine.SessionBarState{
			"beam-b":   {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyButtonFull},
			"loomyard": {Slack: "slack-on away-off", Autonomy: reedengine.AutonomyButtonFull},
			"task-a":   {Slack: "away-off"},
		}}
		both := []string{"loomyard", "task-a"}
		want := []pushCall{
			{at: 0, knew: false, next: halts},
			{at: 5 * time.Second, knew: true, held: both, next: halts},
			{at: 15 * time.Second, knew: true, held: both, next: halts},
			{at: 16 * time.Second, knew: true, held: both, next: full},
			{at: 21 * time.Second, knew: true, held: both, next: full},
			{at: 22 * time.Second, knew: true, held: both, next: full},
			{at: 23 * time.Second, knew: false, next: full},
			{at: 24500 * time.Millisecond, knew: true, held: []string{"loomyard"}, next: full},
			{at: 30 * time.Second, knew: true, held: both, next: withBeam},
		}
		if diff := cmp.Diff(want, calls, cmp.AllowUnexported(pushCall{})); diff != "" {
			t.Errorf("runBarPush pushes mismatch (-want +got):\n%s", diff)
		}
	})
}
