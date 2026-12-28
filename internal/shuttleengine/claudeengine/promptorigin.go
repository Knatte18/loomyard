// promptorigin.go implements shuttleengine.PromptOriginReader for Claude.
// It tells a message sent through Remote Control from a line typed at the machine by the session's transcript.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"iter"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.PromptOriginReader = (*Claude)(nil)

const (
	// bridgeSessionEnv is the variable Claude Code sets for the hooks of a session whose Remote Control is connected.
	bridgeSessionEnv = "CLAUDE_CODE_BRIDGE_SESSION_ID"
	// queuedPromptSource is the promptSource of a prompt that passed through Claude Code's queue.
	// A line typed at the machine during a turn passes through it too.
	queuedPromptSource = "queued"
	// apiRequestEntry and assistantEntry are the types of the entries that show a request made to the model.
	// Neither carries a promptId.
	apiRequestEntry = "api-request"
	assistantEntry  = "assistant"
)

// promptEntry is what a transcript's user entry tells of the prompt whose turn it belongs to.
type promptEntry struct {
	Type     string `json:"type"`
	PromptID string `json:"promptId"`
	// PromptSource is empty for every entry but the prompt itself.
	PromptSource      string `json:"promptSource"`
	SkipSlashCommands bool   `json:"queueSkipSlashCommands"`
}

// SubmittedOrigin returns where the message the prompt hook input payload submits came from.
// The promptID is the one the input carries, and getenv reads the hook's environment.
// A session with no Remote Control, an empty promptID and an unreadable transcript all give the machine as the origin.
func (c *Claude) SubmittedOrigin(payload []byte, promptID string, getenv func(string) string) shuttleengine.PromptOrigin {
	return readOrigin(payload, promptID, getenv, submittedOriginIn)
}

// PromptOrigin returns where the prompt that started the turn promptID of the payload's session came from.
// getenv reads the hook's environment.
// A session with no Remote Control, an empty promptID and an unreadable transcript all give the machine as the origin.
func (c *Claude) PromptOrigin(payload []byte, promptID string, getenv func(string) string) shuttleengine.PromptOrigin {
	return readOrigin(payload, promptID, getenv, promptOriginIn)
}

// readOrigin returns the origin originIn finds for promptID in the transcript the payload names.
// originIn gets the lines of a tail of the transcript, and longer tails for as long as its answer is pending.
func readOrigin(payload []byte, promptID string, getenv func(string) string, originIn func(data []byte, promptID string) shuttleengine.PromptOrigin) shuttleengine.PromptOrigin {
	if getenv(bridgeSessionEnv) == "" || promptID == "" {
		return shuttleengine.PromptOriginMachine
	}
	origin := shuttleengine.PromptOriginPending
	_, ok := scanTranscript(transcriptPathOf(payload), func(data []byte) bool {
		origin = originIn(data, promptID)
		return origin != shuttleengine.PromptOriginPending
	})
	if !ok {
		return shuttleengine.PromptOriginMachine
	}
	return origin
}

// submittedOriginIn returns the origin the transcript lines in data give a message submitted now under promptID.
// It is untold when the turn promptID is already running, and pending when no line tells of that turn.
func submittedOriginIn(data []byte, promptID string) shuttleengine.PromptOrigin {
	// Claude Code gives a message it takes in during a turn the id of the prompt that started the turn.
	// A turn that is about to start has made no request to the model yet, while a running one has.
	// A tool result is no such sign: it may be written only after the hook has run,
	// and an interrupted call leaves one under the id of the prompt that follows it.
	if requestsModelInTurn(data, promptID) {
		return shuttleengine.PromptOriginUntold
	}
	return promptOriginIn(data, promptID)
}

// requestsModelInTurn reports whether data records a model request after a user entry of the turn promptID.
// The data holds transcript lines, oldest first.
func requestsModelInTurn(data []byte, promptID string) bool {
	inTurn := false
	for line := range bytes.Lines(data) {
		// Until the turn's first user entry, only a line naming the turn can matter.
		if !inTurn && !bytes.Contains(line, []byte(promptID)) {
			continue
		}
		var entry promptEntry
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		switch entry.Type {
		case "user":
			inTurn = inTurn || entry.PromptID == promptID
		case apiRequestEntry, assistantEntry:
			if inTurn {
				return true
			}
		}
	}
	return false
}

// promptOriginIn returns the origin the transcript lines in data record for the prompt that started the turn promptID.
// It is pending when no line records one.
func promptOriginIn(data []byte, promptID string) shuttleengine.PromptOrigin {
	for entry := range promptEntriesIn(data, promptID) {
		if entry.PromptSource == "" {
			continue
		}
		if entry.PromptSource == queuedPromptSource && entry.SkipSlashCommands {
			return shuttleengine.PromptOriginRemote
		}
		return shuttleengine.PromptOriginMachine
	}
	return shuttleengine.PromptOriginPending
}

// promptEntriesIn yields the user entries of the turn promptID among the transcript lines in data, oldest first.
func promptEntriesIn(data []byte, promptID string) iter.Seq[promptEntry] {
	return func(yield func(promptEntry) bool) {
		for line := range bytes.Lines(data) {
			if !bytes.Contains(line, []byte(promptID)) {
				continue
			}
			var entry promptEntry
			if json.Unmarshal(line, &entry) != nil || entry.Type != "user" || entry.PromptID != promptID {
				continue
			}
			if !yield(entry) {
				return
			}
		}
	}
}
