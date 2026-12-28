// events.go reads a run's events file, where the launch's hooks append a stamp line and a payload line per hook event.
// Its parsers yield the turn ends and the session signals.

package codexengine

import (
	"encoding/json"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.SessionSignalParser = (*Codex)(nil)

// ParseEvents parses the events file into events:
// each Stop payload becomes a stop event carrying its last_assistant_message.
// Codex fires no Stop for an interrupted turn, so an interrupt yields no event.
// It is lenient: stamp lines, malformed lines and other hooks yield nothing, since the file may still be growing.
func (c *Codex) ParseEvents(data []byte) ([]shuttleengine.Event, error) {
	var events []shuttleengine.Event
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var payload struct {
			HookEventName        string `json:"hook_event_name"`
			LastAssistantMessage string `json:"last_assistant_message"`
		}
		if err := json.Unmarshal([]byte(trimmed), &payload); err != nil || payload.HookEventName != hookEventStop {
			continue
		}
		events = append(events, shuttleengine.Event{
			Kind:    shuttleengine.EventStop,
			Message: payload.LastAssistantMessage,
			Raw:     []byte(line),
		})
	}
	return events, nil
}

// ParseSessionSignals parses events file bytes into session signals, in file order, with the number of bytes consumed.
// SessionStart reads as a session start, UserPromptSubmit as a turn start, and Stop as a turn end.
// PermissionRequest reads as an ask, and the exit record reads as a session end that ends the process.
// A PostToolUse line that names a file reads as a file edit with its agent id and content hash.
// Any other hook yields no signal.
func (c *Codex) ParseSessionSignals(data []byte) ([]shuttleengine.SessionSignal, int) {
	return shuttleengine.ParseSessionSignals(data, signalFromPayload)
}

// signalFromPayload reads the signal a payload line of the named hook carries, or false when the hook yields none.
func signalFromPayload(hookName string, fields map[string]any) (shuttleengine.SessionSignal, bool) {
	switch hookName {
	case hookEventStop:
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalTurnEnd, Event: true}, true
	case hookEventUserPromptSubmit:
		prompt, _ := fields["prompt"].(string)
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalTurnStart, Instruction: typedInstruction(prompt)}, true
	case hookEventPermissionRequest:
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalAsk}, true
	case hookEventSessionStart:
		source, _ := fields["source"].(string)
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalSessionStart, Source: sessionStartSource(source)}, true
	case exitRecordEvent:
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalSessionEnd, Reason: exitRecordReason, EndsProcess: true}, true
	case hookEventPostToolUse:
		return shuttleengine.FileEditSignal(fields)
	}
	return shuttleengine.SessionSignal{}, false
}

// typedInstruction returns a UserPromptSubmit prompt as a typed instruction, or "" for a slash command.
// A slash command is a command to Codex's own interface.
// A prompt is a slash command when its first word starts with "/" and holds no further "/".
// So a prompt that opens with a multi-segment path is an instruction.
func typedInstruction(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if words := strings.Fields(trimmed); len(words) > 0 && strings.HasPrefix(words[0], "/") && !strings.Contains(words[0][1:], "/") {
		return ""
	}
	return trimmed
}

// sessionStartSource maps a SessionStart payload's source to the provider-neutral source.
// startup and resume map to their own sources, and any other source, a fork's included, maps to the empty source.
func sessionStartSource(source string) shuttleengine.SessionStartSource {
	switch source {
	case "startup":
		return shuttleengine.SessionStartStartup
	case "resume":
		return shuttleengine.SessionStartResume
	}
	return ""
}
