// rowstore_test.go covers the row fixer's record store.
// It pins the round trip through records.json, the keys a newer binary wrote, the live record and the terminal mark.
// It also pins the visit directory's name and the decode of a records file read from a git tree.

package gatefixer

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRowStore pins the records file's round trip and its keeping of unknown keys, the live read and the terminal mark of one guid.
func TestRowStore(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RecordsRoundTripAndSaveRewritesByGuid", func(t *testing.T) {
		t.Parallel()
		store := newRowStore(t.TempDir(), "verify")
		first := Record{StrandGUID: "a", SpawnedAt: "1970-01-01T00:00:00Z", ReportPath: "/r/report-1.md", ReplyPath: "/r/reply-1.md"}
		if err := store.Save(&first); err != nil {
			t.Fatalf("Save(a) error = %v; want none", err)
		}
		if err := store.Save(&Record{StrandGUID: "b"}); err != nil {
			t.Fatalf("Save(b) error = %v; want none", err)
		}
		first.EventsOffset = 42
		if err := store.Save(&first); err != nil {
			t.Fatalf("Save(a again) error = %v; want none", err)
		}

		records, err := store.load()
		if err != nil || len(records) != 2 || records[0] != first || records[1].StrandGUID != "b" {
			t.Errorf("load() = %+v, %v; want a rewritten in place, then b", records, err)
		}
		if spent, interrupted, err := store.budget(); err != nil || spent != 2 || interrupted != 0 {
			t.Errorf("budget() = %d spent, %d interrupted, %v; want 2 and 0", spent, interrupted, err)
		}
		if report, reply := store.reportPath(3), store.replyPath(3); !strings.HasSuffix(report, "verify/report-3.md") || !strings.HasSuffix(reply, "verify/reply-3.md") {
			t.Errorf("reportPath(3) = %q, replyPath(3) = %q; want report-3.md and reply-3.md in the entry directory", report, reply)
		}
	})

	t.Run("AnUnknownKeyInTheFileSurvivesARewrite", func(t *testing.T) {
		t.Parallel()
		store := newRowStore(t.TempDir(), "verify")
		if err := store.Save(&Record{StrandGUID: "a", Status: StatusDone}); err != nil {
			t.Fatalf("Save(a) error = %v; want none", err)
		}
		seeded := `[{"strandGuid":"a","spawnedAt":"","status":"done","fromNewerBinary":"keep me"}]`
		if err := os.WriteFile(store.recordsPath(), []byte(seeded), 0o644); err != nil {
			t.Fatalf("seed records file: %v", err)
		}

		if err := store.Save(&Record{StrandGUID: "b"}); err != nil {
			t.Fatalf("Save(b) error = %v; want none", err)
		}
		data, err := os.ReadFile(store.recordsPath())
		if err != nil || !strings.Contains(string(data), `"fromNewerBinary": "keep me"`) {
			t.Errorf("records file = %q, %v; want the unknown key kept", data, err)
		}
	})

	t.Run("LiveReturnsOnlyARecordWithNoTerminalStatus", func(t *testing.T) {
		t.Parallel()
		store := newRowStore(t.TempDir(), "verify")
		if live, err := store.Live(); err != nil || live != nil {
			t.Fatalf("Live() on an absent file = %+v, %v; want nil", live, err)
		}
		for _, rec := range []Record{{StrandGUID: "old", Status: StatusDone}, {StrandGUID: "now"}, {StrandGUID: "dead", Status: StatusDead}} {
			if err := store.Save(&rec); err != nil {
				t.Fatalf("Save(%s) error = %v; want none", rec.StrandGUID, err)
			}
		}
		if live, err := store.Live(); err != nil || live == nil || live.StrandGUID != "now" {
			t.Errorf("Live() = %+v, %v; want the record now", live, err)
		}
	})

	t.Run("MarkTerminalChangesOneRecordAndRefusesAnUnknownGuid", func(t *testing.T) {
		t.Parallel()
		store := newRowStore(t.TempDir(), "verify")
		for _, guid := range []string{"a", "b"} {
			if err := store.Save(&Record{StrandGUID: guid}); err != nil {
				t.Fatalf("Save(%s) error = %v; want none", guid, err)
			}
		}
		timedOut := fixerOutcome{status: StatusDead, deadReason: DeadReasonTimeout, endedAt: time.Unix(1800, 0)}
		if err := store.markTerminal("a", timedOut, VerdictHandedBack); err != nil {
			t.Fatalf("markTerminal(a) error = %v; want none", err)
		}
		records, _ := store.load()
		want := Record{StrandGUID: "a", Status: StatusDead, DeadReason: DeadReasonTimeout, EndedAt: "1970-01-01T00:30:00Z", Verdict: VerdictHandedBack}
		if records[0] != want || records[1] != (Record{StrandGUID: "b"}) {
			t.Errorf("records = %+v; want a as %+v and b untouched", records, want)
		}
		if err := store.markTerminal("a", fixerOutcome{status: StatusDead, deadReason: DeadReasonDied}, VerdictPassed); err != nil {
			t.Fatalf("markTerminal(a again) error = %v; want none", err)
		}
		records, _ = store.load()
		if records[0].EndedAt != want.EndedAt || records[0].DeadReason != DeadReasonDied || records[0].Verdict != VerdictPassed {
			t.Errorf("record a after a mark with no end time = %+v; want its end time kept and the new reason and verdict", records[0])
		}
		later := fixerOutcome{status: StatusDead, deadReason: DeadReasonDied, endedAt: time.Unix(3600, 0)}
		if err := store.markTerminal("a", later, VerdictPassed); err != nil {
			t.Fatalf("markTerminal(a, later end) error = %v; want none", err)
		}
		records, _ = store.load()
		if records[0].EndedAt != want.EndedAt {
			t.Errorf("record a after a mark with a later end time = %+v; want its first end time kept", records[0])
		}
		if err := store.markTerminal("missing", fixerOutcome{status: StatusDone}, ""); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Errorf("markTerminal(missing) error = %v; want one naming the guid", err)
		}
	})

	t.Run("MarkEndedStoresAnEndTimeOnceAndLeavesTheRecordLive", func(t *testing.T) {
		t.Parallel()
		store := newRowStore(t.TempDir(), "verify")
		if err := store.Save(&Record{StrandGUID: "a"}); err != nil {
			t.Fatalf("Save(a) error = %v; want none", err)
		}
		for _, endedAt := range []time.Time{{}, time.Unix(1800, 0), time.Unix(3600, 0)} {
			if err := store.markEnded("a", endedAt); err != nil {
				t.Fatalf("markEnded(a, %v) error = %v; want none", endedAt, err)
			}
		}
		records, _ := store.load()
		if want := (Record{StrandGUID: "a", EndedAt: "1970-01-01T00:30:00Z"}); records[0] != want {
			t.Errorf("record a after three marks = %+v; want %+v, the first end time kept and no status set", records[0], want)
		}
		if err := store.markEnded("missing", time.Unix(1800, 0)); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Errorf("markEnded(missing) error = %v; want one naming the guid", err)
		}
	})

	t.Run("VisitRowReadsTheRowOfAVisitDirName", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			want   string
			wantOK bool
		}{
			{"Darn-Write-3-1", "Darn-Write", true},
			{"Plan-Write-12-0", "Plan-Write", true},
			{"Darn-Write-x-0", "", false},
			{"Darn-Write--0", "", false},
			{"3-0", "", false},
			{"-3-0", "", false},
		}
		for _, tt := range tests {
			if got, ok := VisitRow(tt.name); got != tt.want || ok != tt.wantOK {
				t.Errorf("VisitRow(%q) = %q, %v; want %q, %v", tt.name, got, ok, tt.want, tt.wantOK)
			}
		}
	})

	t.Run("ParseRecordsAcceptsAnUnknownKey", func(t *testing.T) {
		t.Parallel()
		records, err := ParseRecords([]byte(`[{"strandGuid":"a","spawnedAt":"1970-01-01T00:00:00Z","status":"done","endedAt":"1970-01-01T00:05:00Z","verdict":"passed","fromNewerBinary":1}]`))
		want := Record{StrandGUID: "a", SpawnedAt: "1970-01-01T00:00:00Z", Status: StatusDone, EndedAt: "1970-01-01T00:05:00Z", Verdict: VerdictPassed}
		if err != nil || len(records) != 1 || records[0] != want {
			t.Errorf("ParseRecords() = %+v, %v; want [%+v]", records, err, want)
		}
	})
}
