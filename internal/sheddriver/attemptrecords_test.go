// attemptrecords_test.go — tier 0 tests for the record readers and writers of a judge's attempt, over temp directories.

package sheddriver

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAttemptRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	deadline := time.Date(2026, 1, 2, 3, 14, 5, 0, time.UTC)
	attempt := func(n int) Attempt {
		return Attempt{
			Number:        n,
			StopKey:       StopKey{CurrentProducer: "B", HistoryLength: n, State: "paused"},
			PauseBefore:   "C",
			PauseAfter:    "A",
			SpawnedAt:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			Deadline:      deadline,
			StrandGUID:    "guid",
			EnvelopePath:  "/e",
			ReportPath:    "/r",
			CaseBriefPath: "/c",
			Snapshot:      &WorktreeSnapshot{Head: "abc", Branch: "task", Dirty: map[string]string{"a.go": "h1"}},
			Changes:       map[string]string{"a.go": "h1", "new.go": "h2"},
		}
	}

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"snapshot equality", requireSnapshotEquality},
		{"attempts round-trip, order by number and count from disk", func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "judge")
			if listed, err := ListAttempts(root); err != nil || listed != nil {
				t.Fatalf("ListAttempts(absent) = %v, %v; want nil, nil", listed, err)
			}
			for _, n := range []int{10, 2, 1} {
				if err := WriteAttempt(filepath.Join(root, "attempt-"+strconv.Itoa(n)), attempt(n)); err != nil {
					t.Fatalf("WriteAttempt(%d) = %v; want nil", n, err)
				}
			}
			if err := errors.Join(os.WriteFile(filepath.Join(root, "stray.txt"), nil, 0o644), os.Mkdir(filepath.Join(root, "attempt-3"), 0o755)); err != nil {
				t.Fatal(err)
			}
			listed, err := ListAttempts(root)
			if err != nil {
				t.Fatalf("ListAttempts() = _, %v; want nil", err)
			}
			var want []Attempt
			for _, n := range []int{1, 2, 10} {
				a := attempt(n)
				a.Dir = filepath.Join(root, "attempt-"+strconv.Itoa(n))
				want = append(want, a)
			}
			if !reflect.DeepEqual(listed, want) {
				t.Errorf("ListAttempts() = %+v; want %+v", listed, want)
			}
			if raw, err := os.ReadFile(filepath.Join(want[0].Dir, "attempt.json")); err != nil || strings.Contains(string(raw), root) {
				t.Errorf("attempt.json = %s, %v; want it to name no directory of its own", raw, err)
			}
			if err := os.WriteFile(filepath.Join(root, "attempt-3", "attempt.json"), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := ListAttempts(root); err == nil || !strings.Contains(err.Error(), "attempt-3") {
				t.Errorf("ListAttempts() with an unreadable attempt.json error = %v; want it to name attempt-3", err)
			}
		}},
		{"the records of a run in flight still read", func(t *testing.T) {
			common := `"number":1,"stop_key":{"current_producer":"B","history_length":1,"state":"paused"},"pause_before":"C","pause_after":"A",` +
				`"spawned_at":"2026-01-02T03:04:05Z","deadline":"2026-01-02T03:14:05Z","strand_guid":"guid","envelope_path":"/e","report_path":"/r"`
			tackler := attempt(1)
			tackler.CaseBriefPath, tackler.Changes = "", nil
			plainArbiter := tackler
			plainArbiter.Snapshot = nil
			for _, tt := range []struct {
				name, text string
				want       Attempt
			}{
				{"a tackler's", `{` + common + `,"snapshot":{"head":"abc","branch":"task","dirty":{"a.go":"h1"}}}`, tackler},
				{"an arbiter's with its worktree", `{` + common + `,"case_brief_path":"/c","snapshot":{"head":"abc","branch":"task","dirty":{"a.go":"h1"}},"changes":{"a.go":"h1","new.go":"h2"}}`, attempt(1)},
				{"an arbiter's without a worktree", `{` + common + `}`, plainArbiter},
			} {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "attempt.json"), []byte(tt.text), 0o644); err != nil {
					t.Fatal(err)
				}
				tt.want.Dir = dir
				if got, err := ReadAttempt(dir); err != nil || !reflect.DeepEqual(got, tt.want) {
					t.Errorf("ReadAttempt() of %s attempt = %+v, %v; want %+v", tt.name, got, err, tt.want)
				}
			}
			markerPath := filepath.Join(t.TempDir(), "marker.json")
			if err := os.WriteFile(markerPath, []byte(`{"attempt":2,"strand_guid":"guid","deadline":"2026-01-02T03:14:05Z"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			want := AttemptMarker{Attempt: 2, StrandGUID: "guid", Deadline: deadline}
			if got, found, err := ReadAttemptMarker(markerPath); err != nil || !found || got != want {
				t.Errorf("ReadAttemptMarker() = %+v, %v, %v; want %+v", got, found, err, want)
			}
			dir := filepath.Join("a", "attempt-1")
			paths := []string{AttemptPromptPath(dir), AttemptVerdictPath(dir), AttemptEnvelopePath(dir), AttemptAppliedPath(dir)}
			for i, name := range []string{"prompt.md", filepath.Join("agent", "verdict.yaml"), "envelope.json", "applied"} {
				if paths[i] != filepath.Join(dir, name) {
					t.Errorf("attempt file %d = %q; want %s in %s", i, paths[i], name, dir)
				}
			}
		}},
		{"a rewrite swaps in a new attempt.json", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "attempt.json")
			if err := WriteAttempt(dir, attempt(1)); err != nil {
				t.Fatal(err)
			}
			// A path stat on Windows reads the file ID only when compared, after the swap,
			// so the ID is read through a handle, closed before the swap.
			record, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			before, err := record.Stat()
			if err := errors.Join(err, record.Close()); err != nil {
				t.Fatal(err)
			}
			extended := attempt(1)
			extended.Deadline = deadline.Add(time.Hour)
			if err := WriteAttempt(dir, extended); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := ReadAttempt(dir); err != nil || os.SameFile(before, after) || !got.Deadline.Equal(extended.Deadline) {
				t.Errorf("rewritten attempt = %+v, %v, same file %v; want the new deadline in a new file", got, err, os.SameFile(before, after))
			}
		}},
		{"envelope, applied mark and marker come and go", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "attempt-1")
			envelope := TacklerEnvelope{Verdict: TacklerVerdictResume, Reason: "r", Goto: "B", Attempt: 1, AttemptDir: dir}
			if _, found, err := ReadAttemptEnvelope[TacklerEnvelope](dir); found || err != nil {
				t.Errorf("ReadAttemptEnvelope(absent) = _, %v, %v; want false, nil", found, err)
			}
			if applied, err := AttemptApplied(dir); applied || err != nil {
				t.Errorf("AttemptApplied() before the mark = %v, %v; want false, nil", applied, err)
			}
			if err := errors.Join(MarkAttemptApplied(dir), WriteAttemptEnvelope(dir, envelope)); err != nil {
				t.Fatal(err)
			}
			if got, found, err := ReadAttemptEnvelope[TacklerEnvelope](dir); err != nil || !found || got != envelope {
				t.Errorf("ReadAttemptEnvelope() = %+v, %v, %v; want %+v", got, found, err, envelope)
			}
			if applied, err := AttemptApplied(dir); !applied || err != nil {
				t.Errorf("AttemptApplied() after the mark = %v, %v; want true, nil", applied, err)
			}
			markerPath := filepath.Join(dir, "scratch", "marker.json")
			if err := errors.Join(RemoveAttemptMarker(markerPath), WriteAttemptMarker(markerPath, AttemptMarker{Attempt: 1}), RemoveAttemptMarker(markerPath)); err != nil {
				t.Errorf("removing an absent and a written marker = %v; want nil", err)
			}
			if _, found, err := ReadAttemptMarker(markerPath); found || err != nil {
				t.Errorf("ReadAttemptMarker() after the removal = _, %v, %v; want false, nil", found, err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// requireSnapshotEquality fails the test unless two snapshots are equal exactly when HEAD, branch and dirty contents are.
func requireSnapshotEquality(t *testing.T) {
	t.Helper()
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
}
