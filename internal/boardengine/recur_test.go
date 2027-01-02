// recur_test.go — tests for the recurring notes: the tasks `FileRecurring` files and the writes the recur rule refuses.

package boardengine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recurringNote returns the upsert payload of the recurring note with the given slug and period.
func recurringNote(slug, period string) map[string]any {
	return map[string]any{
		"slug": slug, "title": "Weekly upkeep", "brief": "Upkeep", "body": "Run the upkeep.", "labels": bugLabels,
		"recipe": "darn", "profile": "driver", "recur": period,
	}
}

// choreTypes is testTypes with the built-in chore type, which a loaded board config always holds.
var choreTypes = append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.ChoreType})

// withChoreTypes gives cfg the types a chore needs.
func withChoreTypes(cfg *boardengine.Config) { cfg.Types = choreTypes }

// utc returns the time that text holds, which must be in RFC 3339 format.
func utc(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("time.Parse(%q) = %v", text, err)
	}
	return at
}

func TestFileRecurringFilesOneReleasedTaskPerPeriod(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A step sets the clock to at, writes the payload unless it is nil, and files.
	type step struct {
		at    string
		write map[string]any
		// want is the slug filed, empty for none.
		want string
		// wantText is the chore's line after the step, behind its leading `task, `, unchecked when empty.
		wantText string
	}
	chore := func(period, at string) map[string]any {
		payload := recurringNote("upkeep", period)
		payload["recur_at"] = at
		return payload
	}
	motif := recurringNote("upkeep", "daily")
	motif["recipe"], motif["motif_reason"] = "motif", "needs a new store"
	member := recurringNote("upkeep", "daily")
	member["project"] = "area"
	lean := recurringNote("upkeep", "daily")
	lean["profile"], lean["touches"] = "lean", []string{"upkeep.go"}
	lean["lean_quotes"] = []any{map[string]any{"where": "the upkeep", "what": "Run"}}
	tests := []struct {
		name string
		// steps end with one that files a task.
		steps []step
	}{
		{"Daily", []step{
			{"2026-12-14T00:00:00Z", recurringNote("upkeep", "daily"), "upkeep-20261214", ""},
			{"2026-12-14T23:59:59Z", nil, "", ""},
			{"2026-12-15T00:00:00Z", nil, "upkeep-20261215", "daily, last 2026-12-15, next 2026-12-16"},
		}},
		{"Daily_MotifBugNoteWithAReason", []step{{"2026-12-14T00:00:00Z", motif, "upkeep-20261214", ""}}},
		{"Daily_LeanNoteWithItsQuotes", []step{{"2026-12-14T00:00:00Z", lean, "upkeep-20261214", ""}}},
		{"Daily_UnderAProjectThatIsDone", []step{
			{"2026-12-14T00:00:00Z", map[string]any{"slug": "area", "title": "Area", "kind": boardengine.KindProject, "labels": bugLabels}, "", ""},
			{"2026-12-14T00:01:00Z", member, "upkeep-20261214", ""},
			{"2026-12-15T00:00:00Z", map[string]any{"slug": "area", "status": boardengine.StatusDone}, "upkeep-20261215", ""},
		}},
		{"Weekly_AcrossAYearEnd", []step{
			{"2026-12-28T00:00:00Z", recurringNote("upkeep", "weekly"), "upkeep-2026w53", ""},
			{"2027-01-03T23:59:59Z", nil, "", ""},
			{"2027-01-04T00:00:00Z", nil, "upkeep-2027w01", ""},
		}},
		{"Monthly", []step{
			{"2026-12-01T00:00:00Z", recurringNote("upkeep", "monthly"), "upkeep-202612", ""},
			{"2026-12-31T23:59:59Z", nil, "", ""},
			{"2027-01-01T00:00:00Z", nil, "upkeep-202701", ""},
		}},
		// A nil first write leaves the note as a board of before the chore type stored it.
		{"Weekly_StoredUnderItsOldType", []step{
			{"2026-12-16T12:00:00Z", nil, "", "weekly, last 2026w51, next 2026-12-21"},
			{"2026-12-21T12:00:00Z", nil, "upkeep-2026w52", ""},
		}},
		{"Weekly_MadeUpOnceAfterADowntime", []step{
			{"2026-12-23T12:00:00+02:00", chore("weekly", "monday 6:00"), "", "weekly on Monday 06:00, never filed, next 2026-12-28 06:00"},
			{"2026-12-28T05:59:00+02:00", nil, "", ""},
			{"2026-12-28T06:00:00+02:00", nil, "upkeep-2026w53", "weekly on Monday 06:00, last 2026-12-28, next 2027-01-04 06:00"},
			{"2026-12-28T06:01:00+02:00", nil, "", ""},
			{"2027-01-17T09:00:00+02:00", nil, "upkeep-2027w02", "weekly on Monday 06:00, last 2027-01-17, next 2027-01-18 06:00"},
			{"2027-01-17T09:01:00+02:00", nil, "", ""},
			{"2027-01-18T06:00:00+02:00", nil, "upkeep-2027w03", ""},
		}},
		{"Weekly_MissedTimeOfTheWeekBeforeIsMadeUp", []step{
			{"2026-12-14T12:00:00+02:00", chore("weekly", "Friday 08:00"), "", ""},
			{"2026-12-21T09:00:00+02:00", nil, "upkeep-2026w51", "weekly on Friday 08:00, last 2026-12-21, next 2026-12-25 08:00"},
		}},
		{"Weekly_ANewTimeWaitsForAPeriodWithNoTask", []step{
			{"2026-12-23T12:00:00+02:00", chore("weekly", "Monday 06:00"), "", ""},
			{"2026-12-28T06:00:00+02:00", nil, "upkeep-2026w53", ""},
			{"2026-12-28T10:00:00+02:00", map[string]any{"slug": "upkeep", "recur_at": "Friday 08:00"}, "",
				"weekly on Friday 08:00, last 2026-12-28, next 2027-01-08 08:00"},
			{"2027-01-01T08:00:00+02:00", nil, "", ""},
			{"2027-01-08T08:00:00+02:00", nil, "upkeep-2027w01", ""},
		}},
		{"Monthly_ADayTheMonthLacksIsItsLast", []step{
			{"2027-01-31T07:00:00+02:00", chore("monthly", "31 06:00"), "", "monthly on day 31 06:00, never filed, next 2027-02-28 06:00"},
			{"2027-02-28T06:00:00+02:00", nil, "upkeep-202702", "monthly on day 31 06:00, last 2027-02-28, next 2027-03-31 06:00"},
		}},
		{"Daily_ReadsItsDayInLocalTime", []step{
			{"2026-12-14T12:00:00+02:00", chore("daily", "01:00"), "", ""},
			{"2026-12-15T00:59:00+02:00", nil, "", ""},
			{"2026-12-15T01:00:00+02:00", nil, "upkeep-20261215", "daily at 01:00, last 2026-12-15, next 2026-12-16 01:00"},
		}},
		// Chile's clocks skip the midnight that begins 6 September 2026.
		{"Daily_ADayWhoseMidnightTheClockSkips", []step{
			{"2026-09-05T05:00:00-04:00 America/Santiago", chore("daily", "06:00"), "", ""},
			{"2026-09-05T06:00:00-04:00 America/Santiago", nil, "upkeep-20260905", ""},
			{"2026-09-06T06:00:00-03:00 America/Santiago", nil, "upkeep-20260906", "daily at 06:00, last 2026-09-06, next 2026-09-07 06:00"},
		}},
		{"NoTime_KeepsTheFirstCheckOfTheUTCPeriod", []step{
			{"2026-12-28T12:00:00+02:00", recurringNote("upkeep", "weekly"), "upkeep-2026w53", "weekly, last 2026-12-28, next 2027-01-04"},
			{"2026-12-28T13:00:00+02:00", map[string]any{"slug": "upkeep", "recur": "daily"}, "", "daily, last 2026-12-28, next 2026-12-29"},
			{"2026-12-29T01:59:00+02:00", nil, "", ""},
			{"2026-12-29T02:00:00+02:00", nil, "upkeep-20261229", ""},
		}},
		{"Interval_OneTaskAfterADowntimeAndNoneWhileOneIsOpen", []step{
			{"2026-12-14T12:00:00+02:00", recurringNote("upkeep", "120m"), "upkeep-ttq1540", "every 2h, last 2026-12-14 12:00, next none until upkeep-ttq1540 is done"},
			{"2026-12-14T15:00:00+02:00", nil, "", ""},
			{"2026-12-14T15:30:00+02:00", map[string]any{"slug": "upkeep-ttq1540", "status": boardengine.StatusDone}, "upkeep-ttq1eu0", ""},
			{"2026-12-14T16:00:00+02:00", map[string]any{"slug": "upkeep-ttq1eu0", "status": boardengine.StatusDone}, "",
				"every 2h, last 2026-12-14 15:30, next 2026-12-14 17:30"},
			{"2026-12-16T09:00:00+02:00", nil, "upkeep-ttq4m40", ""},
			{"2026-12-16T09:10:00+02:00", map[string]any{"slug": "upkeep-ttq4m40", "status": boardengine.StatusDone}, "", ""},
			{"2026-12-16T09:40:00+02:00", map[string]any{"slug": "upkeep", "recur": "30m"}, "upkeep-ttq4nyo", ""},
		}},
		{"Interval_MadeDailyFilesNoSecondTaskThatDay", []step{
			{"2026-12-14T10:00:00Z", recurringNote("upkeep", "2h"), "upkeep-ttq1540", ""},
			{"2026-12-14T13:00:00Z", map[string]any{"slug": "upkeep", "recur": boardengine.RecurDaily}, "", "daily, last 2026-12-14, next 2026-12-15"},
			{"2026-12-15T00:00:00Z", nil, "upkeep-20261215", ""},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var now time.Time
			b, path := newTestBoard(t, withChoreTypes, func(cfg *boardengine.Config) { cfg.Clock = func() time.Time { return now } })
			wantRecipe, wantReason, wantProfile, wantLabels := "darn", "", "driver", bugLabels
			switch first := tt.steps[0].write; {
			case first["lean_quotes"] != nil:
				wantProfile = "lean"
			case first == nil:
				wantLabels = []string{"bug", "undecided"}
				boardkit.WriteBoard(t, path, `{"id":1,"handle":"B1","slug":"upkeep","title":"Weekly upkeep","brief":"Upkeep","body":"Run the upkeep.",`+
					`"kind":"note","labels":["bug","undecided"],"recipe":"darn","profile":"driver","recur":"weekly","recur_filed":"2026w51"}`)
			case first["motif_reason"] != nil:
				wantRecipe, wantReason = "motif", "needs a new store"
			}
			for _, step := range tt.steps {
				// A step's time may name its zone after a space.
				text, zone, zoned := strings.Cut(step.at, " ")
				location := time.FixedZone("local", 2*60*60)
				if zoned {
					var err error
					if location, err = time.LoadLocation(zone); err != nil {
						t.Fatalf("time.LoadLocation(%q) = %v", zone, err)
					}
				}
				now = utc(t, text).In(location)
				if step.write != nil {
					if _, err := b.UpsertTask(step.write); err != nil {
						t.Fatalf("UpsertTask(%v) = %v; want nil", step.write, err)
					}
				}
				filed, refused, err := b.FileRecurring(now)
				if err != nil || len(refused) != 0 || strings.Join(filed, " ") != step.want {
					t.Errorf("FileRecurring(%s) = %v, %v, %v; want %q, none refused and nil", step.at, filed, refused, err, step.want)
				}
				if got, err := b.Recurrence("upkeep"); err != nil || (step.wantText != "" && got.Text != "task, "+step.wantText) {
					t.Errorf("Recurrence(upkeep) at %s = %q, %v; want \"task, \" and %q", step.at, got.Text, err, step.wantText)
				}
			}

			last := tt.steps[len(tt.steps)-1]
			task, found, err := b.GetTask(last.want)
			if err != nil || !found {
				t.Fatalf("GetTask(%q) = %v, %v; want the filed task", last.want, found, err)
			}
			if task.Kind != boardengine.KindTask || task.Status != nil || task.Title != "Weekly upkeep" || task.Brief != "Upkeep" ||
				task.Body != "Run the upkeep." || task.Recipe != wantRecipe || task.MotifReason != wantReason ||
				task.Profile != wantProfile || !slices.Equal(task.Labels, wantLabels) || task.Recur != "" || task.Chore != "upkeep" || task.Project != "" {
				t.Errorf("GetTask(%q) = %+v; want a released task carrying the note's fields, its first type and its slug, no recur and no project", last.want, task)
			}
			note, _, err := b.GetTask("upkeep")
			wantStamp := strings.TrimPrefix(last.want, "upkeep-")
			if err != nil || note.Handle != "C1" || !boardengine.IsChore(note.Kind, note.Labels) || note.Body != "Run the upkeep." ||
				note.RecurFiled != wantStamp || !note.RecurFiledAt.Equal(now) {
				t.Errorf("GetTask(upkeep) = %+v, %v; want chore C1 stamped %q at %s", note, err, wantStamp, last.at)
			}
			cleared, err := b.UpsertTask(map[string]any{"slug": "upkeep", "recur": ""})
			if err != nil || !slices.Equal(cleared.Labels, wantLabels) || cleared.RecurType != "" {
				t.Errorf("UpsertTask(recur cleared) = %+v, %v; want the note under its first type again", cleared, err)
			}
		})
	}
}

func TestFileRecurringPassesOverAParkedOrDoneNoteAndATakenSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// note is the recurring note's payload, and taken an entry written before it, nil for none.
		note, taken map[string]any
		wantStamp   string
	}{
		{"ParkedNote", map[string]any{"slug": "upkeep", "title": "Upkeep", "labels": bugLabels, "recur": boardengine.RecurDaily, "parked": "not now"}, nil, ""},
		{"DoneNote", map[string]any{"slug": "upkeep", "title": "Upkeep", "labels": bugLabels, "recur": boardengine.RecurDaily, "status": "done"}, nil, ""},
		{"PeriodSlugTaken", recurringNote("upkeep", boardengine.RecurDaily),
			map[string]any{"slug": "upkeep-20261214", "title": "By hand", "kind": boardengine.KindTask, "labels": bugLabels}, "20261214"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t, withChoreTypes)
			for _, payload := range []map[string]any{tt.taken, tt.note} {
				if payload == nil {
					continue
				}
				if _, err := b.UpsertTask(payload); err != nil {
					t.Fatalf("UpsertTask(%v) = %v; want nil", payload["slug"], err)
				}
			}
			before, err := b.ListTasksFull()
			if err != nil {
				t.Fatalf("ListTasksFull() = %v; want nil", err)
			}
			filed, refused, err := b.FileRecurring(utc(t, "2026-12-14T12:00:00Z"))
			if err != nil || len(filed) != 0 || len(refused) != 0 {
				t.Errorf("FileRecurring() = %v, %v, %v; want no task filed, none refused and nil", filed, refused, err)
			}
			after, err := b.ListTasksFull()
			if err != nil || len(after) != len(before) {
				t.Fatalf("ListTasksFull() = %d entries, %v; want the %d entries before", len(after), err, len(before))
			}
			note, _, _ := b.GetTask("upkeep")
			if note.RecurFiled != tt.wantStamp {
				t.Errorf("GetTask(upkeep).RecurFiled = %q; want %q", note.RecurFiled, tt.wantStamp)
			}
			if tt.taken != nil {
				kept, _, _ := b.GetTask("upkeep-20261214")
				if kept.Title != "By hand" || kept.Status == nil || *kept.Status != "draft" {
					t.Errorf("GetTask(upkeep-20261214) = %+v; want the draft entry written by hand, unchanged", kept)
				}
			}
		})
	}
}

func TestRecurRuleRefusesWrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		write func(b *boardengine.Board) error
		// wantErr is a fragment of the refusal, empty for a write that goes through.
		wantErr string
	}{
		{"OnATask", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "upkeep", "title": "Upkeep", "kind": boardengine.KindTask, "labels": bugLabels, "recur": boardengine.RecurDaily})
			return err
		}, "only a note recurs"},
		{"UnknownPeriod", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(recurringNote("upkeep", "hourly"))
			return err
		}, `recur is daily, weekly, monthly or an interval such as "30m"`},
		{"ATimeBesideAnInterval", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", "2h")
			payload["recur_at"] = "06:00"
			_, err := b.UpsertTask(payload)
			return err
		}, `set recur_at to ""`},
		{"AReceiverOnATaskChore", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", "2h")
			payload["recur_to"] = "ly:orch"
			_, err := b.UpsertTask(payload)
			return err
		}, `set recur_kind to "mail"`},
		{"AReceiverOfAnotherHub", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", "2h")
			payload["recur_kind"], payload["recur_to"] = boardengine.RecurMail, "ten:orch"
			_, err := b.UpsertTask(payload)
			return err
		}, "name a strand of ly"},
		{"SlugAtTheLimit", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(recurringNote("abcdefghijklmnopqrstuvw", boardengine.RecurDaily))
			return err
		}, ""},
		{"SlugPastTheLimit", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(recurringNote("abcdefghijklmnopqrstuvwx", boardengine.RecurDaily))
			return err
		}, "holds at most 23 characters"},
		{"PromoteARecurringNote", func(b *boardengine.Board) error {
			if _, err := b.UpsertTask(recurringNote("upkeep", boardengine.RecurWeekly)); err != nil {
				return err
			}
			_, err := b.PromoteTo("upkeep", "", "", nil)
			return err
		}, "only a note recurs"},
		{"RenamePastTheLimit", func(b *boardengine.Board) error {
			if _, err := b.UpsertTask(recurringNote("upkeep", boardengine.RecurWeekly)); err != nil {
				return err
			}
			_, err := b.Rename("upkeep", "abcdefghijklmnopqrstuvwx")
			return err
		}, "holds at most 23 characters"},
		{"FileAMotifBugNoteWithNoReason", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", boardengine.RecurWeekly)
			payload["recipe"] = "motif"
			if _, err := b.UpsertTask(payload); err != nil {
				return err
			}
			_, refused, err := b.FileRecurring(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
			if err != nil || len(refused) != 1 || refused[0].Note != "upkeep" {
				return fmt.Errorf("FileRecurring() refused %v, error %w; want the note upkeep refused alone", refused, err)
			}
			return refused[0].Err
		}, `"slug":"upkeep","motif_reason"`},
		{"RecurFiledInPayload", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", boardengine.RecurWeekly)
			payload["recur_filed"] = "2026w51"
			_, err := b.UpsertTask(payload)
			return err
		}, `unknown field: "recur_filed"`},
		{"AChoreWithNoRecur", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "upkeep", "title": "Upkeep", "labels": []string{boardengine.ChoreType}})
			return err
		}, `set "recur" to daily, weekly, monthly or an interval`},
		{"ATimeWithNoRecur", func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "upkeep", "title": "Upkeep", "labels": bugLabels, "recur_at": "06:00"})
			return err
		}, "has recur_at and no recur"},
		{"ATimeOfAnotherPeriodsForm", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", boardengine.RecurWeekly)
			payload["recur_at"] = "06:00"
			_, err := b.UpsertTask(payload)
			return err
		}, `"<weekday> HH:MM" for weekly`},
		{"ADayNoMonthHas", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", boardengine.RecurMonthly)
			payload["recur_at"] = "32 06:00"
			_, err := b.UpsertTask(payload)
			return err
		}, `"<day of the month> HH:MM" for monthly`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t, withChoreTypes, func(cfg *boardengine.Config) { cfg.HubShortname = "ly" })
			err := tt.write(b)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("write = %v; want nil", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("write = %v; want a refusal containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestRecurIsSetByTheOperatorOrAnOrchAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const runAgent, orch = "ly:other:darn", "ly:orch"
	types := append(slices.Clone(choreTypes), boardengine.Label{Name: boardengine.DossierType})
	tests := []struct {
		name, strandName string
		// write is the upsert the session makes over a board holding the weekly note upkeep, done when done is set.
		write         map[string]any
		done, refused bool
	}{
		{"RunAgentAddsARecurringNote", runAgent, recurringNote("chores", boardengine.RecurDaily), false, true},
		{"RunAgentChangesThePeriod", runAgent, map[string]any{"slug": "upkeep", "recur": boardengine.RecurDaily}, false, true},
		{"RunAgentSetsTheTime", runAgent, map[string]any{"slug": "upkeep", "recur_at": "Monday 06:00"}, false, true},
		{"RunAgentChangesTheFiledBody", runAgent, map[string]any{"slug": "upkeep", "body": "Do something else."}, false, true},
		{"RunAgentAddsADossier", runAgent, map[string]any{"slug": "upkeep", "dossiers": []string{"study"}}, false, true},
		{"RunAgentReopensADoneNote", runAgent, map[string]any{"slug": "upkeep", "status": nil}, true, true},
		{"RunAgentSkipsItInTriage", runAgent, map[string]any{"slug": "upkeep", "triage_skip": "upkeep"}, false, false},
		{"RunAgentClearsRecur", runAgent, map[string]any{"slug": "upkeep", "recur": ""}, false, false},
		{"OrchAddsARecurringNote", orch, recurringNote("chores", boardengine.RecurDaily), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			operator, path := newTestBoard(t, func(cfg *boardengine.Config) { cfg.Types = types })
			if _, err := operator.UpsertTask(recurringNote("upkeep", boardengine.RecurWeekly)); err != nil {
				t.Fatalf("UpsertTask(recurring note) = %v; want nil", err)
			}
			study := map[string]any{"slug": "study", "title": "Study", "kind": "note", "labels": []string{boardengine.DossierType}}
			if _, err := operator.UpsertTask(study); err != nil {
				t.Fatalf("UpsertTask(dossier) = %v; want nil", err)
			}
			if tt.done {
				if _, err := operator.UpsertTask(map[string]any{"slug": "upkeep", "status": "done"}); err != nil {
					t.Fatalf("UpsertTask(done) = %v; want nil", err)
				}
			}
			session := boardengine.New(boardengine.Config{Path: path, Readme: "Home.md", DesignPrefix: "proposal-",
				Types: types, Labels: testLabels, SkipGit: true, StrandName: tt.strandName})
			_, err := session.UpsertTask(tt.write)
			switch {
			case !tt.refused && err != nil:
				t.Errorf("UpsertTask() = %v; want nil", err)
			case tt.refused && (err == nil || !strings.Contains(err.Error(), "cannot set recur")):
				t.Errorf("UpsertTask() = %v; want the recur refusal", err)
			}
		})
	}
}
