// promptorigin_contract_test.go checks the origin read against transcripts the installed Claude Code wrote.
// It needs two messages sent by hand before the run, one through Remote Control and one typed at the machine.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/promptrec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// liveEntry is what the contract reads of one transcript line.
type liveEntry struct {
	Type              string    `json:"type"`
	PromptID          string    `json:"promptId"`
	PromptSource      string    `json:"promptSource"`
	SkipSlashCommands bool      `json:"queueSkipSlashCommands"`
	Timestamp         time.Time `json:"timestamp"`
	Message           struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// newestEntry returns the transcript and the newest user entry that match accepts, of the lines holding holding.
// Both are zero when no session of accounts holds one.
func newestEntry(t *testing.T, accounts []numberedAccount, holding string, match func(liveEntry) bool) (transcript string, newest promptrec.Entry) {
	t.Helper()
	var at time.Time
	for _, account := range accounts {
		paths, err := filepath.Glob(filepath.Join(account.configDir, "projects", "*", "*.jsonl"))
		if err != nil {
			t.Fatalf("list account %d's transcripts: %v", account.number, err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read a transcript of account %d: %v", account.number, err)
			}
			for line := range bytes.Lines(data) {
				if !bytes.Contains(line, []byte(holding)) {
					continue
				}
				var entry liveEntry
				if json.Unmarshal(line, &entry) != nil || entry.Type != "user" || entry.PromptID == "" || !entry.Timestamp.After(at) {
					continue
				}
				if match(entry) {
					at, transcript = entry.Timestamp, path
					newest = promptrec.Entry{PromptID: entry.PromptID, PromptSource: entry.PromptSource,
						SkipSlashCommands: entry.SkipSlashCommands}
				}
			}
		}
	}
	return transcript, newest
}

// holdsToolResult reports whether a transcript entry's content opens with a tool result.
func holdsToolResult(content json.RawMessage) bool {
	var blocks []struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(content, &blocks) == nil && len(blocks) > 0 && blocks[0].Type == "tool_result"
}

// promptText returns the text of a transcript entry's content, a string or a list whose first block holds the text.
func promptText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil || len(blocks) == 0 {
		return ""
	}
	return blocks[0].Text
}

// holdsEntryInTurn reports whether data holds an entry of type entryType after a user entry of the turn promptID.
func holdsEntryInTurn(data []byte, promptID, entryType string) bool {
	inTurn := false
	for line := range bytes.Lines(data) {
		var entry liveEntry
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if inTurn && entry.Type == entryType {
			return true
		}
		inTurn = inTurn || entry.Type == "user" && entry.PromptID == promptID
	}
	return false
}

// TestPromptOrigin_Contract pins that Claude Code marks a Remote Control message as the reader expects.
// It also pins that a typed line carries no such mark, and that a turn records its model requests as recorded.
// Before the run, send each text as a whole message to a session with Remote Control connected.
// Send the first from another device and type the second at the machine.
// It skips when no transcript of a registered account holds one of them.
// It takes tier3 and is run by hand only, after an update of Claude Code.
func TestPromptOrigin_Contract(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()

	accounts, err := New().registeredAccounts()
	if err != nil {
		t.Fatalf("read the machine's registered accounts: %v", err)
	}
	messages := []struct {
		text string
		want shuttleengine.PromptOrigin
		// recorded are the recordings one of which the live entry's source and slash-command mark must match.
		recorded []promptrec.Entry
	}{
		{"origin contract: remote", shuttleengine.PromptOriginRemote, []promptrec.Entry{promptrec.Remote}},
		{"origin contract: machine", shuttleengine.PromptOriginMachine, []promptrec.Entry{promptrec.Typed, promptrec.Queued}},
	}
	for _, message := range messages {
		transcript, live := newestEntry(t, accounts, message.text, func(entry liveEntry) bool {
			return promptText(entry.Message.Content) == message.text
		})
		if transcript == "" {
			t.Skipf("no transcript holds the message %q", message.text)
		}
		payload, err := json.Marshal(map[string]string{"transcript_path": transcript})
		if err != nil {
			t.Fatalf("marshal the payload: %v", err)
		}
		if got := New().PromptOrigin(payload, live.PromptID, connectedEnv); got != message.want {
			t.Errorf("PromptOrigin of %q = %q; want %q", message.text, got, message.want)
		}
		if !slices.ContainsFunc(message.recorded, func(recorded promptrec.Entry) bool {
			return recorded.PromptSource == live.PromptSource && recorded.SkipSlashCommands == live.SkipSlashCommands
		}) {
			t.Errorf("the live entry of %q has promptSource %q and queueSkipSlashCommands %v, which no recording of it has",
				message.text, live.PromptSource, live.SkipSlashCommands)
		}
	}

	// No hand sends a prompt of the provider or a tool result, so the newest of each on the machine stands for them.
	transcript, provider := newestEntry(t, accounts, promptrec.Provider.PromptSource, func(entry liveEntry) bool {
		return entry.PromptSource == promptrec.Provider.PromptSource
	})
	if transcript == "" {
		t.Skip("no transcript holds a prompt the provider submitted")
	}
	payload, err := json.Marshal(map[string]string{"transcript_path": transcript})
	if err != nil {
		t.Fatalf("marshal the payload: %v", err)
	}
	if got := New().PromptOrigin(payload, provider.PromptID, connectedEnv); got != shuttleengine.PromptOriginMachine {
		t.Errorf("PromptOrigin of the provider's prompt = %q; want %q", got, shuttleengine.PromptOriginMachine)
	}
	transcript, result := newestEntry(t, accounts, "tool_result", func(entry liveEntry) bool {
		return holdsToolResult(entry.Message.Content)
	})
	if transcript == "" {
		t.Skip("no transcript holds a tool result")
	}
	if result.PromptSource != promptrec.ToolResult.PromptSource {
		t.Errorf("a live tool result has promptSource %q; want %q, as recorded", result.PromptSource, promptrec.ToolResult.PromptSource)
	}
	payload, err = json.Marshal(map[string]string{"transcript_path": transcript})
	if err != nil {
		t.Fatalf("marshal the payload: %v", err)
	}
	if got := New().SubmittedOrigin(payload, result.PromptID, connectedEnv); got != shuttleengine.PromptOriginUntold {
		t.Errorf("SubmittedOrigin in a turn with a tool result = %q; want %q", got, shuttleengine.PromptOriginUntold)
	}
	// An assistant entry alone satisfies the check above, but it may be written only after the hook has run.
	data, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatalf("read the transcript of the tool result: %v", err)
	}
	if !holdsEntryInTurn(data, result.PromptID, promptrec.MailAPIRequest.Type) {
		t.Errorf("the live turn holds no entry of the recorded type %q", promptrec.MailAPIRequest.Type)
	}
}
