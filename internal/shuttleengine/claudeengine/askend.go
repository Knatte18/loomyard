// askend.go implements the ask-end hook: the hook command that runs when a tool call or a batch of them ends.
// It records in the events file that the asks of those calls have ended, while an ask is open.

package claudeengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.AskEndRecorder = (*Claude)(nil)

// askMarkerFileName is the file in a run directory that stands while an ask of the session may be open.
const askMarkerFileName = "open-ask"

// askCallKey is the ask-end record's key for the call that ended.
// It is lym's own key, beside Claude Code's payload fields.
const askCallKey = "ask_call"

// askEndRecord is the line the ask-end hook appends: Claude Code's payload shape without the call's input and output.
// AskCall is empty for a batch, which ends every call of its agent.
type askEndRecord struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	AskCall       string `json:"ask_call,omitempty"`
}

// quotedAskMarkerPath returns the shell-quoted path of the ask marker beside the events file at eventsPathPosix.
func quotedAskMarkerPath(eventsPathPosix string) string {
	return shell.Posix().Quote(path.Join(path.Dir(eventsPathPosix), askMarkerFileName))
}

// askEndHookStep returns the shell step that records the end of the call on standard input.
// The record goes to the events file at eventsPathPosix.
// With no ask marker it starts no process, so an ordinary tool call costs one file test.
func askEndHookStep(eventsPathPosix string) string {
	return "[ -f " + quotedAskMarkerPath(eventsPathPosix) + " ] && lym shuttle " + shuttleengine.AskEndHookVerb + " " + engineName + " " + shell.Posix().Quote(eventsPathPosix)
}

// callIdentity returns the identity of the tool call a payload names: a hash of its tool and input.
// It returns "" for a payload that names no tool.
func callIdentity(fields map[string]any) string {
	toolName, _ := fields["tool_name"].(string)
	if toolName == "" {
		return ""
	}
	// Marshalling a decoded value cannot fail, and it writes object keys in sorted order.
	input, _ := json.Marshal(fields["tool_input"])
	sum := sha256.Sum256([]byte(toolName + "\n" + string(input)))
	return hex.EncodeToString(sum[:])
}

// askEndSignal reads an ask-end record as the signal it carries.
func askEndSignal(fields map[string]any) shuttleengine.SessionSignal {
	agentID, _ := fields["agent_id"].(string)
	call, _ := fields[askCallKey].(string)
	return shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalAskEnd, AgentID: agentID, Call: call}
}

// RecordAskEnd appends the end of the call or batch a hook payload describes to the events file at eventsPath:
// a stamp line with the hook-side time, then the record, in one write.
// A payload of another hook, or one that ends no open ask, appends nothing.
// Once no ask is open, it removes the ask marker beside the events file.
func (c *Claude) RecordAskEnd(eventsPath string, payload []byte) error {
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		return fmt.Errorf("claudeengine: parse the ask-end hook input: %w", err)
	}
	record := askEndRecord{}
	record.HookEventName, _ = fields["hook_event_name"].(string)
	record.SessionID, _ = fields["session_id"].(string)
	record.AgentID, _ = fields["agent_id"].(string)
	switch record.HookEventName {
	case hookEventPostToolUse, hookEventPostToolUseFailure:
		record.AskCall = callIdentity(fields)
	case hookEventPostToolBatch:
	default:
		return nil
	}

	asks, err := c.readOpenAsks(eventsPath)
	if err != nil {
		return err
	}
	if asks.Apply(shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalAskEnd, AgentID: record.AgentID, Call: record.AskCall}) {
		if err := c.appendAskEnd(eventsPath, record); err != nil {
			return err
		}
	}
	if asks.Any() {
		return nil
	}
	return c.clearAskMarker(eventsPath)
}

// readOpenAsks returns the asks the events file at eventsPath leaves open.
func (c *Claude) readOpenAsks(eventsPath string) (shuttleengine.OpenAsks, error) {
	var asks shuttleengine.OpenAsks
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		return asks, fmt.Errorf("claudeengine: read the events file for its open asks: %w", err)
	}
	signals, _ := c.ParseSessionSignals(data)
	for _, signal := range signals {
		asks.Apply(signal)
	}
	return asks, nil
}

// appendAskEnd appends record under a stamp line to the events file at eventsPath, in one write.
func (c *Claude) appendAskEnd(eventsPath string, record askEndRecord) error {
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("claudeengine: marshal the ask-end record: %w", err)
	}
	stamp, err := json.Marshal(map[string]string{shuttleengine.StampHookKey: record.HookEventName, shuttleengine.StampAtKey: c.now().UTC().Format(time.RFC3339)})
	if err != nil {
		return fmt.Errorf("claudeengine: marshal the ask-end record's stamp: %w", err)
	}
	file, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("claudeengine: open the events file %s: %w", eventsPath, err)
	}
	// A recording hook writes its payload and the newline after it apart, and this write can land between the two.
	// The leading newline then ends that payload's line; elsewhere it leaves a blank line, which every reader skips.
	_, writeErr := file.WriteString("\n" + string(stamp) + "\n" + string(line) + "\n")
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("claudeengine: append the ask-end record to %s: %w", eventsPath, err)
	}
	return nil
}

// clearAskMarker removes the ask marker beside the events file at eventsPath, and restores it when an ask is open.
func (c *Claude) clearAskMarker(eventsPath string) error {
	markerPath := filepath.Join(filepath.Dir(eventsPath), askMarkerFileName)
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("claudeengine: remove the ask marker: %w", err)
	}
	// An ask hook appends its line before it touches the marker, so an ask whose marker was just removed shows here.
	asks, err := c.readOpenAsks(eventsPath)
	if err != nil || !asks.Any() {
		return err
	}
	if err := os.WriteFile(markerPath, nil, 0o644); err != nil {
		return fmt.Errorf("claudeengine: restore the ask marker: %w", err)
	}
	return nil
}
