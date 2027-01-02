// usage_test.go tests the context reading, the compaction boundary and the session's usage totals.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fixturePath returns the absolute path of the file name in testdata.
func fixturePath(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	return abs
}

func TestContextTokens_IgnoresSidechainAndZeroUsage(t *testing.T) {
	tiergate.Require(t, 0)
	// One engine reads every row in turn, as it does across a cleared session.
	c := &Claude{}
	tests := []struct {
		fixture string
		want    shuttleengine.ContextReading
	}{
		{"usage-main-chain.jsonl", shuttleengine.ContextReading{Known: true, Tokens: 3 + 40 + 5000}},
		{"usage-sidechain-last.jsonl", shuttleengine.ContextReading{Known: true, Tokens: 7 + 70 + 700}},
		{"usage-after-clear.jsonl", shuttleengine.ContextReading{Known: true, Tokens: 2 + 30 + 400}},
		{"usage-boundary-last.jsonl", shuttleengine.ContextReading{Known: true, Tokens: 321, Compacted: true, BoundaryAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)}},
		{"usage-assistant-after-boundary.jsonl", shuttleengine.ContextReading{Known: true, Tokens: 4 + 50 + 400}},
	}
	for _, tt := range tests {
		got := c.ContextTokens(stopEventFor(t, fixturePath(t, tt.fixture)))
		if got.Known != tt.want.Known || got.Tokens != tt.want.Tokens || got.Compacted != tt.want.Compacted || !got.BoundaryAt.Equal(tt.want.BoundaryAt) {
			t.Errorf("%s: got %+v, want %+v", tt.fixture, got, tt.want)
		}
	}
}

func TestReadContext_EntrySpanningChunkEdgeIsReadWhole(t *testing.T) {
	tiergate.Require(t, 0)
	for _, name := range []string{"usage-main-chain.jsonl", "usage-boundary-last.jsonl", "usage-assistant-after-boundary.jsonl"} {
		data, err := os.ReadFile(fixturePath(t, name))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		whole := readContext(bytes.NewReader(data), int64(len(data)), len(data)+1)
		for _, chunk := range []int{1, 7, 50, 113} {
			got := readContext(bytes.NewReader(data), int64(len(data)), chunk)
			if got != whole {
				t.Errorf("%s chunk %d: got %+v, want %+v", name, chunk, got, whole)
			}
		}
	}
}

func TestContextTokens_Unknown(t *testing.T) {
	tiergate.Require(t, 0)
	c := &Claude{}
	missing := filepath.Join(t.TempDir(), "absent.jsonl")
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("fixture path unexpectedly exists")
	}
	noPath, _ := json.Marshal(map[string]any{"hook_event_name": "Stop"})
	noQualifying := writeTranscript(t, "{\"type\":\"user\",\"message\":{\"content\":\"hi\"}}\nnot json\n{\"type\":\"system\",\"subtype\":\"compact_boundary\",\"isSidechain\":true,\"timestamp\":\"2026-03-04T05:06:07Z\",\"compactMetadata\":{\"postTokens\":5}}\n")

	cases := map[string]shuttleengine.Event{
		"no qualifying entry": stopEventFor(t, noQualifying),
		"malformed":           stopEventFor(t, fixturePath(t, "usage-malformed.jsonl")),
		"missing file":        stopEventFor(t, missing),
		"no path":             {Kind: shuttleengine.EventStop, Raw: noPath},
		"undecodable raw":     {Kind: shuttleengine.EventStop, Raw: []byte("not json")},
	}
	for name, ev := range cases {
		if got := c.ContextTokens(ev); got != (shuttleengine.ContextReading{}) {
			t.Errorf("%s: got %+v, want unknown", name, got)
		}
	}
}

// timedTranscript is a transcript with a timestamp on every entry.
// Its boundaries are at 01:00, at 03:00 on the sidechain, and at 04:00.
// Its assistant turns are at 00:30, 02:00 and 05:00.
const timedTranscript = `{"type":"assistant","isSidechain":false,"timestamp":"2026-03-04T00:30:00Z","message":{"usage":{"input_tokens":1}}}
{"type":"system","subtype":"compact_boundary","isSidechain":false,"timestamp":"2026-03-04T01:00:00Z","compactMetadata":{"postTokens":10}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-03-04T02:00:00Z","message":{"usage":{"input_tokens":2}}}
{"type":"system","subtype":"compact_boundary","isSidechain":true,"timestamp":"2026-03-04T03:00:00Z","compactMetadata":{"postTokens":30}}
{"type":"system","subtype":"compact_boundary","isSidechain":false,"timestamp":"2026-03-04T04:00:00Z","compactMetadata":{"postTokens":40}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-03-04T05:00:00Z","message":{"usage":{"input_tokens":5}}}
`

func TestCompactedSince_FindsNewestMainChainBoundaryAfterSince(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hour := func(h int) time.Time { return time.Date(2026, 3, 4, h, 0, 0, 0, time.UTC) }
	data := []byte(timedTranscript)
	cases := []struct {
		name      string
		since     time.Time
		want      time.Time
		wantFound bool
	}{
		{"before every boundary", hour(0), hour(4), true},
		{"between the boundaries", hour(2), hour(4), true},
		{"at the newest boundary", hour(4), time.Time{}, false},
		{"after every entry", hour(6), time.Time{}, false},
	}
	for _, tc := range cases {
		for _, chunk := range []int{1, 64, 4096} {
			got, found := compactedSince(bytes.NewReader(data), int64(len(data)), chunk, tc.since, "")
			if found != tc.wantFound || !got.At.Equal(tc.want) {
				t.Errorf("%s chunk %d: got %v, %v; want %v, %v", tc.name, chunk, got.At, found, tc.want, tc.wantFound)
			}
		}
	}
}

func TestCompactedSince_DegradesToNotFound(t *testing.T) {
	tiergate.Require(t, 0)
	c := &Claude{}
	missing := filepath.Join(t.TempDir(), "absent.jsonl")
	noPath, _ := json.Marshal(map[string]any{"hook_event_name": "Stop"})
	cases := map[string]shuttleengine.Event{
		"missing file":    stopEventFor(t, missing),
		"no path":         {Kind: shuttleengine.EventStop, Raw: noPath},
		"undecodable raw": {Kind: shuttleengine.EventStop, Raw: []byte("not json")},
		"malformed":       stopEventFor(t, fixturePath(t, "usage-malformed.jsonl")),
		"no boundary":     stopEventFor(t, fixturePath(t, "usage-main-chain.jsonl")),
	}
	for name, ev := range cases {
		if got, found := c.CompactedSince(ev, time.Time{}); found || got != (shuttleengine.CompactionBoundary{}) {
			t.Errorf("%s: got %v, %v; want not found", name, got, found)
		}
	}
}

func TestCompactedSince_CountsTurnEndsAfterTheBoundary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const boundary = `{"type":"system","subtype":"compact_boundary","isSidechain":false,"timestamp":"2026-03-04T01:00:00Z","compactMetadata":{"postTokens":10}}` + "\n"
	turnEnd := func(hour int, stopReason, text string) string {
		return fmt.Sprintf(`{"type":"assistant","isSidechain":false,"timestamp":"2026-03-04T%02d:00:00Z","message":{"stop_reason":%s,"content":[{"type":"text","text":%q}]}}`+"\n", hour, stopReason, text)
	}
	sidechainTurnEnd := `{"type":"assistant","isSidechain":true,"timestamp":"2026-03-04T05:00:00Z","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"side"}]}}` + "\n"
	beforeBoundary := turnEnd(0, `"end_turn"`, "old")
	cases := []struct {
		name        string
		transcript  string
		stopMessage *string
		wantCount   int
		wantRead    bool
	}{
		{"no turn end after the boundary", beforeBoundary + boundary, ptr("done"), 0, false},
		{"one turn end matching the payload", beforeBoundary + boundary + turnEnd(2, `"end_turn"`, "done"), ptr("done"), 1, true},
		{"one turn end differing from the payload", beforeBoundary + boundary + turnEnd(2, `"end_turn"`, "done"), ptr("other"), 1, false},
		{"one turn end, payload without a message", beforeBoundary + boundary + turnEnd(2, `"end_turn"`, "done"), nil, 1, false},
		{"one turn end matching up to surrounding whitespace", beforeBoundary + boundary + turnEnd(2, `"end_turn"`, "\n done \n"), ptr("  done"), 1, true},
		{"two turn ends, the payload names the newest", boundary + turnEnd(2, `"end_turn"`, "first") + turnEnd(3, `"end_turn"`, "second"), ptr("second"), 2, true},
		{"two turn ends, the payload names the older", boundary + turnEnd(2, `"end_turn"`, "first") + turnEnd(3, `"end_turn"`, "second"), ptr("first"), 2, false},
		{"a sidechain turn end and a tool_use stop are not counted", boundary + turnEnd(2, `"tool_use"`, "calling") + sidechainTurnEnd + turnEnd(3, `null`, "streaming"), ptr("calling"), 0, false},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), "transcript.jsonl")
		if err := os.WriteFile(path, []byte(tc.transcript), 0o644); err != nil {
			t.Fatal(err)
		}
		fields := map[string]any{"hook_event_name": "Stop", "transcript_path": path}
		if tc.stopMessage != nil {
			fields["last_assistant_message"] = *tc.stopMessage
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		got, found := (&Claude{}).CompactedSince(shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: raw}, time.Date(2026, 3, 4, 0, 30, 0, 0, time.UTC))
		boundaryAt := time.Date(2026, 3, 4, 1, 0, 0, 0, time.UTC)
		if !found || !got.At.Equal(boundaryAt) || got.TurnEndsAfter != tc.wantCount || got.ReadTurnEndAfter != tc.wantRead {
			t.Errorf("%s: got %+v, %v; want count %d, read %v", tc.name, got, found, tc.wantCount, tc.wantRead)
		}
	}
}

// ptr returns a pointer to a copy of s.
func ptr(s string) *string { return &s }

// It runs serially because it sets the process-global HOME.
func TestSessionUsage_SumsParentAndForks(t *testing.T) {
	tiergate.Require(t, 0)
	const workdir = "/home/op/usage"
	const sessionID = "sess-usage"
	const earlierID = "sess-usage-earlier"

	parentLines := []string{
		assistantLine("m1", false, 1, 10, 100, 5),
		assistantLine("m1", false, 1, 10, 100, 5),
		assistantLine("m2", false, 2, 20, 200, 7),
		assistantLine("side", true, 999, 999, 999, 999),
		`not json`,
	}
	forkLines := func(id string, input, cacheRead int) []string {
		return []string{
			assistantLine("m2", true, 2, 20, 200, 7),
			assistantLine(id, true, input, 0, cacheRead, 1),
		}
	}

	tests := []struct {
		name   string
		parent []string
		forks  map[string][]string
		// earlier and earlierForks are the transcripts under the session's earlier id, which has none when earlier is nil.
		earlier      []string
		earlierForks map[string][]string
		noTranscript bool
		// forkDirs are directories created under subagents/ beside the fork transcripts.
		forkDirs []string
		// subagentsIsFile makes the subagents path a regular file.
		subagentsIsFile bool
		want            shuttleengine.SessionUsage
	}{
		{
			name:   "repeated message lines count once",
			parent: parentLines,
			want:   shuttleengine.SessionUsage{Known: true, Fresh: 16 + 29, CacheRead: 300, SplitKnown: true, Input: 3, CacheWrite: 30, Output: 12},
		},
		{
			name:   "two forks are summed and broken out",
			parent: parentLines,
			forks:  map[string][]string{"a.jsonl": forkLines("f1", 4, 40), "b.jsonl": forkLines("f2", 6, 60)},
			want: shuttleengine.SessionUsage{
				Known: true, Fresh: 16 + 29 + 5 + 7, CacheRead: 300 + 100,
				Forks: 2, ForkFresh: 12, ForkCacheRead: 100,
				SplitKnown: true, Input: 13, CacheWrite: 30, Output: 14,
			},
		},
		{
			// The new id holds a copy of m1 but not of m0, and a copy of grown.jsonl, which went on there, but not of left.jsonl.
			name:   "messages and forks under two ids count once",
			parent: parentLines,
			forks: map[string][]string{"grown.jsonl": {
				assistantLine("m0", true, 1, 10, 100, 5),
				assistantLine("f1", true, 4, 0, 40, 1),
				assistantLine("f2", true, 6, 0, 60, 1),
			}},
			earlier: []string{assistantLine("m0", false, 1, 10, 100, 5), assistantLine("m1", false, 1, 10, 100, 5)},
			earlierForks: map[string][]string{
				"grown.jsonl": {assistantLine("m0", true, 1, 10, 100, 5), assistantLine("f1", true, 4, 0, 40, 1)},
				"left.jsonl":  {assistantLine("m0", true, 1, 10, 100, 5), assistantLine("f0", true, 3, 0, 30, 1)},
			},
			want: shuttleengine.SessionUsage{
				Known: true, Fresh: 16 + 16 + 29 + 12 + 4, CacheRead: 400 + 130,
				Forks: 2, ForkFresh: 16, ForkCacheRead: 130,
				SplitKnown: true, Input: 17, CacheWrite: 40, Output: 20,
			},
		},
		{
			name: "the version is the newest transcript's last, since the first line of its last stretch",
			parent: []string{
				`{"type":"user","version":"2.1.358","timestamp":"2026-11-05T08:00:00Z"}`,
				`{"type":"user","version":"2.1.296","timestamp":"2026-11-05T09:00:00Z"}`,
				`{"type":"system","version":"2.1.358","timestamp":"2026-11-05T10:00:00Z"}`,
				`{"type":"custom-title","timestamp":"2026-11-05T10:30:00Z"}`,
				`{"type":"user","version":"2.1.358","timestamp":"2026-11-05T11:00:00Z"}`,
			},
			earlier: []string{`{"type":"user","version":"2.1.400","timestamp":"2026-11-05T12:00:00Z"}`},
			want: shuttleengine.SessionUsage{
				Known: true, SplitKnown: true,
				Version: "2.1.358", VersionSince: time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC),
			},
		},
		{
			name:         "a missing transcript reads unknown",
			noTranscript: true,
			want:         shuttleengine.SessionUsage{},
		},
		{
			name:   "id-less parent lines without uuids all count",
			parent: []string{idlessLine(1, 5), idlessLine(1, 5)},
			want:   shuttleengine.SessionUsage{Known: true, Fresh: 4, CacheRead: 10, SplitKnown: true, Input: 2, Output: 2},
		},
		{
			name:   "an id-less fork line without a uuid counts",
			parent: []string{assistantLine("m1", false, 1, 10, 100, 5)},
			forks:  map[string][]string{"a.jsonl": {idlessLine(2, 7)}},
			want:   shuttleengine.SessionUsage{Known: true, Fresh: 16 + 3, CacheRead: 100 + 7, Forks: 1, ForkFresh: 3, ForkCacheRead: 7, SplitKnown: true, Input: 3, CacheWrite: 10, Output: 6},
		},
		{
			name:     "a directory named like a fork transcript is not a fork",
			parent:   parentLines,
			forks:    map[string][]string{"a.jsonl": forkLines("f1", 4, 40)},
			forkDirs: []string{"b.jsonl"},
			want:     shuttleengine.SessionUsage{Known: true, Fresh: 16 + 29 + 5, CacheRead: 300 + 40, Forks: 1, ForkFresh: 5, ForkCacheRead: 40, SplitKnown: true, Input: 7, CacheWrite: 30, Output: 13},
		},
		{
			name:            "a subagents path that is a file reads unknown",
			parent:          append([]string{`{"type":"user","version":"2.1.358","timestamp":"2026-11-05T08:00:00Z"}`}, parentLines...),
			subagentsIsFile: true,
			want:            shuttleengine.SessionUsage{Version: "2.1.358", VersionSince: time.Date(2026, 11, 5, 8, 0, 0, 0, time.UTC)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))
			if !tt.noTranscript {
				writeParentTranscript(t, projectDir, sessionID, tt.parent)
			}
			if tt.earlier != nil {
				writeParentTranscript(t, projectDir, earlierID, tt.earlier)
			}
			for name, lines := range tt.earlierForks {
				writeForkTranscript(t, filepath.Join(projectDir, earlierID, "subagents"), name, lines)
			}
			subagentsDir := filepath.Join(projectDir, sessionID, "subagents")
			for name, lines := range tt.forks {
				writeForkTranscript(t, subagentsDir, name, lines)
			}
			for _, name := range tt.forkDirs {
				if err := os.MkdirAll(filepath.Join(subagentsDir, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.subagentsIsFile {
				if err := os.MkdirAll(filepath.Dir(subagentsDir), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(subagentsDir, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if got := New().SessionUsage([]string{earlierID, sessionID}, workdir); got != tt.want {
				t.Errorf("SessionUsage() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
