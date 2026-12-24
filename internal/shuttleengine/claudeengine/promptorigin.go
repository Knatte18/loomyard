// promptorigin.go implements shuttleengine.PromptOriginReader for Claude.
// It tells a message sent through Remote Control from a line typed at the machine by the session's transcript.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"os"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.PromptOriginReader = (*Claude)(nil)

const (
	// bridgeSessionEnv is the variable Claude Code sets for the hooks of a session whose Remote Control is connected.
	bridgeSessionEnv = "CLAUDE_CODE_BRIDGE_SESSION_ID"
	// queuedPromptSource is the promptSource of a prompt that passed through Claude Code's queue.
	// A line typed at the machine during a turn passes through it too.
	queuedPromptSource = "queued"
)

// PromptOrigin returns where the prompt promptID of the session the hook input payload names came from.
// getenv reads the hook's environment.
// A session with no Remote Control, a prompt with no id and an unreadable transcript all give the machine as the origin.
func (c *Claude) PromptOrigin(payload []byte, promptID string, getenv func(string) string) shuttleengine.PromptOrigin {
	var input struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if getenv(bridgeSessionEnv) == "" || promptID == "" || json.Unmarshal(payload, &input) != nil {
		return shuttleengine.PromptOriginMachine
	}
	transcript, err := os.Open(input.TranscriptPath)
	if err != nil {
		return shuttleengine.PromptOriginMachine
	}
	defer transcript.Close()
	info, err := transcript.Stat()
	if err != nil {
		return shuttleengine.PromptOriginMachine
	}
	origin := shuttleengine.PromptOriginPending
	readBackward(transcript, info.Size(), initialReadChunk, func(data []byte) bool {
		origin = promptOriginIn(data, promptID)
		return origin != shuttleengine.PromptOriginPending
	})
	return origin
}

// promptOriginIn returns the origin the transcript lines in data record for the prompt promptID.
// It is pending when no line records one.
func promptOriginIn(data []byte, promptID string) shuttleengine.PromptOrigin {
	for line := range bytes.Lines(data) {
		if !bytes.Contains(line, []byte(promptID)) {
			continue
		}
		var entry struct {
			Type              string `json:"type"`
			PromptID          string `json:"promptId"`
			PromptSource      string `json:"promptSource"`
			SkipSlashCommands bool   `json:"queueSkipSlashCommands"`
		}
		// A tool result of the prompt's turn carries the prompt's id too, with no source.
		if json.Unmarshal(line, &entry) != nil || entry.Type != "user" || entry.PromptID != promptID || entry.PromptSource == "" {
			continue
		}
		if entry.PromptSource == queuedPromptSource && entry.SkipSlashCommands {
			return shuttleengine.PromptOriginRemote
		}
		return shuttleengine.PromptOriginMachine
	}
	return shuttleengine.PromptOriginPending
}
