// hubevents_test.go covers the event record's appends, its pruning by age and its by-line-id replay, with git off.

package hubevents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stamp is the time every test's clock starts at.
var stamp = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// seedRecord writes the record in boltDir holding lines, one JSON object each.
func seedRecord(t *testing.T, boltDir string, lines ...string) {
	t.Helper()
	path := hubevents.FilePath(boltDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// eventLine returns one record line with the given id, time and kind.
func eventLine(id string, at time.Time, kind string) string {
	return `{"time":"` + at.Format(time.RFC3339) + `","id":"` + id + `","machine":"septim","actor":"operator","kind":"` + kind + `","what":"x","why":""}`
}

// eventIDs returns the id of each event in order.
func eventIDs(events []hubevents.Event) []string {
	ids := make([]string, len(events))
	for i, event := range events {
		ids[i] = event.ID
	}
	return ids
}

// TestRecorderAppends pins the appends of two writers, where one holds the board's write lock.
// It also pins the pruning past the retention bound and the unknown key a rewrite keeps.
// It pins an append that waits out a held lock.
func TestRecorderAppends(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("TwoWritersPruneAndKeepAnUnknownKey", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		recent := `{"time":"` + stamp.Add(-24*time.Hour).Format(time.RFC3339) + `","id":"recent","machine":"septim","actor":"operator","kind":"board-write","what":"x","why":"","extra":{"a":1}}`
		seedRecord(t, boltDir,
			eventLine("old", stamp.Add(-16*24*time.Hour), hubevents.KindBoardWrite),
			eventLine("edge", stamp.Add(-14*24*time.Hour-time.Hour), hubevents.KindBoardWrite),
			recent,
		)
		clock := stamp
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time {
			clock = clock.Add(time.Second)
			return clock
		}}

		lockPath, err := fabricengine.BoltLockPath(boltDir, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("BoltLockPath() = %v; want nil", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireWriteLock() = %v; want nil", err)
		}
		recorder.AppendHeld(hubevents.Draft{Actor: "loom:orch", Entry: hubevents.Entry{Handle: "T4", Slug: "my-task"}, Kind: hubevents.KindBoardWrite, What: "created T4 my-task (task)", Why: "asked"})
		if err := held.Release(); err != nil {
			t.Fatalf("Release() = %v; want nil", err)
		}
		recorder.Append(hubevents.Draft{Actor: hubevents.ActorOperator, Kind: hubevents.KindIntakeClose, What: "closed issue #3 as not planned", Why: "Noise."})

		span, err := hubevents.ReadSpan(boltDir, time.Time{})
		if err != nil {
			t.Fatalf("ReadSpan() = %v; want nil", err)
		}
		if len(span.Events) != 3 || span.Events[0].ID != "recent" {
			t.Fatalf("ReadSpan() ids = %v; want recent and the two appended lines, the lines past the bound pruned", eventIDs(span.Events))
		}
		if got := string(span.Events[0].Unknown["extra"]); got != `{"a":1}` {
			t.Errorf("recent line's extra = %q; want {\"a\":1} kept through the rewrite", got)
		}
		if !span.Start.Equal(stamp.Add(-24 * time.Hour)) {
			t.Errorf("ReadSpan().Start = %s; want the recent line's time", span.Start)
		}
		held1, appended := span.Events[1], span.Events[2]
		want1 := hubevents.Event{Time: stamp.Add(time.Second), ID: held1.ID, Machine: "neve", Actor: "loom:orch", Entry: hubevents.Entry{Handle: "T4", Slug: "my-task"}, Kind: hubevents.KindBoardWrite, What: "created T4 my-task (task)", Why: "asked"}
		if held1.ID == "" || !held1.Time.Equal(want1.Time) || held1.Machine != want1.Machine || held1.Actor != want1.Actor || held1.Entry != want1.Entry || held1.Kind != want1.Kind || held1.What != want1.What || held1.Why != want1.Why {
			t.Errorf("held writer's event = %+v; want %+v", held1, want1)
		}
		if appended.Kind != hubevents.KindIntakeClose || appended.Why != "Noise." || !appended.Time.Equal(stamp.Add(2*time.Second)) || appended.Entry != (hubevents.Entry{}) {
			t.Errorf("locking writer's event = %+v; want the intake close at the clock's second tick with no entry", appended)
		}
	})

	t.Run("ALinePastTheBoundByLessThanADayIsKept", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		seedRecord(t, boltDir, eventLine("edge", stamp.Add(-14*24*time.Hour-time.Hour), hubevents.KindBoardWrite))
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time { return stamp }}

		recorder.Append(hubevents.Draft{Actor: hubevents.ActorOperator, Kind: hubevents.KindBoardWrite, What: "x"})

		span, err := hubevents.ReadSpan(boltDir, time.Time{})
		if err != nil {
			t.Fatalf("ReadSpan() = %v; want nil", err)
		}
		if len(span.Events) != 2 || span.Events[0].ID != "edge" {
			t.Errorf("ReadSpan() ids = %v; want edge kept beside the appended line", eventIDs(span.Events))
		}
	})

	t.Run("TheDraftsOfOneAppendReadBackInTheirOrder", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time { return stamp }}
		want := []string{"first", "second", "third", "fourth", "fifth", "sixth"}
		var drafts []hubevents.Draft
		for _, what := range want {
			drafts = append(drafts, hubevents.Draft{Actor: hubevents.ActorOperator, Kind: hubevents.KindReplayLost, What: what})
		}

		recorder.Append(drafts...)

		span, err := hubevents.ReadSpan(boltDir, time.Time{})
		if err != nil {
			t.Fatalf("ReadSpan() = %v; want nil", err)
		}
		var got []string
		for _, event := range span.Events {
			got = append(got, event.What)
		}
		if !slices.Equal(got, want) {
			t.Errorf("ReadSpan() events = %q; want %q", got, want)
		}
	})

	t.Run("AnAppendThatWaitsOutAHeldLockWritesNothing", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		lockPath, err := fabricengine.BoltLockPath(boltDir, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("BoltLockPath() = %v; want nil", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireWriteLock() = %v; want nil", err)
		}
		t.Cleanup(func() { _ = held.Release() })
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, LockWait: 20 * time.Millisecond}

		if err := recorder.Append(hubevents.Draft{Actor: hubevents.ActorOperator, Kind: hubevents.KindBoardWrite, What: "x"}); err == nil {
			t.Errorf("Append() = nil; want the held lock's error")
		}

		if _, err := os.Stat(hubevents.FilePath(boltDir)); !os.IsNotExist(err) {
			t.Errorf("Stat(record) error = %v; want the record absent", err)
		}
	})
}

// TestReplayerMergesByLineID pins the replay of a diverged record commit onto origin's record:
// origin's lines, plus the commit's added lines, less the lines it pruned, in time and then id order.
func TestReplayerMergesByLineID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := func(minutes int) time.Time { return stamp.Add(time.Duration(minutes) * time.Minute) }
	join := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

	pruned := eventLine("pruned", at(0), hubevents.KindBoardWrite)
	shared := eventLine("shared", at(20), hubevents.KindBoardWrite)
	dir := t.TempDir()
	seedRecord(t, dir, pruned, eventLine("origin-1", at(10), hubevents.KindBoardWrite), shared, eventLine("origin-3", at(30), hubevents.KindBoardWrite))
	req := fabriclayout.ReplayRequest{Dir: dir, Files: []fabriclayout.ReplayFile{{
		Path:   hubevents.FileRel,
		Base:   join(pruned),
		Before: join(pruned, shared),
		After:  join(shared, eventLine("local-4", at(40), hubevents.KindReplayLost), eventLine("local-1", at(15), hubevents.KindBoardWrite), eventLine("a-tie", at(30), hubevents.KindBoardWrite)),
	}}}
	replayer := hubevents.Replayer{}
	if !replayer.Claims(hubevents.FileRel) || replayer.Claims("board.json") {
		t.Errorf("Claims() claims %q or board.json wrongly; want the record alone", hubevents.FileRel)
	}

	result, err := replayer.Apply(req)
	if err != nil {
		t.Fatalf("Apply() = %v; want nil", err)
	}
	if result.Empty || len(result.Lost) != 0 || len(result.Refused) != 0 {
		t.Errorf("Apply() = %+v; want a non-empty replay that loses and refuses nothing", result)
	}
	span, err := hubevents.ReadSpan(dir, time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan() = %v; want nil", err)
	}
	want := []string{"origin-1", "local-1", "shared", "a-tie", "origin-3", "local-4"}
	if got := eventIDs(span.Events); !slices.Equal(got, want) {
		t.Errorf("merged ids = %v; want %v", got, want)
	}

	again, err := replayer.Apply(req)
	if err != nil || !again.Empty {
		t.Errorf("second Apply() = %+v, %v; want an empty replay, since origin holds the commit's change", again, err)
	}
}

// TestEventJSONKeepsUnknownKeys pins the line's JSON form: known keys first, then the unknown ones in key order.
// It pins the run event's class, beam and delivery keys, and an older line without them reading with them empty.
func TestEventJSONKeepsUnknownKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	event := hubevents.Event{Time: stamp, ID: "abc", Machine: "neve", Actor: "operator", Kind: "board-write", What: "x", Why: "y",
		Unknown: map[string]json.RawMessage{"zeta": json.RawMessage(`2`), "alpha": json.RawMessage(`"one"`)}}
	runEvent := hubevents.Event{Time: stamp, ID: "def", Machine: "neve", Actor: "ly:DOBBY", Entry: hubevents.Entry{Slug: "task"}, Kind: "landing", What: "x", Why: "",
		Class: hubevents.ClassLanding, Beam: "prime", Delivery: hubevents.DeliveryBatched}

	tests := []struct {
		name  string
		event hubevents.Event
		want  string
	}{
		{"UnknownKeysFollowTheKnownOnes", event, `{"time":"2026-12-01T12:00:00Z","id":"abc","machine":"neve","actor":"operator","kind":"board-write","what":"x","why":"y","alpha":"one","zeta":2}`},
		{"ARunEventCarriesItsClassBeamAndDelivery", runEvent, `{"time":"2026-12-01T12:00:00Z","id":"def","machine":"neve","actor":"ly:DOBBY","slug":"task","kind":"landing","what":"x","why":"","class":"landing","beam":"prime","delivery":"batched"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := json.Marshal(tt.event)
			if err != nil {
				t.Fatalf("Marshal() = %v; want nil", err)
			}
			if string(got) != tt.want {
				t.Errorf("Marshal() = %s; want %s", got, tt.want)
			}
			var back hubevents.Event
			if err := json.Unmarshal(got, &back); err != nil {
				t.Fatalf("Unmarshal() = %v; want nil", err)
			}
			if back.Class != tt.event.Class || back.Beam != tt.event.Beam || back.Delivery != tt.event.Delivery || len(back.Unknown) != len(tt.event.Unknown) {
				t.Errorf("Unmarshal(Marshal()) = %+v; want %+v", back, tt.event)
			}
		})
	}
}
