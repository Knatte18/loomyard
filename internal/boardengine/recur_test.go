// recur_test.go — tests for the recurring notes: the tasks `FileRecurring` files and the writes the recur rule refuses.

package boardengine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recurringNote returns the upsert payload of the recurring note with the given slug and period.
func recurringNote(slug, period string) map[string]any {
	return map[string]any{
		"slug": slug, "title": "Weekly upkeep", "brief": "Upkeep", "body": "Run the upkeep.", "labels": bugLabels,
		"recipe": "darn", "profile": "driver", "recur": period,
	}
}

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
	tests := []struct {
		name   string
		period string
		// first and samePeriod fall in one period, and next in the period after it.
		first, samePeriod, next string
		wantFirst, wantNext     string
		// motifReason, when set, makes the bug note recur on recipe motif with that stated reason.
		motifReason string
	}{
		{"Daily", boardengine.RecurDaily, "2026-12-14T00:00:00Z", "2026-12-14T23:59:59Z", "2026-12-15T00:00:00Z", "upkeep-20261214", "upkeep-20261215", ""},
		{"Weekly_AcrossAYearEnd", boardengine.RecurWeekly, "2026-12-28T00:00:00Z", "2027-01-03T23:59:59Z", "2027-01-04T00:00:00Z", "upkeep-2026w53", "upkeep-2027w01", ""},
		{"Monthly", boardengine.RecurMonthly, "2026-12-01T00:00:00Z", "2026-12-31T23:59:59Z", "2027-01-01T00:00:00Z", "upkeep-202612", "upkeep-202701", ""},
		{"Daily_MotifBugNoteWithAReason", boardengine.RecurDaily, "2026-12-14T00:00:00Z", "2026-12-14T23:59:59Z", "2026-12-15T00:00:00Z", "upkeep-20261214", "upkeep-20261215", "needs a new store"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t)
			payload, wantRecipe := recurringNote("upkeep", tt.period), "darn"
			if tt.motifReason != "" {
				wantRecipe = "motif"
				payload["recipe"], payload["motif_reason"] = wantRecipe, tt.motifReason
			}
			if _, err := b.UpsertTask(payload); err != nil {
				t.Fatalf("UpsertTask(recurring note) = %v; want nil", err)
			}
			steps := []struct {
				at   string
				want []string
			}{{tt.first, []string{tt.wantFirst}}, {tt.samePeriod, nil}, {tt.next, []string{tt.wantNext}}}
			for _, step := range steps {
				filed, err := b.FileRecurring(utc(t, step.at))
				if err != nil || !slices.Equal(filed, step.want) {
					t.Errorf("FileRecurring(%s) = %v, %v; want %v, nil", step.at, filed, err, step.want)
				}
			}
			task, found, err := b.GetTask(tt.wantNext)
			if err != nil || !found {
				t.Fatalf("GetTask(%q) = %v, %v; want the filed task", tt.wantNext, found, err)
			}
			if task.Kind != boardengine.KindTask || task.Status != nil || task.Title != "Weekly upkeep" || task.Brief != "Upkeep" ||
				task.Body != "Run the upkeep." || task.Recipe != wantRecipe || task.MotifReason != tt.motifReason ||
				task.Profile != "driver" || !slices.Equal(task.Labels, bugLabels) || task.Recur != "" {
				t.Errorf("GetTask(%q) = %+v; want a released task carrying the note's fields and no recur", tt.wantNext, task)
			}
			note, _, err := b.GetTask("upkeep")
			wantStamp := strings.TrimPrefix(tt.wantNext, "upkeep-")
			if err != nil || note.Kind != boardengine.KindNote || note.RecurFiled != wantStamp {
				t.Errorf("GetTask(upkeep) = %+v, %v; want the note stamped %q", note, err, wantStamp)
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
			b, _ := newTestBoard(t)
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
			filed, err := b.FileRecurring(utc(t, "2026-12-14T12:00:00Z"))
			if err != nil || len(filed) != 0 {
				t.Errorf("FileRecurring() = %v, %v; want no task filed and nil", filed, err)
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
		}, "a period is one of daily, weekly, monthly"},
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
			_, err := b.FileRecurring(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
			return err
		}, `"slug":"upkeep","motif_reason"`},
		{"RecurFiledInPayload", func(b *boardengine.Board) error {
			payload := recurringNote("upkeep", boardengine.RecurWeekly)
			payload["recur_filed"] = "2026w51"
			_, err := b.UpsertTask(payload)
			return err
		}, `unknown field: "recur_filed"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t)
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
	tests := []struct {
		name, strandName string
		// write is the upsert the session makes over a board holding the weekly note upkeep, done when done is set.
		write         map[string]any
		done, refused bool
	}{
		{"RunAgentAddsARecurringNote", runAgent, recurringNote("chores", boardengine.RecurDaily), false, true},
		{"RunAgentChangesThePeriod", runAgent, map[string]any{"slug": "upkeep", "recur": boardengine.RecurDaily}, false, true},
		{"RunAgentChangesTheFiledBody", runAgent, map[string]any{"slug": "upkeep", "body": "Do something else."}, false, true},
		{"RunAgentReopensADoneNote", runAgent, map[string]any{"slug": "upkeep", "status": nil}, true, true},
		{"RunAgentSkipsItInTriage", runAgent, map[string]any{"slug": "upkeep", "triage_skip": "upkeep"}, false, false},
		{"RunAgentClearsRecur", runAgent, map[string]any{"slug": "upkeep", "recur": ""}, false, false},
		{"OrchAddsARecurringNote", orch, recurringNote("chores", boardengine.RecurDaily), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			operator, path := newTestBoard(t)
			if _, err := operator.UpsertTask(recurringNote("upkeep", boardengine.RecurWeekly)); err != nil {
				t.Fatalf("UpsertTask(recurring note) = %v; want nil", err)
			}
			if tt.done {
				if _, err := operator.UpsertTask(map[string]any{"slug": "upkeep", "status": "done"}); err != nil {
					t.Fatalf("UpsertTask(done) = %v; want nil", err)
				}
			}
			session := boardengine.New(boardengine.Config{Path: path, Readme: "Home.md", DesignPrefix: "proposal-",
				Types: testTypes, Labels: testLabels, SkipGit: true, StrandName: tt.strandName})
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
