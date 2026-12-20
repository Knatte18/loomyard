// cadencerules_test.go tables the pure cadence rules.
// They cover notices, reminders, report flushes, kept pairs and the loop's idle backoff.

package dobbyengine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCadenceRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }

	t.Run("apiErrorDue", func(t *testing.T) {
		t.Parallel()
		revived := func(key string, revives int) RunNoticeState {
			return RunNoticeState{APIReviveKey: key, APIRevives: revives, APIReviveStatusTime: ago(30)}
		}
		tests := []struct {
			name                   string
			memory                 RunNoticeState
			statusTime             time.Time
			wantNotice, wantRevive bool
			wantRevives            int
		}{
			{"FirstSightRevivesUnnoticed", RunNoticeState{}, ago(30), false, true, 1},
			{"SameEpisodeAfterItsReviveIsNoticed", revived("e2", 1), ago(30), true, false, 1},
			{"ThirdReviveInARowIsNoticed", revived("e1", 2), ago(30), true, true, 3},
			{"StatusWriteSinceResetsTheCount", revived("e1", 2), ago(10), false, true, 1},
		}
		for _, tt := range tests {
			next, notice, revive := apiErrorDue(tt.memory, "e2", tt.statusTime)
			if notice != tt.wantNotice || revive != tt.wantRevive || next.APIRevives != tt.wantRevives || next.APIReviveKey != "e2" {
				t.Errorf("%s: apiErrorDue() = %+v, %t, %t; want %d revives of e2, %t, %t",
					tt.name, next, notice, revive, tt.wantRevives, tt.wantNotice, tt.wantRevive)
			}
		}
	})

	t.Run("waitCheckDue", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			last time.Time
			want bool
		}{
			{"NoCheckYet", time.Time{}, true},
			{"WithinTheMinute", now.Add(-50 * time.Second), false},
			{"AMinuteOn", ago(1), true},
		}
		for _, tt := range tests {
			if got := waitCheckDue(now, tt.last); got != tt.want {
				t.Errorf("%s: waitCheckDue() = %t; want %t", tt.name, got, tt.want)
			}
		}
	})

	t.Run("waitRemindersDue", func(t *testing.T) {
		t.Parallel()
		waits := map[string]OperatorWaitState{
			"young": {Since: ago(29)}, "due": {Since: ago(30)}, "reminded": {Since: ago(45)}, "again": {Since: ago(65)},
		}
		last := map[string]time.Time{"reminded": ago(15), "again": ago(30)}

		got := waitRemindersDue(now, 30*time.Minute, waits, last)

		if want := []string{"again", "due"}; !slices.Equal(got, want) {
			t.Errorf("waitRemindersDue() = %v; want %v", got, want)
		}
	})

	t.Run("knockOffRemindersDue", func(t *testing.T) {
		t.Parallel()
		posts := map[string][]openKnockOff{
			"b": {{kind: "held", at: ago(45)}},
			"a": {{kind: "held", key: "young", at: ago(29)}, {kind: "held", key: "reminded", at: ago(45)}, {kind: "held", key: "again", at: ago(65)}},
		}
		last := map[string]time.Time{"a|held|reminded": ago(15), "a|held|again": ago(30)}

		got := knockOffRemindersDue(now, 30*time.Minute, posts, last)

		if want := []string{"a|held|again", "b|held|"}; !slices.Equal(got, want) {
			t.Errorf("knockOffRemindersDue() = %v; want %v", got, want)
		}
	})

	t.Run("reportDue", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			flushed time.Time
			want    bool
		}{
			{"BeforeTheInterval", ago(59), false},
			{"AtTheInterval", ago(60), true},
		}
		for _, tt := range tests {
			if got := reportDue(now, ReportMark{Flushed: tt.flushed}, 60); got != tt.want {
				t.Errorf("%s: reportDue() = %t; want %t", tt.name, got, tt.want)
			}
		}
	})

	t.Run("advanceReportMark", func(t *testing.T) {
		t.Parallel()
		mark := ReportMark{Since: ago(600), Flushed: ago(60), Reported: []string{"gone", "kept"}}

		got := advanceReportMark(mark, []string{"new"}, map[string]bool{"kept": true, "new": true}, now)

		want := ReportMark{Since: ago(600), Flushed: now, Reported: []string{"kept", "new"}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("advanceReportMark() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("batchedClass", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, class, batched string
			want                 bool
		}{
			{"EmptyListBatchesNothing", "landing", "", false},
			{"Listed", "landing", "landing", true},
			{"ListedAmongOthers", "lym-settle", "run-notice, lym-settle", true},
			{"NotListed", "run-notice", "landing", false},
		}
		for _, tt := range tests {
			if got := batchedClass(tt.class, tt.batched); got != tt.want {
				t.Errorf("%s: batchedClass(%q, %q) = %t; want %t", tt.name, tt.class, tt.batched, got, tt.want)
			}
		}
	})

	t.Run("nextWait", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name           string
			current        time.Duration
			inFlight, woke bool
			want           time.Duration
		}{
			{"IdleDoubles", 10 * time.Second, false, false, 20 * time.Second},
			{"IdleStopsAtTheCeiling", 40 * time.Second, false, false, time.Minute},
			{"IdleStaysAtTheCeiling", time.Minute, false, false, time.Minute},
			{"AWakeResetsToTheProbeInterval", 40 * time.Second, false, true, 0},
			{"InFlightKeepsTheProbeInterval", 40 * time.Second, true, false, 0},
		}
		for _, tt := range tests {
			if got := nextWait(tt.current, tt.inFlight, tt.woke); got != tt.want {
				t.Errorf("%s: nextWait(%v, %v, %v) = %v; want %v", tt.name, tt.current, tt.inFlight, tt.woke, got, tt.want)
			}
		}
	})

	t.Run("keptPairsNotice", func(t *testing.T) {
		t.Parallel()
		since := cancelledRun("since", true)
		since.KeptSince = ago(60)
		gone := cancelledRun("gone", true)
		gone.PairPresent = false

		got := keptPairsNotice("prime", []RunView{since, cancelledRun("undated", true), gone, cancelledRun("removed", false), runningRun("running")})

		for _, named := range []string{"since (kept since 2026-11-10T11:00:00Z)", "undated"} {
			if !strings.Contains(got, named) {
				t.Errorf("keptPairsNotice() = %q; want it to name %q", got, named)
			}
		}
		for _, left := range []string{"gone", "removed", "running"} {
			if strings.Contains(got, left) {
				t.Errorf("keptPairsNotice() = %q; want %q left out", got, left)
			}
		}
		if none := keptPairsNotice("prime", []RunView{gone}); none != "" {
			t.Errorf("keptPairsNotice() with no kept pair = %q; want empty", none)
		}
	})
}
