// hubevents_test.go covers the record's appends, its pruning by age, its by-line-id replay and digest.md, with git off.
// It also covers the importance mark and the report flush's named ids.

package hubevents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// readWebLog returns the lines of the web log in boltDir, in file order.
func readWebLog(t *testing.T, boltDir string) []hubevents.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(boltDir, filepath.FromSlash(hubevents.WebLogFileRel)))
	if err != nil {
		t.Fatalf("ReadFile(web log) = %v; want nil", err)
	}
	var events []hubevents.Event
	for _, raw := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var event hubevents.Event
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatalf("Unmarshal(%q) = %v; want nil", raw, err)
		}
		events = append(events, event)
	}
	return events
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

	t.Run("AnAppendRendersTheDigestOfTheLastDaysImportantEvents", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		old := `{"time":"` + stamp.Add(-48*time.Hour).Format(time.RFC3339) + `","id":"old","machine":"septim","actor":"ly:DOBBY","slug":"alpha","kind":"landing","what":"landed long ago","why":""}`
		seedRecord(t, boltDir, old)
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time { return stamp }}
		alpha := hubevents.Entry{Handle: "T1", Slug: "alpha"}

		recorder.Append(
			hubevents.Draft{Actor: "ly:DOBBY", Entry: alpha, Kind: hubevents.KindLanding, What: "landed alpha on main"},
			hubevents.Draft{Actor: "ly:DOBBY", Entry: alpha, Kind: hubevents.KindChase, What: "chased the orch about alpha"},
			hubevents.Draft{Actor: "ly:orch", Kind: hubevents.KindBoardWrite, What: "created B2 note-b (note)", Why: "a bug seen"},
		)

		data, err := os.ReadFile(hubevents.DigestFilePath(boltDir))
		if err != nil {
			t.Fatalf("ReadFile(digest.md) = %v; want the digest the append rendered", err)
		}
		digest := string(data)
		for _, want := range []string{"landed alpha on main", "created B2 note-b (note), because a bug seen"} {
			if !strings.Contains(digest, want) {
				t.Errorf("digest.md = %q; want it to hold %q", digest, want)
			}
		}
		for _, unwanted := range []string{"chased the orch about alpha", "landed long ago"} {
			if strings.Contains(digest, unwanted) {
				t.Errorf("digest.md = %q; want no %q, a routine event or one past the day", digest, unwanted)
			}
		}
	})

	t.Run("AWebLineGoesToTheWebLogAlone", func(t *testing.T) {
		t.Parallel()
		boltDir := t.TempDir()
		seedRecord(t, boltDir, eventLine("kept", stamp, hubevents.KindBoardWrite))
		recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time { return stamp }}

		err := recorder.AppendWeb(hubevents.Draft{Actor: "ly:alpha:darn", Entry: hubevents.Entry{Slug: "alpha"}, Kind: hubevents.KindWebSearch, What: "landlock abi", Session: "s1"})
		if err != nil {
			t.Fatalf("AppendWeb() = %v; want nil", err)
		}

		web := readWebLog(t, boltDir)
		if len(web) != 1 {
			t.Fatalf("web log = %+v; want the one appended line", web)
		}
		want := hubevents.Event{Time: stamp, ID: web[0].ID, Machine: "neve", Actor: "ly:alpha:darn", Entry: hubevents.Entry{Slug: "alpha"}, Kind: hubevents.KindWebSearch, What: "landlock abi", Session: "s1"}
		if web[0].ID == "" || !reflect.DeepEqual(web[0], want) {
			t.Errorf("web log line = %+v; want %+v", web[0], want)
		}
		span, err := hubevents.ReadSpan(boltDir, time.Time{})
		if err != nil {
			t.Fatalf("ReadSpan() = %v; want nil", err)
		}
		if got := eventIDs(span.Events); !slices.Equal(got, []string{"kept"}) {
			t.Errorf("event record ids = %v; want [kept], untouched by the web line", got)
		}
		if _, err := os.Stat(hubevents.DigestFilePath(boltDir)); !os.IsNotExist(err) {
			t.Errorf("Stat(digest.md) error = %v; want no digest rendered by a web line", err)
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

// TestReplayerMergesByLineID pins the replay of a diverged commit of the record and the web log onto origin's:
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
	webShared := eventLine("web-shared", at(5), hubevents.KindWebSearch)
	webPath := filepath.Join(dir, filepath.FromSlash(hubevents.WebLogFileRel))
	if err := os.MkdirAll(filepath.Dir(webPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(webPath), err)
	}
	if err := os.WriteFile(webPath, join(webShared, eventLine("web-origin", at(25), hubevents.KindWebFetch)), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", webPath, err)
	}
	req := fabriclayout.ReplayRequest{Dir: dir, Files: []fabriclayout.ReplayFile{{
		Path:   hubevents.FileRel,
		Base:   join(pruned),
		Before: join(pruned, shared),
		After:  join(shared, eventLine("local-4", at(40), hubevents.KindReplayLost), eventLine("local-1", at(15), hubevents.KindBoardWrite), eventLine("a-tie", at(30), hubevents.KindBoardWrite)),
	}, {
		Path:   hubevents.WebLogFileRel,
		Base:   join(webShared),
		Before: join(webShared),
		After:  join(webShared, eventLine("web-local", at(15), hubevents.KindWebSearch)),
	}}}
	replayer := hubevents.Replayer{}
	if !replayer.Claims(hubevents.FileRel) || !replayer.Claims(hubevents.WebLogFileRel) || !replayer.Claims(hubevents.DigestFileRel) || replayer.Claims("board.json") {
		t.Errorf("Claims() claims %q, %q, %q or board.json wrongly; want the record, the web log and digest.md alone", hubevents.FileRel, hubevents.WebLogFileRel, hubevents.DigestFileRel)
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
	wantWeb := []string{"web-shared", "web-local", "web-origin"}
	if got := eventIDs(readWebLog(t, dir)); !slices.Equal(got, wantWeb) {
		t.Errorf("merged web log ids = %v; want %v", got, wantWeb)
	}
	if _, err := os.Stat(hubevents.DigestFilePath(dir)); err != nil {
		t.Errorf("Stat(digest.md) = %v; want the digest rendered from the merged record", err)
	}

	again, err := replayer.Apply(req)
	if err != nil || !again.Empty {
		t.Errorf("second Apply() = %+v, %v; want an empty replay, since origin holds the commit's change", again, err)
	}

	digestBefore, err := os.ReadFile(hubevents.DigestFilePath(dir))
	if err != nil {
		t.Fatalf("ReadFile(digest.md) = %v; want nil", err)
	}
	webOnly := fabriclayout.ReplayRequest{Dir: dir, Files: []fabriclayout.ReplayFile{{
		Path:   hubevents.WebLogFileRel,
		Base:   join(webShared),
		Before: join(webShared),
		After:  join(webShared, eventLine("web-late", at(50), hubevents.KindWebFetch)),
	}}}
	if _, err := replayer.Apply(webOnly); err != nil {
		t.Fatalf("Apply(web log alone) = %v; want nil", err)
	}
	span, err = hubevents.ReadSpan(dir, time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan() = %v; want nil", err)
	}
	if got := eventIDs(span.Events); !slices.Equal(got, want) {
		t.Errorf("event ids after a web-log-only replay = %v; want %v, the record untouched", got, want)
	}
	digestAfter, err := os.ReadFile(hubevents.DigestFilePath(dir))
	if err != nil || !slices.Equal(digestAfter, digestBefore) {
		t.Errorf("digest.md after a web-log-only replay = %q, %v; want %q unchanged", digestAfter, err, digestBefore)
	}
	wantWeb = []string{"web-shared", "web-local", "web-origin", "web-late"}
	if got := eventIDs(readWebLog(t, dir)); !slices.Equal(got, wantWeb) {
		t.Errorf("web log ids after a web-log-only replay = %v; want %v", got, wantWeb)
	}
}

// TestImportant pins which events the operator's digest keeps, by kind, class and actor.
func TestImportant(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		event hubevents.Event
		want  bool
	}{
		{"ALandingIsImportant", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindLanding}, true},
		{"AKnockOffPostIsImportant", hubevents.Event{Actor: "ly:orch", Kind: hubevents.KindKnockOff}, true},
		{"ARunStartIsImportant", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindRunStart}, true},
		{"AnActionsStartIsImportant", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindActionStart}, true},
		{"AnActionsSettlingIsImportant", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindActionSettle}, true},
		{"ASettleIsImportant", hubevents.Event{Actor: "ly:orch", Kind: hubevents.KindSettle}, true},
		{"ATacklersSettleIsImportant", hubevents.Event{Actor: "tackler", Kind: hubevents.KindSettle}, true},
		{"AGoRuleSettleIsRoutine", hubevents.Event{Actor: "go-rule", Kind: hubevents.KindSettle}, false},
		{"ADobbysTriageIsRoutine", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindTriage}, false},
		{"AColdAgentsSettleIsImportantWhateverItsKind", hubevents.Event{Actor: "ly:alpha:piecer", Kind: hubevents.KindRunNotice, Class: hubevents.ClassLymSettle}, true},
		{"ATriageAgentsBoardWriteIsImportant", hubevents.Event{Actor: "ly:alpha:triage", Kind: hubevents.KindBoardWrite}, true},
		{"AChaseIsRoutine", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindChase, Class: hubevents.ClassChase}, false},
		{"AConfigChangeIsRoutineEvenTheOperators", hubevents.Event{Actor: hubevents.ActorOperator, Kind: hubevents.KindConfigChange}, false},
		{"AnOrchsSlackPostIsRoutine", hubevents.Event{Actor: "ly:orch", Kind: hubevents.KindSlackPost}, false},
		{"TheOperatorsBoardWriteIsImportant", hubevents.Event{Actor: hubevents.ActorOperator, Kind: hubevents.KindBoardWrite}, true},
		{"TheOrchsBoardWriteIsImportant", hubevents.Event{Actor: "ly:orch", Kind: hubevents.KindBoardWrite}, true},
		{"ANumberedArbitersBoardWriteIsImportant", hubevents.Event{Actor: "ly:alpha:arbiter-2", Kind: hubevents.KindBoardWrite}, true},
		{"ABareTacklerRoleIsImportant", hubevents.Event{Actor: "tackler", Kind: hubevents.KindBoardWrite}, true},
		{"AProgramsBoardWriteIsRoutine", hubevents.Event{Actor: "ly:DOBBY", Kind: hubevents.KindBoardWrite}, false},
		{"ADriversBoardWriteIsRoutine", hubevents.Event{Actor: "ly:alpha:driver", Kind: hubevents.KindBoardWrite}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := hubevents.Important(tt.event); got != tt.want {
				t.Errorf("Important(%+v) = %t; want %t", tt.event, got, tt.want)
			}
		})
	}
}

// TestReportFlushIDs pins the report flush event's what and the ids read back from it.
func TestReportFlushIDs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if got, want := hubevents.ReportFlushWhat([]string{"a1", "b2"}), "reported 2 batched events to the orch: a1, b2"; got != want {
		t.Errorf("ReportFlushWhat() = %q; want %q", got, want)
	}
	tests := []struct {
		name  string
		event hubevents.Event
		want  []string
	}{
		{"AFlushNamesItsIDs", hubevents.Event{Kind: hubevents.KindReportFlush, What: "reported 2 batched events to the orch: a1, b2"}, []string{"a1", "b2"}},
		{"AnOlderFlushNamesNone", hubevents.Event{Kind: hubevents.KindReportFlush, What: "reported 3 batched events to the orch"}, nil},
		{"AnotherKindNamesNone", hubevents.Event{Kind: hubevents.KindLanding, What: "landed: a1"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := hubevents.ReportFlushIDs(tt.event); !slices.Equal(got, tt.want) {
				t.Errorf("ReportFlushIDs(%q) = %q; want %q", tt.event.What, got, tt.want)
			}
		})
	}
}

// TestEventJSONKeepsUnknownKeys pins the line's JSON form: known keys first, then the unknown ones in key order.
// It pins the run event's class, beam and delivery keys, and an older line without them reading with them empty.
// It also pins that a knock-off an earlier build recorded as severe-post reads with the knock-off kind.
func TestEventJSONKeepsUnknownKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	event := hubevents.Event{Time: stamp, ID: "abc", Machine: "neve", Actor: "operator", Kind: "board-write", What: "x", Why: "y",
		Unknown: map[string]json.RawMessage{"zeta": json.RawMessage(`2`), "alpha": json.RawMessage(`"one"`)}}
	runEvent := hubevents.Event{Time: stamp, ID: "def", Machine: "neve", Actor: "ly:DOBBY", Entry: hubevents.Entry{Slug: "task"}, Kind: "landing", What: "x", Why: "",
		Class: hubevents.ClassLanding, Beam: "prime", Delivery: hubevents.DeliveryBatched}
	webEvent := hubevents.Event{Time: stamp, ID: "jkl", Machine: "neve", Actor: "ly:task:darn", Entry: hubevents.Entry{Slug: "task"}, Kind: hubevents.KindWebFetch, What: "https://example.org/a", Session: "s1"}

	tests := []struct {
		name  string
		event hubevents.Event
		want  string
	}{
		{"UnknownKeysFollowTheKnownOnes", event, `{"time":"2026-12-01T12:00:00Z","id":"abc","machine":"neve","actor":"operator","kind":"board-write","what":"x","why":"y","alpha":"one","zeta":2}`},
		{"ARunEventCarriesItsClassBeamAndDelivery", runEvent, `{"time":"2026-12-01T12:00:00Z","id":"def","machine":"neve","actor":"ly:DOBBY","slug":"task","kind":"landing","what":"x","why":"","class":"landing","beam":"prime","delivery":"batched"}`},
		{"AWebLineCarriesItsSession", webEvent, `{"time":"2026-12-01T12:00:00Z","id":"jkl","machine":"neve","actor":"ly:task:darn","slug":"task","kind":"web-fetch","what":"https://example.org/a","why":"","session":"s1"}`},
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
			if back.Class != tt.event.Class || back.Beam != tt.event.Beam || back.Delivery != tt.event.Delivery || back.Session != tt.event.Session || len(back.Unknown) != len(tt.event.Unknown) {
				t.Errorf("Unmarshal(Marshal()) = %+v; want %+v", back, tt.event)
			}
		})
	}

	const earlierKnockOff = `{"time":"2026-12-01T12:00:00Z","id":"ghi","machine":"neve","actor":"ly:DOBBY","kind":"severe-post","what":"x","why":""}`
	var earlier hubevents.Event
	if err := json.Unmarshal([]byte(earlierKnockOff), &earlier); err != nil || earlier.Kind != "knock-off" {
		t.Errorf("Unmarshal(%s) = kind %q, %v; want kind knock-off, nil", earlierKnockOff, earlier.Kind, err)
	}
}
