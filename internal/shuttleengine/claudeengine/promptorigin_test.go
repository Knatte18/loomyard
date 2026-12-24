// promptorigin_test.go covers which transcript entries mark a prompt as sent through Remote Control.

package claudeengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/promptrec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// connectedEnv is the environment of a hook whose session has Remote Control connected.
func connectedEnv(name string) string {
	if name == "CLAUDE_CODE_BRIDGE_SESSION_ID" {
		return "cse_01"
	}
	return ""
}

func TestPromptOrigin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	remote, queued, typed, provider, toolResult := promptrec.Remote, promptrec.Queued, promptrec.Typed, promptrec.Provider, promptrec.ToolResult
	// The filler puts the prompt's entry outside the first window of a backward read.
	filler := strings.Repeat(toolResult.Line, initialReadChunk/len(toolResult.Line)+1)
	disconnected := func(string) string { return "" }
	tests := []struct {
		name string
		// transcript is the file's content, empty for no file.
		transcript string
		promptID   string
		getenv     func(string) string
		want       shuttleengine.PromptOrigin
	}{
		{"RemoteMessage", typed.Line + remote.Line, remote.PromptID, connectedEnv, shuttleengine.PromptOriginRemote},
		{"RemoteMessageEarlyInALongTurn", remote.Line + filler, remote.PromptID, connectedEnv, shuttleengine.PromptOriginRemote},
		{"LineQueuedAtTheMachine", remote.Line + queued.Line, queued.PromptID, connectedEnv, shuttleengine.PromptOriginMachine},
		{"LineTypedAtTheMachine", remote.Line + typed.Line, typed.PromptID, connectedEnv, shuttleengine.PromptOriginMachine},
		{"PromptOfTheProvider", provider.Line, provider.PromptID, connectedEnv, shuttleengine.PromptOriginMachine},
		{"EntryNotWrittenYet", typed.Line + toolResult.Line, remote.PromptID, connectedEnv, shuttleengine.PromptOriginPending},
		{"SessionWithNoRemoteControl", remote.Line, remote.PromptID, disconnected, shuttleengine.PromptOriginMachine},
		{"PromptWithNoID", remote.Line, "", connectedEnv, shuttleengine.PromptOriginMachine},
		{"MissingTranscript", "", remote.PromptID, connectedEnv, shuttleengine.PromptOriginMachine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if tt.transcript != "" {
				if err := os.WriteFile(path, []byte(tt.transcript), 0o644); err != nil {
					t.Fatalf("write the transcript: %v", err)
				}
			}
			payload, err := json.Marshal(map[string]string{"transcript_path": path})
			if err != nil {
				t.Fatalf("marshal the payload: %v", err)
			}
			if got := New().PromptOrigin(payload, tt.promptID, tt.getenv); got != tt.want {
				t.Errorf("PromptOrigin(%q) = %q; want %q", tt.promptID, got, tt.want)
			}
		})
	}
}
