// sessionusage_test.go covers the session usage writer, the session-end hook and the launch estimate,
// with a fake transcript reader and a fake pricer.

package shedadapters

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeTranscripts is a TranscriptReader over scripted sessions, with scripted failures.
// Every located session reads as session, unless sessions holds a read for its id.
type fakeTranscripts struct {
	located   []shuttleengine.LocatedSession
	locateErr error
	session   shuttleengine.SessionRead
	sessions  map[string]shuttleengine.SessionRead
	readErr   error
}

func (f fakeTranscripts) LocateSessions(string) ([]shuttleengine.LocatedSession, error) {
	return f.located, f.locateErr
}

func (f fakeTranscripts) ReadSession(located shuttleengine.LocatedSession) (shuttleengine.SessionRead, error) {
	if read, ok := f.sessions[located.ID]; ok {
		return read, f.readErr
	}
	return f.session, f.readErr
}

// fakePricer prices a message at a per-token rate by model, and has no price for a model not in the map.
type fakePricer map[string]float64

func (p fakePricer) PriceMessage(model string, usage shuttleengine.MessageUsage) (float64, bool) {
	rate, ok := p[model]
	return float64(usage.Input+usage.CacheWrite+usage.CacheRead+usage.Output) * rate, ok
}

// assistantMessage returns an assistant entry of model carrying the given counts.
func assistantMessage(model string, input, cacheWrite, cacheRead, output int) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{
		Role: shuttleengine.EntryAssistant, Model: model,
		Usage: &shuttleengine.MessageUsage{Input: input, CacheWrite: cacheWrite, CacheRead: cacheRead, Output: output},
	}
}

func TestRecordSessionUsage(t *testing.T) {
	// Runs serially because it captures the process-global logger output.
	tiergate.Require(t, 0)

	int64Ptr := func(n int64) *int64 { return &n }
	floatPtr := func(f float64) *float64 { return &f }
	started := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	end := shuttleengine.SessionEnd{
		SessionID: "sess-1", Engine: "claude", Role: "implementer", Model: "opus", Worktree: "/wt",
		StartedAt: started, EndedAt: started.Add(5 * time.Minute), Outcome: shuttleengine.OutcomeDone,
		Usage: shuttleengine.SessionUsage{Known: true, SplitKnown: true, Input: 7, CacheWrite: 1, CacheRead: 70, Output: 3, Version: "2.1.358"},
	}
	located := []shuttleengine.LocatedSession{{TranscriptRef: shuttleengine.TranscriptRef{ID: "other.jsonl"}}, {TranscriptRef: shuttleengine.TranscriptRef{ID: "sess-1.jsonl"}}}
	prices := fakePricer{"m1": 1, "m2": 2}
	base := shedrun.SessionUsageRecord{
		SessionID: "sess-1", Row: "Implement", Role: "implementer", Model: "opus", Engine: "claude", EngineVersion: "2.1.358",
		Started: "2026-11-05T09:00:00Z", Ended: "2026-11-05T09:05:00Z",
	}
	shuttleReading := func(r shedrun.SessionUsageRecord) shedrun.SessionUsageRecord {
		r.InputTokens, r.CacheWriteTokens, r.CacheReadTokens, r.OutputTokens = int64Ptr(7), int64Ptr(1), int64Ptr(70), int64Ptr(3)
		return r
	}
	mainOnly := shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{
		{Role: shuttleengine.EntryUser},
		assistantMessage("m1", 10, 0, 100, 5),
		assistantMessage("m1", 20, 0, 200, 7),
	}}}
	withFork := shuttleengine.SessionRead{
		Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{assistantMessage("m1", 10, 0, 100, 5)}},
		Forks: []shuttleengine.TranscriptRead{
			{ID: "agent-a.jsonl", Entries: []shuttleengine.TranscriptEntry{assistantMessage("m2", 4, 0, 40, 1)}},
			{ID: "agent-b.jsonl", FreshSubagent: true, Entries: []shuttleengine.TranscriptEntry{
				assistantMessage("m1", 1, 0, 10, 1),
				assistantMessage("m2", 1, 0, 0, 1),
				assistantMessage("m2", 1, 0, 0, 1),
			}},
			{ID: "agent-c.jsonl", Entries: []shuttleengine.TranscriptEntry{{Role: shuttleengine.EntryUser}}},
		},
	}
	keyed := func(key string, entry shuttleengine.TranscriptEntry) shuttleengine.TranscriptEntry {
		entry.MessageKey = key
		return entry
	}
	first, second := keyed("k1", assistantMessage("m1", 10, 0, 100, 5)), keyed("k2", assistantMessage("m1", 20, 0, 200, 7))
	at := func(clock time.Duration, entry shuttleengine.TranscriptEntry) shuttleengine.TranscriptEntry {
		entry.At = time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC).Add(clock)
		return entry
	}
	// sess-counted's own record ends at 08:00, so it counts old and not the later second.
	old := at(7*time.Hour+59*time.Minute, keyed("k3", assistantMessage("m1", 1000, 0, 1000, 1000)))
	storing := func(usd float64, read shuttleengine.SessionRead) shuttleengine.SessionRead {
		read.Main.StoredCostUSD = &usd
		return read
	}
	// The stored costs sum to 3352: 3342 for the three messages, 4 that sess-counted's own record holds, and 6 more.
	severalIDs := fakeTranscripts{
		located: []shuttleengine.LocatedSession{
			{TranscriptRef: shuttleengine.TranscriptRef{ID: "sess-0.jsonl"}},
			{TranscriptRef: shuttleengine.TranscriptRef{ID: "sess-1.jsonl"}},
			{TranscriptRef: shuttleengine.TranscriptRef{ID: "sess-counted.jsonl"}},
		},
		sessions: map[string]shuttleengine.SessionRead{
			"sess-0.jsonl":       storing(115, shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{first}}}),
			"sess-1.jsonl":       storing(1, shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{first, old}}}),
			"sess-counted.jsonl": storing(3236, shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{old, at(8*time.Hour+30*time.Minute, second)}}}),
		},
	}
	endUnderSeveralIDs := end
	endUnderSeveralIDs.EarlierSessionIDs = []string{"sess-counted", "sess-without-transcript"}
	endUnderRecordedID := end
	endUnderRecordedID.EarlierSessionIDs = []string{"sess-counted"}
	unlocated := []shuttleengine.LocatedSession{{TranscriptRef: shuttleengine.TranscriptRef{ID: "other.jsonl"}}}
	unpriced := shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{assistantMessage("m3", 10, 0, 100, 5)}}}

	priced := base
	priced.Model = "m1"
	priced.InputTokens, priced.CacheWriteTokens, priced.CacheReadTokens, priced.OutputTokens = int64Ptr(30), int64Ptr(0), int64Ptr(300), int64Ptr(12)
	priced.CostUSD = floatPtr(342)

	forked := base
	forked.Model = "m1"
	forked.InputTokens, forked.CacheWriteTokens, forked.CacheReadTokens, forked.OutputTokens = int64Ptr(17), int64Ptr(0), int64Ptr(150), int64Ptr(9)
	forked.CostUSD = floatPtr(225)
	forked.Models = []shedrun.ModelUsage{
		{Model: "m1", InputTokens: 11, CacheReadTokens: 110, OutputTokens: 6, CostUSD: floatPtr(127)},
		{Model: "m2", InputTokens: 6, CacheReadTokens: 40, OutputTokens: 3, CostUSD: floatPtr(98)},
	}
	forked.Forks = []shedrun.ForkUsage{
		{ID: "agent-a.jsonl", Role: "implementer-fork", Model: "m2", InputTokens: 4, CacheReadTokens: 40, OutputTokens: 1, CostUSD: floatPtr(90)},
		{
			ID: "agent-b.jsonl", Role: "implementer-subagent", Model: "m2", InputTokens: 3, CacheReadTokens: 10, OutputTokens: 3, CostUSD: floatPtr(20),
			Models: []shedrun.ModelUsage{
				{Model: "m1", InputTokens: 1, CacheReadTokens: 10, OutputTokens: 1, CostUSD: floatPtr(12)},
				{Model: "m2", InputTokens: 2, OutputTokens: 2, CostUSD: floatPtr(8)},
			},
		},
	}

	compacted := forked
	compacted.CostUSD, compacted.CompactionCostUSD = floatPtr(230), floatPtr(5)
	compacted.Models = []shedrun.ModelUsage{
		{Model: "m1", InputTokens: 11, CacheReadTokens: 110, OutputTokens: 6, CostUSD: floatPtr(132)},
		forked.Models[1],
	}

	joined := priced
	joined.CostUSD, joined.CompactionCostUSD = floatPtr(348), floatPtr(6)
	joined.EarlierSessionIDs = []string{"sess-0", "sess-counted", "sess-without-transcript"}
	leftUnknown := base
	leftUnknown.EarlierSessionIDs = []string{"sess-counted"}

	costUnknown := base
	costUnknown.Model = "m3"
	costUnknown.InputTokens, costUnknown.CacheWriteTokens, costUnknown.CacheReadTokens, costUnknown.OutputTokens = int64Ptr(10), int64Ptr(0), int64Ptr(100), int64Ptr(5)

	tests := []struct {
		name     string
		reads    shuttleengine.RecordReads
		end      shuttleengine.SessionEnd
		want     shedrun.SessionUsageRecord
		wantWarn string
		// recordedIDs is the earlier ids an existing record of sess-1 names, none when empty.
		recordedIDs []string
	}{
		{name: "OneModelPricedPerMessage", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: mainOnly}, Pricer: prices}, end: end, want: priced},
		{name: "ForksPricedAtTheirOwnModelsAndListedApartByRole", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: withFork}, Pricer: prices}, end: end, want: forked},
		{name: "AStoredCostAboveTheMessagesIsCompactionOnTheMainModel", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: storing(230, withFork)}, Pricer: prices}, end: end, want: compacted},
		{name: "AStoredCostBelowTheMessagesIsNotUsed", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: storing(300, mainOnly)}, Pricer: prices}, end: end, want: priced},
		{name: "SeveralSessionIDsCountEachUnrecordedMessageAndCompactionOnce", reads: shuttleengine.RecordReads{Transcripts: severalIDs, Pricer: prices}, end: endUnderSeveralIDs, recordedIDs: []string{"sess-0"}, want: joined},
		{name: "NoTranscriptAndARecordedEarlierIDLeavesCountsUnknown", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: unlocated}, Pricer: prices}, end: endUnderRecordedID, want: leftUnknown, wantWarn: "cover session ids already recorded"},
		{name: "UnpricedModelLeavesCostUnknown", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: unpriced}, Pricer: prices}, end: end, want: costUnknown},
		{name: "NoTranscriptReaderTakesShuttleCounts", end: end, want: shuttleReading(base)},
		{name: "NoTranscriptReaderAndUnsplitUsageLeavesCountsUnknown", end: shuttleengine.SessionEnd{SessionID: "sess-1", Engine: "claude", Role: "implementer", Model: "opus", StartedAt: started, EndedAt: started.Add(5 * time.Minute), Usage: shuttleengine.SessionUsage{Known: true, Version: "2.1.358"}}, want: base},
		{name: "LocateFailureTakesShuttleCounts", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{locateErr: errors.New("projects root unreadable")}, Pricer: prices}, end: end, want: shuttleReading(base), wantWarn: "locate the session transcripts failed"},
		{name: "ForkReadFailureTakesShuttleCounts", reads: shuttleengine.RecordReads{Transcripts: fakeTranscripts{located: located, session: withFork, readErr: errors.New("fork vanished")}, Pricer: prices}, end: end, want: shuttleReading(base), wantWarn: "read the session transcripts failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			dir := filepath.Join(t.TempDir(), lymdirs.LymDirName, lymdirs.UsageDirName)
			if err := shedrun.WriteSessionUsage(dir, shedrun.SessionUsageRecord{SessionID: "sess-counted", InputTokens: int64Ptr(1000), CompactionCostUSD: floatPtr(4), Ended: "2026-11-05T08:00:00Z"}); err != nil {
				t.Fatalf("seed the record of another session id: %v", err)
			}
			if tt.recordedIDs != nil {
				if err := shedrun.WriteSessionUsage(dir, shedrun.SessionUsageRecord{SessionID: "sess-1", EarlierSessionIDs: tt.recordedIDs}); err != nil {
					t.Fatalf("seed the earlier record of the session: %v", err)
				}
			}

			RecordSessionUsage(dir, "Implement", tt.end, tt.reads)

			content, err := os.ReadFile(filepath.Join(dir, "session-sess-1.json"))
			if err != nil {
				t.Fatalf("read the session record: %v", err)
			}
			usage, err := shedrun.ParseRunUsage(map[string][]byte{"session-sess-1.json": content})
			if err != nil {
				t.Fatalf("ParseRunUsage() error: %v", err)
			}
			if len(usage.Sessions) != 1 || !reflect.DeepEqual(usage.Sessions[0], tt.want) {
				t.Errorf("session record = %+v; want %+v", usage.Sessions, tt.want)
			}
			if tt.wantWarn == "" && strings.Contains(logs.String(), "WARN") {
				t.Errorf("log = %q; want no warning", logs.String())
			}
			if !strings.Contains(logs.String(), tt.wantWarn) {
				t.Errorf("log = %q; want it to hold %q", logs.String(), tt.wantWarn)
			}
		})
	}

	t.Run("UnwritableDirectoryWarnsAndStopsNothing", func(t *testing.T) {
		logs := logcapture.Capture(t)
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0o644); err != nil {
			t.Fatalf("write blocker: %v", err)
		}

		RecordSessionUsage(filepath.Join(blocker, lymdirs.UsageDirName), "Implement", end, shuttleengine.RecordReads{})

		if !strings.Contains(logs.String(), "write the session usage record failed") {
			t.Errorf("log = %q; want the write failure logged", logs.String())
		}
	})
}

func TestUsageRecorder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	started := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	located := []shuttleengine.LocatedSession{{TranscriptRef: shuttleengine.TranscriptRef{ID: "sess-1.jsonl"}}}
	session := shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{Entries: []shuttleengine.TranscriptEntry{assistantMessage("m1", 10, 0, 100, 5)}}}
	readers := map[string]shuttleengine.RecordReads{
		"claude": {Transcripts: fakeTranscripts{located: located, session: session}, Pricer: fakePricer{"m1": 1}},
	}
	tests := []struct {
		name       string
		seedStatus bool
		engine     string
		wantRow    string
		wantCost   *float64
		// seedStarted is the start of an earlier record of the session, none when empty.
		seedStarted string
		wantStarted string
	}{
		{name: "StatusRowNamesTheRecord", seedStatus: true, engine: "claude", wantRow: "Implement", wantCost: floatPointer(115), wantStarted: "2026-11-05T09:00:00Z"},
		{name: "AbsentStatusWritesAnEmptyRow", engine: "claude", wantRow: "", wantCost: floatPointer(115), wantStarted: "2026-11-05T09:00:00Z"},
		{name: "EngineWithoutReadersIsUnpriced", seedStatus: true, engine: "codex", wantRow: "Implement", wantStarted: "2026-11-05T09:00:00Z"},
		{name: "EarlierRecordedStartIsKept", seedStatus: true, engine: "claude", wantRow: "Implement", wantCost: floatPointer(115), seedStarted: "2026-11-05T08:00:00Z", wantStarted: "2026-11-05T08:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			if tt.seedStatus {
				status := shedengine.Status{CurrentProducer: "Implement"}
				if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), status); err != nil {
					t.Fatalf("seed the status file: %v", err)
				}
			}
			if tt.seedStarted != "" {
				if err := shedrun.WriteSessionUsage(shedrun.UsageDir(location), shedrun.SessionUsageRecord{SessionID: "sess-1", Started: tt.seedStarted}); err != nil {
					t.Fatalf("seed the earlier record: %v", err)
				}
			}
			end := shuttleengine.SessionEnd{
				SessionID: "sess-1", Engine: tt.engine, Role: "implementer", Model: "m1", Worktree: "/wt",
				StartedAt: started, EndedAt: started.Add(time.Minute), Outcome: shuttleengine.OutcomeDone,
				Usage: shuttleengine.SessionUsage{Known: true, SplitKnown: true, Input: 10, CacheRead: 100, Output: 5},
			}

			UsageRecorder(location, hubUsageFiles(location), readers)(end)

			content, err := os.ReadFile(filepath.Join(shedrun.UsageDir(location), "session-sess-1.json"))
			if err != nil {
				t.Fatalf("read the session record: %v", err)
			}
			usage, err := shedrun.ParseRunUsage(map[string][]byte{"session-sess-1.json": content})
			if err != nil || len(usage.Sessions) != 1 {
				t.Fatalf("ParseRunUsage() = %+v, %v; want one session", usage, err)
			}
			got := usage.Sessions[0]
			if got.Started != tt.wantStarted {
				t.Errorf("record start = %q; want %q", got.Started, tt.wantStarted)
			}
			if got.Row != tt.wantRow {
				t.Errorf("record row = %q; want %q", got.Row, tt.wantRow)
			}
			if !reflect.DeepEqual(got.CostUSD, tt.wantCost) {
				t.Errorf("record cost = %v; want %v", got.CostUSD, tt.wantCost)
			}
		})
	}

	// The hub holds the version a session last moved onto, starting from a file that does not decode.
	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	hub := hubUsageFiles(location)
	if err := os.WriteFile(hub.EngineVersions, []byte("{"), 0o644); err != nil {
		t.Fatalf("seed undecodable engine versions: %v", err)
	}
	recorder := UsageRecorder(location, hub, nil)
	for _, step := range []struct {
		id, engine, version string
		movedAfter          time.Duration
		want                map[string]string
	}{
		{"s1", "claude", "2.1.296", 0, map[string]string{"claude": "2.1.296"}},
		{"s2", "claude", "2.1.358", time.Hour, map[string]string{"claude": "2.1.358"}},
		// A session still on the old version ends after the move.
		{"s3", "claude", "2.1.296", time.Minute, map[string]string{"claude": "2.1.358"}},
		{"s4", "claude", "", 2 * time.Hour, map[string]string{"claude": "2.1.358"}},
		{"s5", "codex", "0.164.0", 0, map[string]string{"claude": "2.1.358", "codex": "0.164.0"}},
		// A return to an older version is a move like any other.
		{"s6", "claude", "2.1.296", 3 * time.Hour, map[string]string{"claude": "2.1.296", "codex": "0.164.0"}},
	} {
		recorder(shuttleengine.SessionEnd{
			SessionID: step.id, Engine: step.engine, StartedAt: started, EndedAt: started.Add(4 * time.Hour),
			Usage: shuttleengine.SessionUsage{Known: true, Version: step.version, VersionSince: started.Add(step.movedAfter)},
		})
		held, err := shedrun.ReadEngineVersions(hub.EngineVersions)
		if err != nil {
			t.Fatalf("ReadEngineVersions() after %s: %v", step.id, err)
		}
		got := map[string]string{}
		for engine, version := range held {
			got[engine] = version.Version
		}
		if !reflect.DeepEqual(got, step.want) {
			t.Errorf("engine versions after %s = %v; want %v", step.id, got, step.want)
		}
	}
}

// hubUsageFiles returns paths for the usage files of l's hub, right under the hub.
func hubUsageFiles(l *lymcwd.Location) shedrun.HubUsageFiles {
	return shedrun.HubUsageFiles{
		SessionHistory: filepath.Join(l.HubPath, "session-history.json"),
		EngineVersions: filepath.Join(l.HubPath, "engine-versions.json"),
	}
}

func TestLaunchEstimator(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	hub := hubUsageFiles(location)
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), shedengine.Status{CurrentProducer: "Darn-Write"}); err != nil {
		t.Fatalf("seed the status file: %v", err)
	}
	if err := shedrun.WriteRunUsage(shedrun.UsageDir(location), shedrun.RunUsageRecord{Recipe: "darn", Profile: "solid"}); err != nil {
		t.Fatalf("seed the run record: %v", err)
	}
	recorder, estimate := UsageRecorder(location, hub, nil), LaunchEstimator(location, hub.SessionHistory)
	writer := shuttleengine.Spec{RowName: "Darn-Write", Role: "writer"}
	started := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	end := func(id, role string, length time.Duration, outcome shuttleengine.Outcome) {
		recorder(shuttleengine.SessionEnd{SessionID: id, Engine: "claude", Role: role, StartedAt: started, EndedAt: started.Add(length), Outcome: outcome})
	}

	end("s1", "writer", 10*time.Minute, shuttleengine.OutcomeDone)
	end("s2", "writer", 30*time.Minute, shuttleengine.OutcomeDone)
	end("s3", "writer", 5*time.Hour, shuttleengine.Outcome("stopped"))
	if got := estimate(writer); got != 0 {
		t.Errorf("estimate after two done sessions and a stopped one = %v; want 0, unknown", got)
	}
	end("s4", "writer", 20*time.Minute, shuttleengine.OutcomeDone)
	if got := estimate(writer); got != 20*time.Minute {
		t.Errorf("estimate after three done sessions = %v; want their median, 20m", got)
	}
	if got := estimate(shuttleengine.Spec{RowName: "Darn-Write", Role: "fixer"}); got != 0 {
		t.Errorf("estimate of a role with no finished session = %v; want 0", got)
	}
	if got := estimate(shuttleengine.Spec{Role: "writer"}); got != 0 {
		t.Errorf("estimate of a spec no row spawns = %v; want 0", got)
	}
}

// floatPointer returns a pointer to f.
func floatPointer(f float64) *float64 { return &f }
