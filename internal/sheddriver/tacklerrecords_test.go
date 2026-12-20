// tackler_test.go — tier 0 tests for the tackler's record readers and writers, over temp directories.

package sheddriver

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTacklerRecords pins the worktree snapshot comparison and the listing of attempt records from disk.
func TestTacklerRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("snapshot equality", func(t *testing.T) {
		t.Parallel()
		base := func() WorktreeSnapshot {
			return WorktreeSnapshot{Head: "abc", Branch: "task", Dirty: map[string]string{"a.go": "h1", "b.go": "h2"}}
		}
		tests := []struct {
			name   string
			other  func(s *WorktreeSnapshot)
			wantEq bool
		}{
			{"equal", func(*WorktreeSnapshot) {}, true},
			{"moved HEAD", func(s *WorktreeSnapshot) { s.Head = "def" }, false},
			{"switched branch", func(s *WorktreeSnapshot) { s.Branch = "other" }, false},
			{"a new dirty path", func(s *WorktreeSnapshot) { s.Dirty["c.go"] = "h3" }, false},
			{"an already-dirty path edited", func(s *WorktreeSnapshot) { s.Dirty["a.go"] = "h9" }, false},
		}
		for _, tt := range tests {
			other := base()
			tt.other(&other)
			if got := base().Equal(other); got != tt.wantEq {
				t.Errorf("%s: Equal() = %v; want %v", tt.name, got, tt.wantEq)
			}
		}
		if !(WorktreeSnapshot{Head: "a"}).Equal(WorktreeSnapshot{Head: "a", Dirty: map[string]string{}}) {
			t.Error("Equal() of a nil and an empty dirty set = false; want true")
		}
	})

	t.Run("attempts round-trip, order by number and count from disk", func(t *testing.T) {
		t.Parallel()
		tacklerDir := filepath.Join(t.TempDir(), "tackler")
		listed, err := ListTacklerAttempts(tacklerDir)
		if err != nil || listed != nil {
			t.Fatalf("ListTacklerAttempts(absent) = %v, %v; want nil, nil", listed, err)
		}
		attempt := func(n int) TacklerAttempt {
			return TacklerAttempt{
				Number:       n,
				StopKey:      StopKey{CurrentProducer: "B", HistoryLength: n, State: "paused"},
				PauseBefore:  "C",
				PauseAfter:   "A",
				Snapshot:     WorktreeSnapshot{Head: "abc", Branch: "task", Dirty: map[string]string{"a.go": "h1"}},
				SpawnedAt:    time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
				Deadline:     time.Date(2026, 1, 2, 3, 14, 5, 0, time.UTC),
				EnvelopePath: "/e",
				ReportPath:   "/r",
				StrandGUID:   "guid",
			}
		}
		for _, n := range []int{2, 1} {
			if err := WriteTacklerAttempt(filepath.Join(tacklerDir, "attempt-"+strconv.Itoa(n)), attempt(n)); err != nil {
				t.Fatalf("WriteTacklerAttempt(%d) = %v; want nil", n, err)
			}
		}
		listed, err = ListTacklerAttempts(tacklerDir)
		if err != nil {
			t.Fatalf("ListTacklerAttempts() = _, %v; want nil", err)
		}
		if len(listed) != 2 || listed[0].Number != 1 || listed[1].Number != 2 {
			t.Fatalf("ListTacklerAttempts() numbers = %v; want [1 2]", listed)
		}
		want := attempt(1)
		want.Dir = filepath.Join(tacklerDir, "attempt-1")
		if !reflect.DeepEqual(listed[0], want) {
			t.Errorf("attempt 1 = %+v; want %+v", listed[0], want)
		}
		if err := os.MkdirAll(filepath.Join(tacklerDir, "attempt-3"), 0o755); err != nil {
			t.Fatal(err)
		}
		if listed, err := ListTacklerAttempts(tacklerDir); err != nil || len(listed) != 2 {
			t.Errorf("ListTacklerAttempts() with an attempt-less directory = %v, %v; want attempts 1 and 2, nil", listed, err)
		}
		if err := os.WriteFile(filepath.Join(tacklerDir, "attempt-3", tacklerAttemptFileName), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ListTacklerAttempts(tacklerDir); err == nil || !strings.Contains(err.Error(), "attempt-3") {
			t.Errorf("ListTacklerAttempts() with an unreadable attempt.json error = %v; want it to name attempt-3", err)
		}
	})
}
