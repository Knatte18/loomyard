// runviewstatus_test.go pins what a run's dobby view reads from its batten status and its pause coverage alone.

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
		want   dobbyengine.RunView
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

			got := statusRunView("subject", status, tt.pauses.CoverageOf("subject", now))

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("statusRunView() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
