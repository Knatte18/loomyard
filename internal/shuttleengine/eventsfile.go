// eventsfile.go holds the format of a run's events file and edit records file:
// the stamp line a hook writes before its payload line, the command that appends both, and the parser of their lines.

package shuttleengine

import (
	"bytes"
	"encoding/json"
	"time"
)

// Keys of the stamp line that a recording hook writes before its payload line.
// The stamp line is {"lym_stamp":"<hook event name>","lym_at":"<RFC 3339 UTC>"}.
const (
	StampHookKey = "lym_stamp"
	StampAtKey   = "lym_at"
)

// contentHashKey is the edit record's key for the hash of the edited file's content right after the edit.
// It is lym's own key, beside the provider's payload fields.
const contentHashKey = "content_hash"

// RecordingCommand returns the POSIX shell command that appends one hook event to an events file.
// quotedEventsPath is the file's path, already quoted for the shell.
// The command appends a stamp line that holds hookEventName and the hook-side time.
// The payload on standard input follows it, ended by a newline.
// A failed stamp never blocks the payload, and the command's exit status is the payload append's.
// An empty time in the stamp means no time.
func RecordingCommand(hookEventName, quotedEventsPath string) string {
	stamp := `printf '{"` + StampHookKey + `":"` + hookEventName + `","` + StampAtKey + `":"%s"}\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> ` + quotedEventsPath
	payload := "cat >> " + quotedEventsPath + " && printf '\\n' >> " + quotedEventsPath
	return stamp + "; " + payload
}

// pendingStamp is a stamp line not yet taken by a payload line.
type pendingStamp struct {
	hook string
	at   time.Time
}

// ParseSessionSignals parses events file bytes into session signals, in file order.
// signalFromPayload reads the signal of a payload line of the named hook, or reports false when the line yields none.
// A payload line takes its time from the nearest preceding untaken stamp naming its hook;
// it reads a zero time when no such stamp precedes it, or when the stamp's time is empty or malformed.
// The second result is the number of bytes consumed, up to the last newline-terminated line.
// A trailing run of stamp lines stays unconsumed, since no payload line follows them yet.
// Malformed lines and stamp lines yield no signal.
func ParseSessionSignals(data []byte, signalFromPayload func(hookName string, fields map[string]any) (SessionSignal, bool)) ([]SessionSignal, int) {
	var signals []SessionSignal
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
		if hook, ok := fields[StampHookKey].(string); ok {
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
	text, _ := fields[StampAtKey].(string)
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}

// FileEditSignal reads the payload line of a file edit, with the hash of the file's content.
// It reports false for a line naming no file.
func FileEditSignal(fields map[string]any) (SessionSignal, bool) {
	toolInput, _ := fields["tool_input"].(map[string]any)
	filePath, _ := toolInput["file_path"].(string)
	if filePath == "" {
		return SessionSignal{}, false
	}
	agentID, _ := fields["agent_id"].(string)
	contentHash, _ := fields[contentHashKey].(string)
	return SessionSignal{Kind: SessionSignalFileEdit, FilePath: filePath, AgentID: agentID, ContentHash: contentHash}, true
}
