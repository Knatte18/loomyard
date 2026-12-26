// signals.go implements ParseSessionSignals, which reads a run's events.jsonl into provider-neutral session signals.
// It holds Claude payload-shape knowledge the signals need.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Keys of the stamp line that a recording hook writes before its payload line.
// The stamp line is {"lym_stamp":"<hook event name>","lym_at":"<RFC 3339 UTC>"}.
const (
	stampHookKey = "lym_stamp"
	stampAtKey   = "lym_at"
)

// Hook event names a payload line carries in hook_event_name.
const (
	hookEventStop             = "Stop"
	hookEventStopFailure      = "StopFailure"
	hookEventUserPromptSubmit = "UserPromptSubmit"
	hookEventPreToolUse       = "PreToolUse"
	hookEventNotification     = "Notification"
	hookEventSessionEnd       = "SessionEnd"
	hookEventSessionStart     = "SessionStart"
	hookEventPostToolUse      = "PostToolUse"

	hookEventPermissionRequest  = "PermissionRequest"
	hookEventPostToolUseFailure = "PostToolUseFailure"
	// PostToolBatch fires when every call of an agent's batch has ended, denied ones included.
	// It comes before the agent's next call.
	hookEventPostToolBatch = "PostToolBatch"
)

// SessionStartupPayloadFixture is the payload line Claude's SessionStart hook records when a fresh session starts,
// for a stubbed provider standing in for claude.
// Appended to a run's events file, it reads as the session start a real launch records.
const SessionStartupPayloadFixture = `{"hook_event_name":"` + hookEventSessionStart + `","source":"startup"}`

// askUserQuestionToolName is the tool whose PreToolUse payload is an ask.
const askUserQuestionToolName = "AskUserQuestion"

// Notification types the parser reads: those that wait on an answer, the answer to one, and the idle notice.
const (
	notificationPermissionPrompt     = "permission_prompt"
	notificationElicitationDialog    = "elicitation_dialog"
	notificationElicitationURLDialog = "elicitation_url_dialog"
	notificationElicitationResponse  = "elicitation_response"
	notificationIdlePrompt           = "idle_prompt"
)

// elicitationCall is the call of an elicitation dialog's ask and ask end, which no tool call raises.
// It equals no call identity of a tool.
// A permission prompt repeats the ask of a tool call, so it names no call, while an elicitation is an ask of its own.
const elicitationCall = "elicitation"

// notificationSignals maps a Notification payload's type to the kind and call of the signal it yields.
// A type absent from it, such as agent_needs_input, yields no signal.
var notificationSignals = map[string]struct {
	kind shuttleengine.SessionSignalKind
	call string
}{
	notificationPermissionPrompt:     {kind: shuttleengine.SessionSignalAsk},
	notificationElicitationDialog:    {kind: shuttleengine.SessionSignalAsk, call: elicitationCall},
	notificationElicitationURLDialog: {kind: shuttleengine.SessionSignalAsk, call: elicitationCall},
	notificationElicitationResponse:  {kind: shuttleengine.SessionSignalAskEnd, call: elicitationCall},
	notificationIdlePrompt:           {kind: shuttleengine.SessionSignalIdleNotice},
}

// stopFailureModelNotFound is the StopFailure error Claude Code writes when the API does not know the session's model.
const stopFailureModelNotFound = "model_not_found"

// SessionEnd reasons that end Claude's process.
const (
	sessionEndReasonLogout         = "logout"
	sessionEndReasonPromptInputEnd = "prompt_input_exit"
	sessionEndReasonOther          = "other"
)

var _ shuttleengine.SessionSignalParser = (*Claude)(nil)

// pendingStamp is a stamp line not yet taken by a payload line.
type pendingStamp struct {
	hook string
	at   time.Time
}

// ParseSessionSignals parses events.jsonl bytes into session signals, in file order.
// A payload line takes its time from the nearest preceding untaken stamp naming its hook;
// it reads a zero time when no such stamp precedes it, or when the stamp's time is empty or malformed.
// The second result is the number of bytes consumed, up to the last newline-terminated line.
// A trailing run of stamp lines stays unconsumed, since no payload line follows them yet.
// Malformed lines, stamp lines and unknown hooks yield no signal.
func (c *Claude) ParseSessionSignals(data []byte) ([]shuttleengine.SessionSignal, int) {
	var signals []shuttleengine.SessionSignal
	var pending []pendingStamp
	holdFrom := -1
	offset := 0

	for offset < len(data) {
		newline := bytes.IndexByte(data[offset:], '\n')
		if newline < 0 {
			break
		}
		lineStart := offset
		line := data[offset : offset+newline]
		offset += newline + 1

		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(trimmed, &fields); err != nil {
			holdFrom = -1
			continue
		}
		if hook, ok := fields[stampHookKey].(string); ok {
			pending = append(pending, pendingStamp{hook: hook, at: parseStampTime(fields)})
			if holdFrom < 0 {
				holdFrom = lineStart
			}
			continue
		}
		holdFrom = -1

		hookName, ok := fields["hook_event_name"].(string)
		if !ok {
			continue
		}
		var at time.Time
		for i := len(pending) - 1; i >= 0; i-- {
			if pending[i].hook == hookName {
				at = pending[i].at
				pending = append(pending[:i], pending[i+1:]...)
				break
			}
		}
		if signal, ok := signalFromPayload(hookName, fields); ok {
			signal.At = at
			signal.SessionID, _ = fields["session_id"].(string)
			signal.Raw = append([]byte(nil), line...)
			signals = append(signals, signal)
		}
	}

	if holdFrom >= 0 {
		return signals, holdFrom
	}
	return signals, offset
}

// parseStampTime reads a stamp line's RFC 3339 time, or the zero time when it is empty or malformed.
func parseStampTime(fields map[string]any) time.Time {
	text, _ := fields[stampAtKey].(string)
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}

// signalFromPayload reads the signal a payload line of the named hook carries, or false when the hook yields none.
func signalFromPayload(hookName string, fields map[string]any) (shuttleengine.SessionSignal, bool) {
	switch hookName {
	case hookEventStop:
		return shuttleengine.SessionSignal{
			Kind:        shuttleengine.SessionSignalTurnEnd,
			Outstanding: outstandingBackgroundTasks(fields),
			Event:       true,
		}, true
	case hookEventStopFailure:
		errorType, _ := fields["error"].(string)
		return shuttleengine.SessionSignal{
			Kind:          shuttleengine.SessionSignalAPIErrorTurnEnd,
			ErrorText:     apiErrorText(fields),
			ModelRejected: errorType == stopFailureModelNotFound}, true
	case hookEventUserPromptSubmit:
		prompt, _ := fields["prompt"].(string)
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalTurnStart, Instruction: typedInstruction(prompt)}, true
	case hookEventPreToolUse:
		if toolName, _ := fields["tool_name"].(string); toolName != askUserQuestionToolName {
			return shuttleengine.SessionSignal{}, false
		}
		signal := askSignal(fields)
		signal.Event = true
		return signal, true
	case hookEventPermissionRequest:
		return askSignal(fields), true
	case hookEventNotification:
		notificationType, _ := fields["notification_type"].(string)
		notification, ok := notificationSignals[notificationType]
		if !ok {
			return shuttleengine.SessionSignal{}, false
		}
		signal := shuttleengine.SessionSignal{Kind: notification.kind, Call: notification.call}
		if notification.kind != shuttleengine.SessionSignalIdleNotice {
			signal.AgentID, _ = fields["agent_id"].(string)
		}
		return signal, true
	case hookEventSessionEnd:
		reason, _ := fields["reason"].(string)
		return shuttleengine.SessionSignal{
			Kind:        shuttleengine.SessionSignalSessionEnd,
			Reason:      reason,
			EndsProcess: sessionEndReasonEndsProcess(reason),
		}, true
	case hookEventSessionStart:
		source, _ := fields["source"].(string)
		return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalSessionStart, Source: sessionStartSource(source)}, true
	case hookEventPostToolUse:
		if _, endsAsk := fields[askCallKey]; endsAsk {
			return askEndSignal(fields), true
		}
		return fileEditSignal(fields)
	case hookEventPostToolUseFailure, hookEventPostToolBatch:
		return askEndSignal(fields), true
	}
	return shuttleengine.SessionSignal{}, false
}

// askSignal returns the ask a payload raises, naming its agent and, when the payload names a tool, the call that waits.
func askSignal(fields map[string]any) shuttleengine.SessionSignal {
	agentID, _ := fields["agent_id"].(string)
	return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalAsk, AgentID: agentID, Call: callIdentity(fields)}
}

// fileEditSignal reads a PostToolUse line the edit hook recorded as a file edit, with the file's content hash.
// It reports false for a line naming no file.
func fileEditSignal(fields map[string]any) (shuttleengine.SessionSignal, bool) {
	toolInput, _ := fields["tool_input"].(map[string]any)
	filePath, _ := toolInput["file_path"].(string)
	if filePath == "" {
		return shuttleengine.SessionSignal{}, false
	}
	agentID, _ := fields["agent_id"].(string)
	contentHash, _ := fields[contentHashKey].(string)
	return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalFileEdit, FilePath: filePath, AgentID: agentID, ContentHash: contentHash}, true
}

// taskNotificationPrefix opens the prompt Claude Code submits by itself when a background task or fork finishes.
const taskNotificationPrefix = "<task-notification>"

// typedInstruction returns the trimmed UserPromptSubmit prompt as a typed instruction.
// A task notification and a slash command are not instructions to the agent, so it returns "" for them.
// A prompt is a slash command when its first word starts with "/" and holds no further "/";
// a prompt that opens with a multi-segment path is therefore an instruction.
// A prompt opening with a one-segment path such as "/etc" reads as a command, since it is indistinguishable from one.
func typedInstruction(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if strings.HasPrefix(trimmed, taskNotificationPrefix) {
		return ""
	}
	if words := strings.Fields(trimmed); len(words) > 0 && strings.HasPrefix(words[0], "/") && !strings.Contains(words[0][1:], "/") {
		return ""
	}
	return trimmed
}

// sessionStartSource maps a SessionStart payload's source string to the provider-neutral source.
// Any other string maps to the empty source.
func sessionStartSource(source string) shuttleengine.SessionStartSource {
	switch source {
	case "startup":
		return shuttleengine.SessionStartStartup
	case "resume":
		return shuttleengine.SessionStartResume
	case "clear":
		return shuttleengine.SessionStartClear
	case "compact":
		return shuttleengine.SessionStartCompact
	}
	return ""
}

// apiErrorText returns a StopFailure payload's text from error, else error_details, else last_assistant_message.
func apiErrorText(fields map[string]any) string {
	for _, key := range []string{"error", "error_details", "last_assistant_message"} {
		if text, _ := fields[key].(string); text != "" {
			return text
		}
	}
	return ""
}

// sessionEndReasonEndsProcess reports whether a SessionEnd reason ends Claude's process;
// clear, resume and any unknown reason leave it running.
func sessionEndReasonEndsProcess(reason string) bool {
	switch reason {
	case sessionEndReasonLogout, sessionEndReasonPromptInputEnd, sessionEndReasonOther:
		return true
	}
	return false
}
