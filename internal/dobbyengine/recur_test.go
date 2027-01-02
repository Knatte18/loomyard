// recur_test.go pins how often the prime's dobby has the board file its recurring tasks, and the lines it logs.
// It also pins what the orch is told of a chore whose task the board refuses, and when a chore's reminder goes.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFileRecurringFilesAtMostOncePerIntervalAndTellsOfEachRefusalOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	board := boardengine.New(boardengine.Config{
		Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true,
		Types: []boardengine.Label{{Name: boardengine.LabelBug}, {Name: boardengine.ChoreType}},
	})
	write := func(fields map[string]any) {
		t.Helper()
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", fields, err)
		}
	}
	for slug, recipe := range map[string]string{"upkeep": "darn", "stuck": "motif"} {
		write(map[string]any{"slug": slug, "title": slug, "labels": []string{boardengine.LabelBug}, "recipe": recipe, "recur": boardengine.RecurDaily})
	}

	h := newPassHarness(t)
	var calls []time.Time
	var lines, notices []string
	h.d.deps.FileRecurring = func(now time.Time) ([]string, []boardengine.RefusedFiling, error) {
		calls = append(calls, now)
		return board.FileRecurring(now)
	}
	h.d.deps.Log = func(_, line string, _ bool) { lines = append(lines, line) }
	orchDown := true
	h.d.deps.Notice = func(_ context.Context, line string) error {
		if orchDown {
			return errors.New("no orch")
		}
		notices = append(notices, line)
		return nil
	}
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	check := func(after time.Duration, wantFailure bool, wantNotices int) {
		t.Helper()
		if err := h.d.fileRecurring(context.Background(), start.Add(after)); (err != nil) != wantFailure {
			t.Errorf("fileRecurring() after %s = %v; want an error: %t", after, err, wantFailure)
		}
		if len(notices) != wantNotices {
			t.Fatalf("the orch's lines after %s = %q; want %d", after, notices, wantNotices)
		}
	}

	check(0, true, 0)
	orchDown = false
	check(59*time.Second, false, 0)
	check(time.Minute, true, 1)
	if !strings.Contains(notices[0], "the chore stuck ") || !strings.Contains(notices[0], boardengine.MotifReasonKey) {
		t.Errorf("the orch's line = %q; want the chore stuck and the board's reason", notices[0])
	}
	h.restartDobby()
	check(2*time.Minute, true, 1)
	write(map[string]any{"slug": "stuck", "recipe": "darn"})
	check(3*time.Minute, false, 1)
	write(map[string]any{"slug": "stuck", "recipe": "motif"})
	check(24*time.Hour, true, 2)
	write(map[string]any{"slug": "area", "title": "Area", "kind": boardengine.KindProject, "labels": []string{boardengine.LabelBug}})
	write(map[string]any{"slug": "stuck", "recipe": "darn", "project": "area"})
	status := boardengine.RunStatus("running", "Weave")
	if err := board.SetStatus("area", &status); err != nil {
		t.Fatalf("SetStatus(area, %q) = %v; want nil", status, err)
	}
	check(24*time.Hour+time.Minute, true, 3)
	// The next period owes a task of another slug for the same reason.
	check(48*time.Hour, true, 3)

	want := []time.Time{start, start.Add(time.Minute), start.Add(2 * time.Minute), start.Add(3 * time.Minute), start.Add(24 * time.Hour),
		start.Add(24*time.Hour + time.Minute), start.Add(48 * time.Hour)}
	if !slices.Equal(calls, want) {
		t.Errorf("FileRecurring calls = %v; want %v", calls, want)
	}
	wantLines := []string{
		"2026-12-14T09:00:00Z recurring task upkeep-20261214 filed",
		"2026-12-14T09:03:00Z recurring task stuck-20261214 filed",
		"2026-12-15T09:00:00Z recurring task upkeep-20261215 filed",
		"2026-12-16T09:00:00Z recurring task upkeep-20261216 filed",
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("logged lines = %q; want %q", lines, wantLines)
	}
}

func TestReminderGoesOnceToALiveReceiverThatReadTheLastOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	now := start
	board := boardengine.New(boardengine.Config{
		Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true,
		Types: []boardengine.Label{{Name: boardengine.LabelBug}, {Name: boardengine.ChoreType}},
		Clock: func() time.Time { return now },
	})
	const receiver = "ly:watch:reader"
	if _, err := board.UpsertTask(map[string]any{"slug": "look", "title": "Look at the queue", "body": "Name what stands.",
		"labels": []string{boardengine.LabelBug}, "recur": "2h", "recur_kind": boardengine.RecurMail, "recur_to": receiver}); err != nil {
		t.Fatalf("UpsertTask(look) = %v; want nil", err)
	}

	h := newPassHarness(t)
	var mail []string
	var unread time.Time
	live, recordErr := false, error(nil)
	h.d.deps.Now = func() time.Time { return now }
	h.d.deps.FileRecurring = board.FileRecurring
	h.d.deps.Reminders = ReminderDeps{
		Due: board.DueReminders,
		Receiver: func(reminder boardengine.Reminder) (ReminderReceiver, error) {
			return ReminderReceiver{Name: reminder.Receiver, Live: live}, nil
		},
		UnreadSince: func(string) (time.Time, error) { return unread, nil },
		Post: func(to, line string) error {
			mail, unread = append(mail, to+" "+line), now
			return nil
		},
		Record: func(chore string, due time.Time) error {
			if recordErr != nil {
				return recordErr
			}
			return board.RecordReminder(chore, due)
		},
	}
	check := func(after time.Duration, wantFailure bool, wantMail, wantNotices int) {
		t.Helper()
		now = start.Add(after)
		if err := h.d.fileRecurring(context.Background(), now); (err != nil) != wantFailure {
			t.Errorf("fileRecurring() after %s = %v; want an error: %t", after, err, wantFailure)
		}
		if len(mail) != wantMail || len(h.fake.notices) != wantNotices {
			t.Fatalf("after %s the mail is %q and the orch's lines %q; want %d and %d", after, mail, h.fake.notices, wantMail, wantNotices)
		}
	}

	check(0, false, 0, 1)
	check(time.Minute, false, 0, 1)
	if line := h.fake.notices[0]; !strings.Contains(line, "look") || !strings.Contains(line, receiver) {
		t.Errorf("the orch's line = %q; want the chore look and its receiver %s", line, receiver)
	}
	live, recordErr = true, errors.New("the board is locked")
	check(2*time.Minute, true, 1, 1)
	if line := mail[0]; !strings.HasPrefix(line, receiver+" [chore] ") || !strings.Contains(line, "look") ||
		!strings.Contains(line, "Look at the queue") || !strings.Contains(line, "Name what stands.") {
		t.Errorf("the reminder = %q; want it to %s, naming the chore look with its title and body", line, receiver)
	}
	// The board never stamped the reminder, and a restarted dobby still sends it no second time.
	h.restartDobby()
	recordErr, unread = nil, time.Time{}
	check(3*time.Minute, false, 1, 1)
	const wantText = "mail to ly:watch:reader, every 2h, last 2026-12-14 09:02, next "
	if got, err := board.Recurrence("look"); err != nil || !strings.HasPrefix(got.Text, wantText) {
		t.Errorf("Recurrence(look) = %q, %v; want it to begin %q", got.Text, err, wantText)
	}
	unread = start.Add(2 * time.Minute)
	check(3*time.Hour, false, 1, 1)
	// Mail sent after the last reminder holds nothing back.
	unread = start.Add(170 * time.Minute)
	check(3*time.Hour+time.Minute, false, 2, 1)
	tasks, err := board.ListTasksFull()
	if err != nil || len(tasks) != 1 {
		t.Errorf("ListTasksFull() = %d entries, %v; want the chore alone", len(tasks), err)
	}
}
