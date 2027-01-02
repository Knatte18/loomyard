// transcriptread_test.go tests locating and reading session transcripts,
// and which config directory the live-transcript readers read.

package claudeengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writtenSessions returns a setup that writes a session named main.jsonl with the given lines and fork transcripts
// into a temporary projects root and returns the sessions located there.
func writtenSessions(mainLines []string, forks map[string][]string) func(t *testing.T) []shuttleengine.LocatedSession {
	return func(t *testing.T) []shuttleengine.LocatedSession {
		t.Helper()
		const worktree = "/hub/task"
		projects := t.TempDir()
		projectDir := projectDirUnder(projects, worktree)
		writeParentTranscript(t, projectDir, "main", mainLines)
		for name, lines := range forks {
			writeForkTranscript(t, filepath.Join(projectDir, "main", "subagents"), name, lines)
		}
		sessions, err := locateSessions(projects, worktree)
		if err != nil {
			t.Fatalf("locateSessions: %v", err)
		}
		return sessions
	}
}

// onlyRead adapts a check of the one session a row reads.
func onlyRead(check func(t *testing.T, read shuttleengine.SessionRead)) func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error) {
	return func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("ReadSession: %v", err)
		}
		if len(reads) != 1 {
			t.Fatalf("read %d sessions; want 1", len(reads))
		}
		check(t, reads[0])
	}
}

// usageOf returns the usage the entry carries.
func usageOf(t *testing.T, entry shuttleengine.TranscriptEntry) shuttleengine.MessageUsage {
	t.Helper()
	if entry.Usage == nil {
		t.Fatalf("entry %q carries no usage", entry.MessageKey)
	}
	return *entry.Usage
}

func TestReadSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		userGo         = `{"type":"user","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"go"}}`
		toolResultLine = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]}}`
		interruptLine  = `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`
		localCommand   = `{"type":"user","message":{"role":"user","content":"<local-command-stdout>ok</local-command-stdout>"}}`
		compactSummary = `{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"summary"}}`
		commandCaveat  = `{"type":"user","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>The command below was run directly in Claude Code, not sent to you as a request.</local-command-caveat>"}}`
		// Recorded from one session of Claude Code 2.1.358 on 2026-12-28: at its first exit, and at its exit after a resume.
		// TestCostState_Contract logs such a line from a live transcript, to record these again.
		costAtExit   = `{"type":"cost-state","sessionId":"b8a07c24-6a0e-4c5b-8feb-74f49f7c19da","totalCostUSD":2.155034,"totalAPIDuration":402355,"totalAPIDurationWithoutRetries":402331,"totalToolDuration":1119,"totalLinesAdded":0,"totalLinesRemoved":0,"totalDuration":477424,"startTime":1798472845869,"modelUsage":{"claude-opus-4-8":{"inputTokens":32,"outputTokens":27541,"thinkingTokens":22414,"cacheReadInputTokens":1115823,"cacheCreationInputTokens":145350,"cacheCreationEphemeral5mInputTokens":145350,"cacheCreationEphemeral1hInputTokens":0,"webSearchRequests":0,"costUSD":2.155034}},"hasUnknownModelCost":false}`
		costAtResume = `{"type":"cost-state","sessionId":"b8a07c24-6a0e-4c5b-8feb-74f49f7c19da","totalCostUSD":15.583383999999993,"totalAPIDuration":2021727,"totalAPIDurationWithoutRetries":2021610,"totalToolDuration":47707,"totalLinesAdded":2487,"totalLinesRemoved":399,"totalDuration":2361153,"startTime":1798472845869,"modelUsage":{"claude-opus-4-8":{"inputTokens":32,"outputTokens":27541,"thinkingTokens":22414,"cacheReadInputTokens":1115823,"cacheCreationInputTokens":145350,"cacheCreationEphemeral5mInputTokens":145350,"cacheCreationEphemeral1hInputTokens":0,"webSearchRequests":0,"costUSD":2.155034},"claude-opus-5-6":{"inputTokens":67096,"outputTokens":216851,"thinkingTokens":70056,"cacheReadInputTokens":11278980,"cacheCreationInputTokens":1313430,"cacheCreationEphemeral5mInputTokens":1313430,"cacheCreationEphemeral1hInputTokens":0,"webSearchRequests":0,"costUSD":13.428349999999996}},"hasUnknownModelCost":false}`
	)
	commandLine := func(name string) string {
		return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"<command-name>/%[1]s</command-name>\n            <command-message>%[1]s</command-message>\n            <command-args></command-args>"}}`, name)
	}
	assistantStop := func(stop string) string {
		return `{"type":"assistant","message":{"stop_reason":` + stop + `}}`
	}
	launchString := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":%q}}`, launchPointer("/p/prompt.md"))
	launchItem := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, launchPointer("/p/prompt.md"))

	tests := []struct {
		name  string
		setup func(t *testing.T) []shuttleengine.LocatedSession
		check func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error)
	}{
		{
			name:  "the last line of a resumed session's whole cost is the stored cost",
			setup: writtenSessions([]string{userGo, costAtExit, userGo, costAtResume}, map[string][]string{"f.jsonl": {userGo}}),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if got := read.Main.StoredCostUSD; got == nil || *got != 15.583383999999993 {
					t.Errorf("StoredCostUSD = %v; want 15.583383999999993", got)
				}
				if got := read.Forks[0].StoredCostUSD; got != nil {
					t.Errorf("fork StoredCostUSD = %v; want none for a transcript with no such line", *got)
				}
			}),
		},
		{
			name: "a message streamed over three lines carries its usage once, on its last line",
			setup: writtenSessions([]string{
				assistantLine("s", false, 1, 0, 0, 1),
				assistantLine("s", false, 1, 0, 0, 2),
				assistantLine("s", false, 1, 0, 0, 5),
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				entries := read.Main.Entries
				if len(entries) != 3 || entries[0].Usage != nil || entries[1].Usage != nil {
					t.Fatalf("entries = %+v; want three, usage on the last only", entries)
				}
				if got, want := usageOf(t, entries[2]), (shuttleengine.MessageUsage{Input: 1, Output: 5}); got != want {
					t.Errorf("last line usage = %+v; want %+v", got, want)
				}
				if read.Main.Repeats != 2 {
					t.Errorf("Repeats = %d; want 2", read.Main.Repeats)
				}
			}),
		},
		{
			name: "id-less messages with uuids each carry usage, keyed by uuid",
			setup: writtenSessions([]string{
				`{"type":"assistant","uuid":"u1","message":{"usage":{"input_tokens":1,"output_tokens":1}}}`,
				`{"type":"assistant","uuid":"u2","message":{"usage":{"input_tokens":2,"output_tokens":2}}}`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				entries := read.Main.Entries
				if len(entries) != 2 || entries[0].MessageKey != "u1" || entries[1].MessageKey != "u2" {
					t.Fatalf("entries = %+v; want keys u1, u2", entries)
				}
				usageOf(t, entries[0])
				usageOf(t, entries[1])
				if read.Main.Repeats != 0 {
					t.Errorf("Repeats = %d; want 0", read.Main.Repeats)
				}
			}),
		},
		{
			name: "an id-less, uuid-less line is keyed by its transcript and line number",
			setup: writtenSessions(
				[]string{`not json`, `{"type":"assistant","message":{"usage":{"input_tokens":1}}}`},
				map[string][]string{"f.jsonl": {`not json`, `{"type":"assistant","isSidechain":true,"message":{"usage":{"input_tokens":1}}}`}},
			),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if len(read.Forks) != 1 || len(read.Main.Entries) != 1 || len(read.Forks[0].Entries) != 1 {
					t.Fatalf("read = %+v; want one entry in the main and in its one fork", read)
				}
				if got, want := read.Main.Entries[0].MessageKey, "line:main.jsonl:2"; got != want {
					t.Errorf("main key = %q; want %q", got, want)
				}
				if got, want := read.Forks[0].Entries[0].MessageKey, "line:main.jsonl/f.jsonl:2"; got != want {
					t.Errorf("fork key = %q; want %q", got, want)
				}
				usageOf(t, read.Main.Entries[0])
				usageOf(t, read.Forks[0].Entries[0])
			}),
		},
		{
			name: "a fork replaying its parent's message carries no usage for it and counts each line as a repeat",
			setup: writtenSessions(
				[]string{assistantLine("p", false, 1, 0, 0, 1)},
				map[string][]string{"f.jsonl": {assistantLine("p", true, 1, 0, 0, 1), assistantLine("p", true, 1, 0, 0, 1), assistantLine("own", true, 2, 0, 0, 2)}},
			),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				fork := read.Forks[0]
				if len(fork.Entries) != 3 || fork.Entries[0].Usage != nil || fork.Entries[1].Usage != nil {
					t.Fatalf("fork entries = %+v; want three, the two replayed ones without usage", fork.Entries)
				}
				if got, want := usageOf(t, fork.Entries[2]), (shuttleengine.MessageUsage{Input: 2, Output: 2}); got != want {
					t.Errorf("own message usage = %+v; want %+v", got, want)
				}
				if fork.Repeats != 2 || read.Main.Repeats != 0 {
					t.Errorf("Repeats = fork %d, main %d; want 2, 0", fork.Repeats, read.Main.Repeats)
				}
				if fork.ID != "f.jsonl" || read.Main.ID != "main.jsonl" {
					t.Errorf("IDs = %q, %q; want f.jsonl, main.jsonl", fork.ID, read.Main.ID)
				}
			}),
		},
		{
			name: "a subagent whose meta names a non-fork type reads as a fresh subagent and one with no meta as a fork",
			setup: func(t *testing.T) []shuttleengine.LocatedSession {
				sessions := writtenSessions([]string{userGo}, map[string][]string{"agent-f.jsonl": {userGo}, "agent-g.jsonl": {userGo}})(t)
				meta := filepath.Join(filepath.Dir(sessions[0].Forks[0].Ref), "agent-g.meta.json")
				if err := os.WriteFile(meta, []byte(`{"agentType":"general-purpose","toolUseId":"t"}`), 0o644); err != nil {
					t.Fatalf("write the subagent meta: %v", err)
				}
				return sessions
			},
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if len(read.Forks) != 2 || read.Forks[0].ID != "agent-f.jsonl" || read.Forks[1].ID != "agent-g.jsonl" {
					t.Fatalf("forks = %+v; want agent-f.jsonl and agent-g.jsonl", read.Forks)
				}
				if read.Main.FreshSubagent || read.Forks[0].FreshSubagent || !read.Forks[1].FreshSubagent {
					t.Errorf("FreshSubagent = main %v, agent-f %v, agent-g %v; want false, false, true",
						read.Main.FreshSubagent, read.Forks[0].FreshSubagent, read.Forks[1].FreshSubagent)
				}
			}),
		},
		{
			name: "the latest non-empty title names the session",
			setup: writtenSessions([]string{
				`{"type":"custom-title","customTitle":"ly:t:first"}`,
				`{"type":"custom-title","customTitle":"ly:t:second"}`,
				`{"type":"custom-title","customTitle":""}`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if read.Main.Name != "ly:t:second" {
					t.Errorf("Name = %q; want ly:t:second", read.Main.Name)
				}
			}),
		},
		{
			name: "turn markers set the start and end flags",
			setup: writtenSessions([]string{
				userGo, toolResultLine, interruptLine, localCommand, compactSummary,
				assistantStop(`"end_turn"`), assistantStop(`"tool_use"`), assistantStop(`null`),
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				// Each pair is {StartsTurn, EndsTurn}, one per line in order:
				// A user text starts a turn,
				// and a tool result neither starts nor ends one.
				// The interrupt marker and a local command's output end one,
				// and a compaction summary starts none.
				// An end_turn assistant line ends one, while tool_use and no stop reason do not.
				want := [][2]bool{{true, false}, {false, false}, {false, true}, {false, true}, {false, false}, {false, true}, {false, false}, {false, false}}
				var got [][2]bool
				for _, entry := range read.Main.Entries {
					got = append(got, [2]bool{entry.StartsTurn, entry.EndsTurn})
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("turn flags = %v; want %v", got, want)
				}
			}),
		},
		{
			name: "a background task's notice starts a turn the engine wrote, and a typed line one it did not",
			setup: writtenSessions([]string{
				`{"type":"user","message":{"role":"user","content":"<task-notification>\n<status>completed</status>\n</task-notification>"}}`,
				userGo,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				entries := read.Main.Entries
				if len(entries) != 2 || !entries[0].StartsTurn || !entries[0].FromEngine || !entries[1].StartsTurn || entries[1].FromEngine {
					t.Errorf("entries = %+v; want two turn starts, only the first from the engine", entries)
				}
			}),
		},
		{
			name: "a compaction and a plugin reload start a context cycle's turns, a skill load is told apart, another command does neither, and the caveat before a command starts none",
			setup: writtenSessions([]string{
				commandCaveat, commandLine("compact"), localCommand,
				commandCaveat, commandLine("reload-plugins"),
				`{"type":"user","message":{"role":"user","content":"Load these skills now, all in this one turn, with one Skill tool call each, in this order: a, b. Do nothing else, and reply only ` + "`ok`" + ` followed by the skill names in order."}}`,
				commandLine("model"), userGo,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				// Each triple is {StartsTurn, ContextCycle, SkillLoad}, one per line in order.
				want := [][3]bool{{false, false, false}, {true, true, false}, {false, false, false}, {false, false, false}, {true, true, false}, {true, false, true}, {true, false, false}, {true, false, false}}
				var got [][3]bool
				for _, entry := range read.Main.Entries {
					got = append(got, [3]bool{entry.StartsTurn, entry.ContextCycle, entry.SkillLoad})
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("turn start, context cycle and skill load flags = %v; want %v", got, want)
				}
			}),
		},
		{
			name: "a line without a usable timestamp has a zero time, and the start is the first timestamped line of any kind",
			setup: writtenSessions([]string{
				`{"type":"custom-title","customTitle":"ly:t:x"}`,
				`{"type":"system","timestamp":"2026-01-01T00:00:00Z"}`,
				`{"type":"user","message":{"role":"user","content":"no timestamp"}}`,
				`{"type":"user","timestamp":"not a time","message":{"role":"user","content":"bad timestamp"}}`,
				`{"type":"user","timestamp":"2026-01-01T01:00:00.5Z","message":{"role":"user","content":"ok"}}`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				entries := read.Main.Entries
				if len(entries) != 3 || !entries[0].At.IsZero() || !entries[1].At.IsZero() {
					t.Fatalf("entries = %+v; want three, the first two with a zero At", entries)
				}
				if want := time.Date(2026, 1, 1, 1, 0, 0, 500_000_000, time.UTC); !entries[2].At.Equal(want) {
					t.Errorf("At = %v; want %v", entries[2].At, want)
				}
				if want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); !read.Main.Started.Equal(want) {
					t.Errorf("Started = %v; want %v", read.Main.Started, want)
				}
			}),
		},
		{
			name:  "the launch line sets the prompt path, as string content and as a text item",
			setup: writtenSessions([]string{launchString, launchItem, userGo}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				var got []string
				for _, entry := range read.Main.Entries {
					got = append(got, entry.PromptPath)
				}
				if want := []string{"/p/prompt.md", "/p/prompt.md", ""}; !reflect.DeepEqual(got, want) {
					t.Errorf("PromptPaths = %q; want %q", got, want)
				}
			}),
		},
		{
			name: "a malformed line and a half-written last line are skipped",
			setup: writtenSessions([]string{
				userGo,
				`not json`,
				assistantLine("a", false, 1, 0, 0, 1),
				`{"type":"assistant","message":{"id":"half","usage":{"input_tokens":1`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if len(read.Main.Entries) != 2 || read.Main.Repeats != 0 {
					t.Errorf("read = %+v; want the user and the assistant entry, no repeats", read.Main)
				}
			}),
		},
		{
			name: "tool calls are classed and tool results carry their call id and text",
			setup: writtenSessions([]string{
				`{"type":"assistant","message":{"id":"a","content":[{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"ls"}},{"type":"tool_use","id":"r1","name":"Read","input":{"file_path":"/f"}},{"type":"tool_use","id":"g1","name":"Grep","input":{"pattern":"x"}},{"type":"text","text":"hi"}]}}`,
				`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"b1","content":"out"},{"type":"tool_result","tool_use_id":"r1","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}}`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				wantCalls := []shuttleengine.ToolCall{
					{ID: "b1", Kind: shuttleengine.ToolShell, Command: "ls"},
					{ID: "r1", Kind: shuttleengine.ToolFileRead, Path: "/f"},
					{ID: "g1", Kind: shuttleengine.ToolOther},
				}
				wantResults := []shuttleengine.ToolResult{{CallID: "b1", Text: "out"}, {CallID: "r1", Text: "a\nb"}}
				if got := read.Main.Entries[0].ToolCalls; !reflect.DeepEqual(got, wantCalls) {
					t.Errorf("ToolCalls = %+v; want %+v", got, wantCalls)
				}
				if got := read.Main.Entries[1].ToolResults; !reflect.DeepEqual(got, wantResults) {
					t.Errorf("ToolResults = %+v; want %+v", got, wantResults)
				}
			}),
		},
		{
			name: "a cache write with a one-hour part carries both figures",
			setup: writtenSessions([]string{
				`{"type":"assistant","message":{"id":"c","model":"opus","usage":{"input_tokens":1,"output_tokens":2,"cache_creation_input_tokens":30,"cache_read_input_tokens":4,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}}}}`,
			}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				want := shuttleengine.MessageUsage{Input: 1, CacheWrite: 30, CacheWriteOneHour: 20, CacheRead: 4, Output: 2}
				if got := usageOf(t, read.Main.Entries[0]); got != want {
					t.Errorf("usage = %+v; want %+v", got, want)
				}
				if read.Main.Entries[0].Model != "opus" {
					t.Errorf("Model = %q; want opus", read.Main.Entries[0].Model)
				}
			}),
		},
		{
			name:  "a sidechain line of the main transcript yields an entry with its usage",
			setup: writtenSessions([]string{assistantLine("sc", true, 7, 0, 0, 3)}, nil),
			check: onlyRead(func(t *testing.T, read shuttleengine.SessionRead) {
				if len(read.Main.Entries) != 1 {
					t.Fatalf("entries = %+v; want one", read.Main.Entries)
				}
				if got, want := usageOf(t, read.Main.Entries[0]), (shuttleengine.MessageUsage{Input: 7, Output: 3}); got != want {
					t.Errorf("usage = %+v; want %+v", got, want)
				}
			}),
		},
		{
			name: "a located session whose main file is removed errors wrapping not-exist",
			setup: func(t *testing.T) []shuttleengine.LocatedSession {
				sessions := writtenSessions([]string{userGo}, nil)(t)
				if err := os.Remove(sessions[0].Ref); err != nil {
					t.Fatal(err)
				}
				return sessions
			},
			check: func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error) {
				if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), sessions[0].Ref) {
					t.Errorf("err = %v; want not-exist naming %s", err, sessions[0].Ref)
				}
			},
		},
		{
			name: "a located session whose fork file is removed errors naming the fork's path",
			setup: func(t *testing.T) []shuttleengine.LocatedSession {
				sessions := writtenSessions([]string{userGo}, map[string][]string{"f.jsonl": {userGo}})(t)
				if err := os.Remove(sessions[0].Forks[0].Ref); err != nil {
					t.Fatal(err)
				}
				return sessions
			},
			check: func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error) {
				if err == nil || !strings.Contains(err.Error(), sessions[0].Forks[0].Ref) {
					t.Errorf("err = %v; want an error naming %s", err, sessions[0].Forks[0].Ref)
				}
			},
		},
		{
			name: "the tokencount-run transcripts read as the shuttlefake golden",
			setup: func(t *testing.T) []shuttleengine.LocatedSession {
				projects, err := filepath.Abs("testdata")
				if err != nil {
					t.Fatal(err)
				}
				sessions, err := locateSessions(projects, "tokencount-run")
				if err != nil {
					t.Fatal(err)
				}
				return sessions
			},
			check: func(t *testing.T, sessions []shuttleengine.LocatedSession, reads []shuttleengine.SessionRead, err error) {
				if err != nil {
					t.Fatalf("ReadSession: %v", err)
				}
				if want := shuttlefake.TokencountRunReads(); !reflect.DeepEqual(reads, want) {
					t.Errorf("reads = %+v; want %+v", reads, want)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sessions := tt.setup(t)
			var reads []shuttleengine.SessionRead
			var err error
			for _, session := range sessions {
				var read shuttleengine.SessionRead
				if read, err = New().ReadSession(session); err != nil {
					break
				}
				reads = append(reads, read)
			}
			tt.check(t, sessions, reads, err)
		})
	}
}

// TestLocateSessions is not parallel at the top because one step sets the process-global HOME;
// its table rows run in parallel on temporary roots.
func TestLocateSessions(t *testing.T) {
	tiergate.Require(t, 0)
	const worktree = "/hub/task"

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(claudeConfigDirEnv, "")
	writeParentTranscript(t, projectDirUnder(filepath.Join(home, ".claude", "projects"), worktree), "only", []string{`{"type":"user"}`})
	found, err := New().LocateSessions(worktree)
	if err != nil || len(found) != 1 || found[0].ID != "only.jsonl" {
		t.Errorf("LocateSessions under HOME = %+v, %v; want the one session only.jsonl", found, err)
	}

	earlier := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	touch := func(t *testing.T, path string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(refs []shuttleengine.TranscriptRef) []string {
		var got []string
		for _, ref := range refs {
			got = append(got, ref.ID)
		}
		return got
	}

	tests := []struct {
		name string
		// setup prepares the projects root and the project directory under it.
		setup func(t *testing.T, projects, projectDir string)
		check func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error)
	}{
		{
			name:  "a missing projects root is no sessions and no error",
			setup: func(t *testing.T, projects, projectDir string) { os.RemoveAll(projects) },
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				if err != nil || len(got) != 0 {
					t.Errorf("got %+v, %v; want none", got, err)
				}
			},
		},
		{
			name:  "a missing project directory is no sessions and no error",
			setup: func(t *testing.T, projects, projectDir string) {},
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				if err != nil || len(got) != 0 {
					t.Errorf("got %+v, %v; want none", got, err)
				}
			},
		},
		{
			name: "sessions come back sorted with their file times and sorted forks",
			setup: func(t *testing.T, projects, projectDir string) {
				writeParentTranscript(t, projectDir, "b", []string{`{}`})
				writeParentTranscript(t, projectDir, "a", []string{`{}`})
				touch(t, filepath.Join(projectDir, "a.jsonl"), earlier)
				touch(t, filepath.Join(projectDir, "b.jsonl"), later)
				writeForkTranscript(t, filepath.Join(projectDir, "a", "subagents"), "z.jsonl", []string{`{}`})
				writeForkTranscript(t, filepath.Join(projectDir, "a", "subagents"), "y.jsonl", []string{`{}`})
				touch(t, filepath.Join(projectDir, "a", "subagents", "y.jsonl"), later)
			},
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				if err != nil || len(got) != 2 {
					t.Fatalf("got %+v, %v; want two sessions", got, err)
				}
				if got[0].ID != "a.jsonl" || got[1].ID != "b.jsonl" {
					t.Errorf("IDs = %q, %q; want a.jsonl, b.jsonl", got[0].ID, got[1].ID)
				}
				if want := filepath.Join(projectDir, "a.jsonl"); got[0].Ref != want {
					t.Errorf("Ref = %q; want %q", got[0].Ref, want)
				}
				if !got[0].Modified.Equal(earlier) || !got[1].Modified.Equal(later) {
					t.Errorf("Modified = %v, %v; want %v, %v", got[0].Modified, got[1].Modified, earlier, later)
				}
				if want := []string{"y.jsonl", "z.jsonl"}; !reflect.DeepEqual(ids(got[0].Forks), want) {
					t.Errorf("forks = %q; want %q", ids(got[0].Forks), want)
				}
				if len(got[1].Forks) != 0 {
					t.Errorf("a session without subagents has forks %+v; want none", got[1].Forks)
				}
			},
		},
		{
			name: "files that are not session transcripts are ignored",
			setup: func(t *testing.T, projects, projectDir string) {
				writeParentTranscript(t, projectDir, "s", []string{`{}`})
				if err := os.WriteFile(filepath.Join(projectDir, "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				writeForkTranscript(t, filepath.Join(projectDir, "s", "subagents"), "f.jsonl", []string{`{}`})
				if err := os.WriteFile(filepath.Join(projectDir, "s", "subagents", "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				if err != nil || len(got) != 1 || got[0].ID != "s.jsonl" || !reflect.DeepEqual(ids(got[0].Forks), []string{"f.jsonl"}) {
					t.Errorf("got %+v, %v; want only s.jsonl with fork f.jsonl", got, err)
				}
			},
		},
		{
			name: "a project directory that is a file errors naming it",
			setup: func(t *testing.T, projects, projectDir string) {
				if err := os.WriteFile(projectDir, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				if err == nil || !strings.Contains(err.Error(), projectDir) {
					t.Errorf("err = %v; want an error naming %s", err, projectDir)
				}
			},
		},
		{
			name: "a subagents path that is a file errors naming it",
			setup: func(t *testing.T, projects, projectDir string) {
				writeParentTranscript(t, projectDir, "s", []string{`{}`})
				if err := os.Mkdir(filepath.Join(projectDir, "s"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(projectDir, "s", "subagents"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, projects, projectDir string, got []shuttleengine.LocatedSession, err error) {
				want := filepath.Join(projectDir, "s", "subagents")
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v; want an error naming %s", err, want)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			projects := t.TempDir()
			projectDir := projectDirUnder(projects, worktree)
			if err := os.MkdirAll(projects, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.setup(t, projects, projectDir)
			got, err := locateSessions(projects, worktree)
			tt.check(t, projects, projectDir, got, err)
		})
	}

	// The engine rows read the known config directories;
	// each sets its own HOME, so they do not run in parallel.
	// homedEngine returns an engine told worktree, whose home is home, and its hub's board directory.
	// Its registry holds exactly numbers.
	homedEngine := func(t *testing.T, worktree shuttleengine.Worktree, home string, numbers ...int) (*Claude, string) {
		t.Helper()
		engine, board := engineWithAccounts(t, "", worktree, numbers...)
		engine.home = home
		return engine, board
	}
	writeSession := func(t *testing.T, configDir, id string, at time.Time) string {
		t.Helper()
		projectDir := projectDirUnder(filepath.Join(configDir, projectsDirName), worktree)
		writeParentTranscript(t, projectDir, id, []string{`{}`})
		path := filepath.Join(projectDir, id+".jsonl")
		touch(t, path, at)
		return path
	}
	sessionIDs := func(sessions []shuttleengine.LocatedSession) []string {
		var got []string
		for _, session := range sessions {
			got = append(got, session.ID)
		}
		return got
	}
	engineRows := []struct {
		name string
		// run writes the sessions and returns the engine to ask, and the refs it wants the located sessions to have.
		run     func(t *testing.T, root, home string) (engine *Claude, wantRefs []string)
		wantIDs []string
	}{
		{
			name: "a registered number's sessions and the default directory's are found",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				engine, _ := homedEngine(t, shuttleengine.Worktree{}, home, registeredOneTwo...)
				return engine, []string{writeSession(t, numberedConfigDir(home, 2), "a", earlier), writeSession(t, filepath.Join(home, ".claude"), "h", earlier)}
			},
			wantIDs: []string{"a.jsonl", "h.jsonl"},
		},
		{
			name: "the number the worktree's row names is searched after it left the registration",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				accountDir := t.TempDir()
				engine, _ := homedEngine(t, shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}, home, registeredOneTwo...)
				seedRows(t, accountDir, map[string]accountRow{"t": {Value: "C", Letter: "C", Account: "3"}})
				return engine, []string{writeSession(t, numberedConfigDir(home, 3), "d", earlier)}
			},
			wantIDs: []string{"d.jsonl"},
		},
		{
			name: "a kept run directory's recorded config directory is searched",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				engine, _ := homedEngine(t, shuttleengine.Worktree{}, home)
				shuttleCfg, err := shuttleengine.LoadConfig(engine.dirs, "shuttle")
				if err != nil {
					t.Fatalf("load the shuttle config: %v", err)
				}
				runDir := filepath.Join(shuttleengine.RunDirRoot(shuttleCfg, engine.dirs.Anchor), "run-1")
				if err := os.MkdirAll(runDir, 0o755); err != nil {
					t.Fatal(err)
				}
				workDir := filepath.Join(home, ".claude-work")
				if err := writeLaunchedAccount(runDir, launchedAccount{ConfigDir: workDir}); err != nil {
					t.Fatalf("write account.json: %v", err)
				}
				return engine, []string{writeSession(t, workDir, "w", earlier)}
			},
			wantIDs: []string{"w.jsonl"},
		},
		{
			name: "a session id in two directories is returned once, as the newer copy",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				engine, _ := homedEngine(t, shuttleengine.Worktree{}, home, registeredOneTwo...)
				writeSession(t, numberedConfigDir(home, 1), "x", earlier)
				return engine, []string{writeSession(t, numberedConfigDir(home, 2), "x", later)}
			},
			wantIDs: []string{"x.jsonl"},
		},
		{
			name: "a registry that fails to read still reads the default directory",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				engine, _ := homedEngine(t, shuttleengine.Worktree{}, home, registeredOneTwo...)
				writeClaudeLayer(t, filepath.Join(engine.stateDir, lymdirs.ClaudeRegistryDirName, lymdirs.ClaudeRegistryFileName), "not json")
				writeSession(t, numberedConfigDir(home, 1), "x", earlier)
				return engine, []string{writeSession(t, filepath.Join(home, ".claude"), "h", earlier)}
			},
			wantIDs: []string{"h.jsonl"},
		},
		{
			name: "the env module's CLAUDE_CONFIG_DIR is a known directory",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				engine, board := homedEngine(t, shuttleengine.Worktree{}, home, registeredOneTwo...)
				writeClaudeLayer(t, configengine.ConfigFile(board, "env"), envconfig.ConfigTemplate())
				writeClaudeLayer(t, configengine.MachineFile(board, "env"), fmt.Sprintf("vars:\n  %s: '%s'\n", claudeConfigDirEnv, filepath.Join(root, "env")))
				return engine, []string{writeSession(t, filepath.Join(root, "env"), "e", earlier)}
			},
			wantIDs: []string{"e.jsonl"},
		},
		{
			name: "an engine told no board directory reads the process's CLAUDE_CONFIG_DIR and ~/.claude",
			run: func(t *testing.T, root, home string) (*Claude, []string) {
				t.Setenv(claudeConfigDirEnv, filepath.Join(root, "process"))
				return New(), []string{writeSession(t, filepath.Join(home, ".claude"), "h", earlier), writeSession(t, filepath.Join(root, "process"), "p", earlier)}
			},
			wantIDs: []string{"h.jsonl", "p.jsonl"},
		},
	}
	for _, tt := range engineRows {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv(claudeConfigDirEnv, "")
			engine, wantRefs := tt.run(t, t.TempDir(), home)
			got, err := engine.LocateSessions(worktree)
			if err != nil {
				t.Fatalf("LocateSessions() error: %v", err)
			}
			if !reflect.DeepEqual(sessionIDs(got), tt.wantIDs) {
				t.Fatalf("LocateSessions() ids = %q; want %q", sessionIDs(got), tt.wantIDs)
			}
			var gotRefs []string
			for _, session := range got {
				gotRefs = append(gotRefs, session.Ref)
			}
			slices.Sort(wantRefs)
			slices.Sort(gotRefs)
			if !reflect.DeepEqual(gotRefs, wantRefs) {
				t.Errorf("LocateSessions() refs = %q; want %q", gotRefs, wantRefs)
			}
		})
	}
}

// TestClaude_LiveReadersReadTheLaunchedDirectory pins which config directory the live-transcript readers read.
// A session registered live under account A is read from A.
// Its worktree's row has moved to account B, which holds an older copy.
// A session with no live entry is read under the worktree's resolution, B.
// It sets HOME, so it does not run in parallel.
func TestClaude_LiveReadersReadTheLaunchedDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		worktree = "/hub/task"
		// forkLaunch is a transcript line that launches a fork whose result never arrives.
		// It gives the session one outstanding fork.
		forkLaunch = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Agent","input":{"subagent_type":"fork","prompt":"go"}}]}}`
	)
	tests := []struct {
		name string
		live bool
		// noResolvedCopy leaves B, the worktree's resolution, without any copy of the session.
		noResolvedCopy bool
		// want is the count of outstanding forks and of spawn calls the readers report;
		// only the copy under A has the launch.
		want int
	}{
		{name: "a live entry names the launched directory", live: true, want: 1},
		{name: "no live entry reads the worktree's resolution", live: false, want: 0},
		{name: "no live entry and no copy under the resolution reads the newest known copy", live: false, noResolvedCopy: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv(claudeConfigDirEnv, "")
			accountDir := t.TempDir()
			now := time.Unix(3_000_000, 0)
			engine, _ := engineWithAccounts(t, "",
				shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}, registeredOneTwo...)
			engine.now = func() time.Time { return now }
			dirA, dirB := numberedConfigDir(engine.home, 1), numberedConfigDir(engine.home, 2)
			seedRows(t, accountDir, map[string]accountRow{"t": {Value: "B", Letter: "B", Account: "2"}})

			writeParentTranscript(t, projectDirUnder(filepath.Join(dirA, projectsDirName), worktree), resumeTestID, []string{forkLaunch})
			if !tt.noResolvedCopy {
				olderCopy := projectDirUnder(filepath.Join(dirB, projectsDirName), worktree)
				writeParentTranscript(t, olderCopy, resumeTestID, []string{`{}`})
				if err := os.Chtimes(filepath.Join(olderCopy, resumeTestID+".jsonl"), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
					t.Fatal(err)
				}
			}
			if tt.live {
				registry := filepath.Join(dirA, sessionsDirName)
				if err := os.MkdirAll(registry, 0o755); err != nil {
					t.Fatal(err)
				}
				writeRegistryEntry(t, registry, "live.json", fmt.Sprintf(`{"pid":%d,"sessionId":%q}`, os.Getpid(), resumeTestID))
			}

			forks, err := engine.OutstandingForks(resumeTestID, worktree)
			if err != nil || len(forks) != tt.want {
				t.Errorf("OutstandingForks() = %+v, %v; want %d outstanding forks", forks, err, tt.want)
			}
			audit, err := engine.AuditForks([]string{resumeTestID}, worktree)
			if err != nil || audit.SpawnCalls != tt.want {
				t.Errorf("AuditForks() spawn calls = %d, %v; want %d", audit.SpawnCalls, err, tt.want)
			}
		})
	}
}
