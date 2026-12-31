// recur_test.go pins how often the prime's dobby has the board file its recurring tasks, and the lines it logs.
// It also pins what the orch is told of a chore whose task the board refuses.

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
