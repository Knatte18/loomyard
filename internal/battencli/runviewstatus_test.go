// runviewstatus_test.go pins what a run's dobby view reads from its status, pause coverage and receiving orch.

package battencli

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatusRunView(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const history = `"error":"waits on the child","history":[{"producer":"Seed-Child","outcome":"done"},{"producer":"Run-Shed","outcome":"stuck","repeats":2}]`
	// timed is a running status whose newest history entry carries the given time keys.
	timed := func(times string) string {
		return `{"state":"running","current_producer":"Run-Shed","error":"waits on the child",` +
			`"history":[{"producer":"Seed-Child","outcome":"done"},{"producer":"Run-Shed","outcome":"stuck","repeats":2,` + times + `}]}`
	}
	at := func(hour, minute int) time.Time { return time.Date(2026, 11, 15, hour, minute, 0, 0, time.UTC) }
	now := at(12, 0)
	// told is the view every status of these rows carries, with change applied.
	told := func(state string, change dobbyengine.RunView) dobbyengine.RunView {
		change.Slug, change.State, change.Producer = "subject", state, "Run-Shed"
		change.HistoryLen, change.LastRepeats, change.Error = 2, 2, "waits on the child"
		return change
	}
	tests := []struct {
		name   string
		status string
		pauses pauserecord.Record
		// receiver is the orch the run's notices go to, empty for one that does not resolve.
		receiver string
		want     dobbyengine.RunView
	}{
		{name: "CoveredByAHoldReadsThePauseTimeTheHoldTheLastLiftAndTheNewestFoldedCall",
			status: timed(`"at":"2026-11-15T08:00:00Z","last_at":"2026-11-15T08:30:00Z"`),
			pauses: pauserecord.Record{
				Live:    []pauserecord.Entry{{Scope: "subject", PausedAt: at(9, 0), HoldReason: "waits on review"}},
				Resumed: []pauserecord.Entry{{Scope: "subject", PausedAt: at(6, 0), ResumedAt: at(7, 0), HoldReason: "waited once"}},
			},
			want: told("running", dobbyengine.RunView{Covered: true, PausedSince: at(9, 0), PauseHold: true, HoldLiftedAt: at(7, 0), StoppedAt: at(8, 30)})},
		{name: "NewestEntryWithNoFoldedCallReadsItsOwnTime", status: timed(`"at":"2026-11-15T08:00:00Z"`),
			want: told("running", dobbyengine.RunView{StoppedAt: at(8, 0)})},
		{name: "NewestEntryWhoseTimeDoesNotParseReadsNone", status: timed(`"at":"yesterday"`),
			want: told("running", dobbyengine.RunView{})},
		{name: "FailedOnAPauseRefusalReadsOne", status: `{"state":"failed","current_producer":"Run-Shed",` + history + `,"refusal":"pause"}`,
			want: told("failed", dobbyengine.RunView{PauseRefusal: true})},
		{name: "FailedWithNoRefusalReadsNone", status: `{"state":"failed","current_producer":"Run-Shed",` + history + `}`,
			want: told("failed", dobbyengine.RunView{})},
		{name: "APauseIntentOfTheReceivingOrchReadsAsked", status: `{"state":"running","current_producer":"Run-Shed",` + history + `,"pause_intent":{"by":"ly:orch"}}`,
			receiver: "ly:orch", want: told("running", dobbyengine.RunView{Pause: dobbyengine.PauseAsked})},
		{name: "APauseIntentOfAnotherOrchReadsOther", status: `{"state":"running","current_producer":"Run-Shed",` + history + `,"pause_intent":{"by":"ly:orch"}}`,
			receiver: "ly:my-beam:orch", want: told("running", dobbyengine.RunView{Pause: dobbyengine.PauseOther})},
		{name: "APauseIntentOfABareOrchReadsOther", status: `{"state":"running","current_producer":"Run-Shed",` + history + `,"pause_intent":{"by":"orch"}}`,
			receiver: "ly:orch", want: told("running", dobbyengine.RunView{Pause: dobbyengine.PauseOther})},
		{name: "AnOrchsPauseBeforeAnUnreadReceiverReadsOther", status: `{"state":"running","current_producer":"Run-Shed",` + history + `,"pause_intent":{"by":"ly:orch"}}`,
			want: told("running", dobbyengine.RunView{Pause: dobbyengine.PauseOther})},
		{name: "APauseIntentOfTheOperatorReadsOther", status: `{"state":"running","current_producer":"Run-Shed",` + history + `,"pause_intent":{"by":"operator"}}`,
			want: told("running", dobbyengine.RunView{Pause: dobbyengine.PauseOther})},
		{name: "ARequestedPauseOfABeamsOrchReadsAsked", status: `{"state":"paused","current_producer":"Run-Shed",` + history + `,"pause_reason":"pause requested by ly:my-beam:orch-2"}`,
			receiver: "ly:my-beam:orch-2", want: told("paused", dobbyengine.RunView{Pause: dobbyengine.PauseAsked})},
		{name: "APauseWithNoLabelReadsOther", status: `{"state":"paused","current_producer":"Run-Shed",` + history + `,"pause_reason":"pause requested"}`,
			want: told("paused", dobbyengine.RunView{Pause: dobbyengine.PauseOther})},
		{name: "AnEmptyHistoryReadsNoRepeatsAndNoStop", status: `{"state":"running","current_producer":"Plan"}`,
			want: dobbyengine.RunView{Slug: "subject", State: "running", Producer: "Plan"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			status, err := shedengine.ParseStatusTolerant([]byte(tt.status))
			if err != nil {
				t.Fatalf("ParseStatusTolerant(%s) error = %v; want nil", tt.status, err)
			}

			got := statusRunView("subject", status, tt.pauses.CoverageOf("subject", now), func() string { return tt.receiver })

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("statusRunView() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
