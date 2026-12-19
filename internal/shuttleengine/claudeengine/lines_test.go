// lines_test.go holds the builders of the transcript, hook-payload and events data the tests feed the engine.
// It also holds the reader of the pane fixtures.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// writeNudgeTranscript writes the transcript at path: the assistant lines of each message.
// Each message is followed by a user line that answers its first call.
// A call is written as a "Tool" or "Tool:arg" entry, with a file named relative to dir;
// message i is dated i+1 minutes after nudgeFixtureBase and reports tokens of context.
// Every assistant line is a sidechain line when sidechain is true, as in a subagent's transcript.
// A message is one line unless it holds a `nudgeLineBreak` entry.
// A message of one `nudgeSidechain`, `nudgeMainChain` or `nudgeNoID` entry is written as that kind of line.
func writeNudgeTranscript(t *testing.T, dir, path string, tokens int, sidechain bool, messages [][]string) {
	t.Helper()
	var lines []string
	appendRecord := func(record map[string]any) {
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatalf("marshal transcript line: %v", err)
		}
		lines = append(lines, string(data))
	}
	for i, message := range messages {
		id, lineSidechain, lineTokens := fmt.Sprintf("msg-%d", i), sidechain, tokens
		switch {
		case slices.Equal(message, []string{nudgeSidechain}):
			message, lineSidechain = []string{"Read:short.go"}, true
		case slices.Equal(message, []string{nudgeMainChain}):
			message, lineSidechain, lineTokens = []string{"Read:short.go"}, false, 1
		case slices.Equal(message, []string{nudgeNoID}):
			message, id = []string{"Read:short.go"}, ""
		}
		lineBlocks := [][]map[string]any{nil}
		calls := 0
		for _, entry := range message {
			var block map[string]any
			switch entry {
			case nudgeLineBreak:
				lineBlocks = append(lineBlocks, nil)
				continue
			case nudgeTextBlock:
				block = map[string]any{"type": "text", "text": "thinking aloud"}
			default:
				name, input := nudgeCallInput(dir, entry)
				block = map[string]any{"type": "tool_use", "id": nudgeCallID(i, calls), "name": name, "input": input}
				calls++
			}
			lineBlocks[len(lineBlocks)-1] = append(lineBlocks[len(lineBlocks)-1], block)
		}
		for _, blocks := range lineBlocks {
			content := map[string]any{"content": blocks, "usage": map[string]any{"input_tokens": lineTokens}}
			if id != "" {
				content["id"] = id
			}
			appendRecord(map[string]any{
				"type":        "assistant",
				"isSidechain": lineSidechain,
				"timestamp":   nudgeFixtureBase.Add(time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano),
				"message":     content,
			})
		}
		appendRecord(map[string]any{
			"type":    "user",
			"message": map[string]any{"content": []map[string]any{{"type": "tool_result", "tool_use_id": nudgeCallID(i, 0), "content": "an assistant result"}}},
		})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the transcript directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
}

// assistantLine builds one transcript line of an assistant message carrying the given usage.
func assistantLine(id string, sidechain bool, input, cacheCreation, cacheRead, output int) string {
	return fmt.Sprintf(`{"type":"assistant","isSidechain":%t,"message":{"id":%q,"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}}}`,
		sidechain, id, input, cacheCreation, cacheRead, output)
}

// idlessLine builds one transcript line of an assistant message with no id and no uuid.
// It carries the given input and cache-read tokens and one output token.
func idlessLine(input, cacheRead int) string {
	return fmt.Sprintf(`{"type":"assistant","isSidechain":false,"message":{"usage":{"input_tokens":%d,"cache_creation_input_tokens":0,"cache_read_input_tokens":%d,"output_tokens":1}}}`, input, cacheRead)
}

// assistantBashLine renders one assistant tool_use line carrying a Bash command of the given size.
func assistantBashLine(commandBody string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","id":"t1","input":{"command":"%s"}}]}}`, commandBody)
}

// titleLine builds one custom-title transcript line.
func titleLine(title string) string {
	return `{"type":"custom-title","customTitle":"` + title + `"}`
}

// nestedToolUse renders one assistant transcript line holding a single tool_use block.
func nestedToolUse(id, name, input string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}}`, id, name, input)
}

// writeSessionTranscript writes lines as session sid's transcript under a temp HOME.
// It clears CLAUDE_CONFIG_DIR, so that HOME's config directory is the only one a read finds.
// It returns the workdir the transcript belongs to.
func writeSessionTranscript(t *testing.T, sid string, lines ...string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(claudeConfigDirEnv, "")
	workdir := filepath.Join(t.TempDir(), "work")
	dir := homeProjectDir(t, workdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return workdir
}

// writeForkTranscript writes lines as a newline-joined fork transcript at subagentsDir/name.
// It creates subagentsDir as needed and returns the full path written.
func writeForkTranscript(t *testing.T, subagentsDir, name string, lines []string) string {
	t.Helper()
	if err := os.MkdirAll(subagentsDir, 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", subagentsDir, err)
	}
	data := ""
	for _, line := range lines {
		data += line + "\n"
	}
	dest := filepath.Join(subagentsDir, name)
	if err := os.WriteFile(dest, []byte(data), 0o644); err != nil {
		t.Fatalf("write %q: %v", dest, err)
	}
	return dest
}

// writeNestedLayout writes a session that spawned a general-purpose subagent, agent-gp, and a fork, agent-direct.
// agent-gp spawned forks agent-first and agent-last in turn.
// Each fork's transcript opens with the history it inherits from its spawner, then holds its own calls.
// agent-last's own calls include an Agent call of its own.
// It sets HOME and returns the session id and workdir.
func writeNestedLayout(t *testing.T) (sessionID, workdir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	workdir = "/home/op/nested"
	sessionID = "sess-nested"
	projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))
	subagents := filepath.Join(projectDir, sessionID, "subagents")
	files := map[string]string{
		filepath.Join(projectDir, sessionID+".jsonl"): strings.Join([]string{spawnerMainSpawn, sessionBash, sessionOtherSpawn}, "\n"),
		filepath.Join(subagents, "agent-direct.jsonl"): strings.Join([]string{
			sessionBash, sessionOtherSpawn,
			nestedToolUse("toolu_DirectRead", "Read", `{"file_path":"/c"}`), nestedReport,
		}, "\n"),
		filepath.Join(subagents, "agent-direct.meta.json"): `{"agentType":"fork","isFork":true,"toolUseId":"toolu_DirectFork","spawnDepth":1}`,
		filepath.Join(subagents, "agent-gp.jsonl"):         strings.Join([]string{spawnerBash, spawnerFirstFork, spawnerLastFork, nestedReport}, "\n"),
		filepath.Join(subagents, "agent-gp.meta.json"):     `{"agentType":"general-purpose","toolUseId":"toolu_MainSpawn","spawnDepth":1}`,
		filepath.Join(subagents, "agent-first.jsonl"): strings.Join([]string{
			spawnerBash, spawnerFirstFork,
			nestedToolUse("toolu_FirstRead", "Read", `{"file_path":"/a"}`), nestedReport,
		}, "\n"),
		filepath.Join(subagents, "agent-first.meta.json"): `{"agentType":"fork","isFork":true,"toolUseId":"toolu_FirstFork","parentAgentId":"gp","spawnDepth":2}`,
		filepath.Join(subagents, "agent-last.jsonl"): strings.Join([]string{
			spawnerBash, spawnerFirstFork, spawnerLastFork,
			nestedToolUse("toolu_LastRead", "Read", `{"file_path":"/b"}`),
			nestedToolUse("toolu_LastOwnSpawn", "Agent", `{"subagent_type":"fork","prompt":"own"}`), nestedReport,
		}, "\n"),
		filepath.Join(subagents, "agent-last.meta.json"): `{"agentType":"fork","isFork":true,"toolUseId":"toolu_LastFork","parentAgentId":"gp","spawnDepth":2}`,
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0o644); err != nil {
			t.Fatalf("write %q: %v", path, err)
		}
	}
	return sessionID, workdir
}

// writeParentTranscript writes the JSON transcript lines, newline-joined, to projectDir/sessionID.jsonl.
// It creates projectDir when it does not exist.
func writeParentTranscript(t *testing.T, projectDir, sessionID string, lines []string) {
	t.Helper()
	writeForkTranscript(t, projectDir, sessionID+".jsonl", lines)
}

// writeSpawnBoundaryFixture copies the spawn-boundary fork transcript into a new temporary directory.
// It returns the transcript path.
// When meta is not empty, it also writes meta as the sibling .meta.json.
func writeSpawnBoundaryFixture(t *testing.T, meta string) string {
	t.Helper()
	dir := t.TempDir()
	transcript := filepath.Join(dir, "agent-a93e40b96f277c37a.jsonl")
	copyFixture(t, "fork-spawn-boundary.jsonl", transcript)
	if meta != "" {
		if err := os.WriteFile(filepath.Join(dir, "agent-a93e40b96f277c37a.meta.json"), []byte(meta), 0o644); err != nil {
			t.Fatalf("write meta.json: %v", err)
		}
	}
	return transcript
}

// writeTranscript writes body to a new transcript.jsonl under t.TempDir() and returns its path.
func writeTranscript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return path
}

// signalStamp builds one stamp line for hook with the given lym_at text.
func signalStamp(hook, at string) string {
	return fmt.Sprintf(`{"lym_stamp":%q,"lym_at":%q}`+"\n", hook, at)
}

// signalPayload builds one newline-terminated payload line from fields plus the hook name and a session id.
func signalPayload(t *testing.T, hook string, fields map[string]any) string {
	t.Helper()
	payload := map[string]any{"hook_event_name": hook, "session_id": "sess-1"}
	for key, value := range fields {
		payload[key] = value
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// stopLine builds one events.jsonl Stop line.
// It sets transcript_path only when transcript is non-empty, and background_tasks only when tasks is non-nil.
func stopLine(t *testing.T, transcript string, tasks any) []byte {
	t.Helper()
	fields := map[string]any{
		"hook_event_name":        "Stop",
		"last_assistant_message": "waiting on it",
	}
	if transcript != "" {
		fields["transcript_path"] = transcript
	}
	if tasks != nil {
		fields["background_tasks"] = tasks
	}
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// stopEventFor builds a Stop event whose payload names the given transcript path.
func stopEventFor(t *testing.T, transcriptPath string) shuttleengine.Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"hook_event_name": "Stop",
		"transcript_path": transcriptPath,
	})
	if err != nil {
		t.Fatalf("marshal stop payload: %v", err)
	}
	return shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: raw}
}

// paddedPayload marshals fields plus a padding field sized so the line is exactly size bytes.
func paddedPayload(t *testing.T, fields map[string]any, size int) string {
	t.Helper()
	fields["padding"] = ""
	base, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	fields["padding"] = strings.Repeat("x", size-len(base))
	line, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if len(line) != size {
		t.Fatalf("payload is %d bytes; want %d", len(line), size)
	}
	return string(line)
}

// readPaneFixture returns the text of the pane fixture name under testdata.
func readPaneFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(data)
}
