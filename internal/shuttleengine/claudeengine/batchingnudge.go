// batchingnudge.go implements the batching nudge:
// the claude.batching_nudge block, the PostToolUse hook command that runs it, the per-run state file,
// and the judgment that answers the calling chain's breach of lym's batching rules with one line of additional context.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/bashlookup"
	"github.com/Knatte18/loomyard/internal/shuttleengine/batchingnudge"
	"github.com/Knatte18/loomyard/internal/state"
)

var _ shuttleengine.BatchingNudger = (*Claude)(nil)

// BatchingNudgeConfig is the claude.batching_nudge block:
// the switches and thresholds of the after-tool-call hook that nudges a session back to batching its calls.
// A running session keeps the values it started with.
type BatchingNudgeConfig = batchingnudge.Config

// batchingNudgeKey is the key of the claude.batching_nudge block.
const batchingNudgeKey = "batching_nudge"

// ValidateBatchingNudge refuses a claude.batching_nudge block a run could not use while the hook is on:
// a negative claude.batching_nudge.context_tokens, or a claude.batching_nudge.lookup_run below 1.
// So is a claude.batching_nudge.edit_run, claude.batching_nudge.slice_lines or claude.batching_nudge.max_nudges below 1.
// The refusal names the key and the way forward, lym config claude.
func ValidateBatchingNudge(cfg Config) error {
	low, found := cfg.BatchingNudge.LowThreshold()
	if !found {
		return nil
	}
	return fmt.Errorf("claudeengine: %s is %d, below its least value %d; way forward: lym config claude --set %s.%s=<n>",
		keyName(batchingNudgeKey+"."+low.Key), low.Value, low.Least, batchingNudgeKey, low.Key)
}

// Claude Code's names of the tools a batching breach is made of.
const (
	toolRead  = "Read"
	toolGrep  = "Grep"
	toolGlob  = "Glob"
	toolBash  = "Bash"
	toolEdit  = "Edit"
	toolWrite = "Write"
)

// batchingNudgeMatcher is the PostToolUse matcher of the batching hook: the tools a breach is made of,
// so no other tool call starts a process.
const batchingNudgeMatcher = toolRead + "|" + toolGrep + "|" + toolGlob + "|" + toolBash + "|" + toolEdit + "|" + toolWrite

// batchingNudgeStateFileName is the file in a run's hook folder that holds the run's nudge settings and count.
const batchingNudgeStateFileName = "batching-nudge.json"

// batchingNudgeHookCommand returns the PostToolUse command of the batching hook for the run's state file at quotedStatePath.
// A missing or failing lym never shows the session a hook error.
func batchingNudgeHookCommand(quotedStatePath string) string {
	return "lym shuttle " + shuttleengine.BatchingHookVerb + " claude " + quotedStatePath + "; true"
}

// The nudge lines, one per breach;
// each names the breach and quotes the rule it breaks.
const (
	lookupChainNudge = "[lym batching] Your last %d messages each made one lookup and nothing else. The rule: list every question, then send every grep and read for all of them in one message; wait for a result only to choose the next call, then send every call it unlocks and every call you know in one message."
	readSliceNudge   = "[lym batching] You read a slice of %s, %s. The rule: read a file whole, or every span you need from it, in one message; this overrides the Read tool's advice to read only the part you need, and never grep for a line and then read a slice around it."
	editChainNudge   = "[lym batching] Your last %d messages each held only edits. The rule: decide every edit before you make any, then make all of them in one message, every Edit and Write call together."
)

// nudgeLines are the nudge lines by breach.
var nudgeLines = batchingnudge.Lines{LookupChain: lookupChainNudge, ReadSlice: readSliceNudge, EditChain: editChainNudge}

// batchingNudgeCount is the nudges one chain of a session got: the main session's, or one subagent's or fork's.
type batchingNudgeCount struct {
	Nudges int `json:"nudges"`
	// Nudged is the id of the assistant message the latest nudge answered.
	Nudged string `json:"nudged_message"`
}

// batchingNudgeState is a run's nudge state file: the settings copied from claude.yaml,
// and the nudge count of the main session and of each subagent and fork.
type batchingNudgeState struct {
	Settings BatchingNudgeConfig `json:"settings"`
	// batchingNudgeCount is the main session's count.
	batchingNudgeCount
	// Agents holds each subagent's and fork's own count, keyed by its agent id.
	Agents map[string]batchingNudgeCount `json:"agents,omitempty"`
}

// NudgeSettings returns the settings the run started with.
func (s batchingNudgeState) NudgeSettings() BatchingNudgeConfig {
	return s.Settings
}

// NudgeCount returns the nudge count of the chain agentID names, the main session's for an empty id.
func (s batchingNudgeState) NudgeCount(agentID string) batchingnudge.Count {
	if agentID == "" {
		return batchingnudge.Count(s.batchingNudgeCount)
	}
	return batchingnudge.Count(s.Agents[agentID])
}

// WithNudgeCount returns s with the nudge count of the chain agentID names set to count.
// The agent map of s itself is left unchanged.
func (s batchingNudgeState) WithNudgeCount(agentID string, count batchingnudge.Count) batchingNudgeState {
	if agentID == "" {
		s.batchingNudgeCount = batchingNudgeCount(count)
		return s
	}
	agents := maps.Clone(s.Agents)
	if agents == nil {
		agents = map[string]batchingNudgeCount{}
	}
	agents[agentID] = batchingNudgeCount(count)
	s.Agents = agents
	return s
}

// seedBatchingNudgeState seeds the state file of the run in runDir with settings, before its session starts.
func seedBatchingNudgeState(runDir string, settings BatchingNudgeConfig) error {
	return writeBatchingNudgeState(filepath.Join(shuttleengine.HookDir(runDir), batchingNudgeStateFileName), settings)
}

// writeBatchingNudgeState seeds the state file at statePath with settings and no nudges.
func writeBatchingNudgeState(statePath string, settings BatchingNudgeConfig) error {
	return state.WriteJSON(statePath, batchingnudge.LockPath(statePath), batchingNudgeState{Settings: settings})
}

// batchingHookInput is the part of Claude Code's PostToolUse input the judgment reads.
type batchingHookInput struct {
	TranscriptPath string `json:"transcript_path"`
	AgentID        string `json:"agent_id"`
	ToolName       string `json:"tool_name"`
	ToolUseID      string `json:"tool_use_id"`
	ToolInput      struct {
		FilePath string `json:"file_path"`
		Offset   *int   `json:"offset"`
		Limit    *int   `json:"limit"`
		Command  string `json:"command"`
	} `json:"tool_input"`
}

// chainTranscript returns the transcript the call's own chain is written to:
// the session's for a main-chain call,
// and for a subagent's or fork's call its own transcript under the subagents directory beside the session's,
// unless transcript_path already names that file.
// It reports false for an agent id that is not a plain file name part.
func (in batchingHookInput) chainTranscript() (string, bool) {
	if in.AgentID == "" {
		return in.TranscriptPath, true
	}
	if strings.ContainsAny(in.AgentID, `/\`) || in.AgentID == "." || in.AgentID == ".." {
		return "", false
	}
	name := subagentTranscriptPrefix + in.AgentID + ".jsonl"
	if filepath.Base(in.TranscriptPath) == name {
		return in.TranscriptPath, true
	}
	return filepath.Join(subagentsDirOf(in.TranscriptPath), name), true
}

// sliced reports whether the call reads part of a file: a Read with a limit, or with an offset past the first line.
func (in batchingHookInput) sliced() bool {
	if in.ToolName != toolRead {
		return false
	}
	return in.ToolInput.Limit != nil || (in.ToolInput.Offset != nil && *in.ToolInput.Offset > 1)
}

// BatchingNudge judges the tool call a PostToolUse input describes
// and returns the hook output that adds one nudge line to the calling chain's context, or nil when no nudge is due.
// A returned nudge is counted in the run's state file at statePath.
// A call from a subagent or fork is judged against that agent's own transcript, context reading and nudge count,
// under the same settings as the main session.
// A Bash call whose command is no read-only lookup, a run with no state file,
// a chain below the context threshold and a chain at its nudge cap get none.
// The parallel calls of one message nudge at most once.
// A call whose message the transcript does not hold yet is waited for a bounded time;
// a call still missing at the bound gets none.
// The one call whose message first reaches the context threshold gets none
// when the transcript does not hold that message yet.
// A transcript that cannot be read gets no nudge and no error, since its format is a Claude Code internal.
func (c *Claude) BatchingNudge(statePath string, payload []byte) ([]byte, error) {
	var input batchingHookInput
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil, fmt.Errorf("claudeengine: parse the batching hook input: %w", err)
	}
	if input.TranscriptPath == "" || input.ToolUseID == "" {
		return nil, nil
	}
	// A Bash call that is no lookup makes a message that is neither a lookup nor edits,
	// so no breach can fire and the transcript is left unread.
	if input.ToolName == toolBash && !bashlookup.IsReadOnlyLookup(input.ToolInput.Command) {
		return nil, nil
	}
	transcript, ok := input.chainTranscript()
	if !ok {
		return nil, nil
	}
	sidechain := input.AgentID != ""
	line, err := batchingnudge.Call[batchingNudgeState]{
		StatePath: statePath,
		Chain:     input.AgentID,
		Await: func(settings BatchingNudgeConfig) ([]byte, bool) {
			return c.awaitCallInTranscript(transcript, input.ToolUseID, sidechain, settings.ContextTokens)
		},
		Judge: func(settings BatchingNudgeConfig, tail []byte, lastNudged string) (messageID, line string) {
			if !contextReached(tail, sidechain, settings.ContextTokens) {
				return "", ""
			}
			messages := tailMessages(tail, sidechain)
			current := messageHolding(messages, input.ToolUseID)
			if messages[current].id == lastNudged {
				return "", ""
			}
			return messages[current].id, judgeBatching(settings, messages, current, input)
		},
	}.Nudge()
	if err != nil {
		return nil, fmt.Errorf("claudeengine: %w", err)
	}
	if line == "" {
		return nil, nil
	}
	return hookContext(hookEventPostToolUse, line)
}

// contextReached reports whether the latest context reading of the chain in tail is known and at least contextTokens.
func contextReached(tail []byte, sidechain bool, contextTokens int) bool {
	reading, _ := latestReading(tail, sidechain)
	return reading.Known && reading.Tokens >= contextTokens
}

// awaitCallInTranscript waits for a message of the chain to hold the call toolUseID.
// It returns the tail of the transcript at transcriptPath once one does.
// It reports false when none does within the wait's bound.
// It reports false at once for a transcript that cannot be read.
// It also reports false at once for a chain whose context is below contextTokens
// by the transcript's latest reading as the wait starts.
// While the call's message is not in the transcript yet, that reading is the previous message's,
// so the one call whose message first reaches contextTokens gets false.
func (c *Claude) awaitCallInTranscript(transcriptPath, toolUseID string, sidechain bool, contextTokens int) ([]byte, bool) {
	return c.transcriptWait.Tail(batchingnudge.Record{
		Path:         transcriptPath,
		WorthWaiting: func(tail []byte) bool { return contextReached(tail, sidechain, contextTokens) },
		HoldsCall: func(tail []byte) bool {
			return messageHolding(tailMessages(tail, sidechain), toolUseID) >= 0
		},
	})
}

// tailMessage is one assistant message of a transcript tail's chain:
// its id, the time of its first line and its tool calls in order.
type tailMessage struct {
	id    string
	at    time.Time
	calls []tailCall
}

// tailCall is one tool call of a tail message, with the file path or the shell command its input names.
type tailCall struct {
	id       string
	name     string
	filePath string
	command  string
}

// lookup reports whether the call is one lookup: a Read, Grep or Glob call,
// or a Bash call whose command is a read-only lookup.
func (call tailCall) lookup() bool {
	switch call.name {
	case toolRead, toolGrep, toolGlob:
		return true
	case toolBash:
		return bashlookup.IsReadOnlyLookup(call.command)
	}
	return false
}

// tailMessages groups the assistant lines of tail's chain by message id, in the order each message first appears:
// the sidechain lines of a subagent's transcript when sidechain is true, and the main-chain lines otherwise.
// A line that does not parse, a line of the other chain and a line with no message id are skipped.
func tailMessages(tail []byte, sidechain bool) []tailMessage {
	var messages []tailMessage
	index := map[string]int{}
	for _, line := range bytes.Split(tail, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"assistant"`)) {
			continue
		}
		var record struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Timestamp   string `json:"timestamp"`
			Message     struct {
				ID      string          `json:"id"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &record) != nil || record.Type != "assistant" || record.IsSidechain != sidechain || record.Message.ID == "" {
			continue
		}
		i, seen := index[record.Message.ID]
		if !seen {
			at, _ := time.Parse(time.RFC3339Nano, record.Timestamp)
			i = len(messages)
			index[record.Message.ID] = i
			messages = append(messages, tailMessage{id: record.Message.ID, at: at})
		}
		messages[i].calls = append(messages[i].calls, contentToolCalls(record.Message.Content)...)
	}
	return messages
}

// contentToolCalls returns the tool calls of an assistant line's content,
// with the file path or shell command a call's input names.
func contentToolCalls(content json.RawMessage) []tailCall {
	var blocks []struct {
		Type  string `json:"type"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Input struct {
			FilePath string `json:"file_path"`
			Command  string `json:"command"`
		} `json:"input"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	var calls []tailCall
	for _, block := range blocks {
		if block.Type == "tool_use" {
			calls = append(calls, tailCall{id: block.ID, name: block.Name, filePath: block.Input.FilePath, command: block.Input.Command})
		}
	}
	return calls
}

// messageHolding returns the index of the message holding the call toolUseID, or -1 when no message holds it.
func messageHolding(messages []tailMessage, toolUseID string) int {
	for i := len(messages) - 1; i >= 0; i-- {
		for _, call := range messages[i].calls {
			if call.id == toolUseID {
				return i
			}
		}
	}
	return -1
}

// kindOf classes message m; the edits are its Edit and Write calls.
func kindOf(m tailMessage) batchingnudge.Kind {
	if len(m.calls) == 0 {
		return batchingnudge.KindOther
	}
	if len(m.calls) == 1 && m.calls[0].lookup() {
		return batchingnudge.KindLookup
	}
	for _, call := range m.calls {
		if call.name != toolEdit && call.name != toolWrite {
			return batchingnudge.KindOther
		}
	}
	return batchingnudge.KindEdits
}

// judgeBatching returns the nudge line for the first breach the call in message current makes, or "" for none.
func judgeBatching(settings BatchingNudgeConfig, messages []tailMessage, current int, input batchingHookInput) string {
	message := batchingnudge.Message{Current: current, KindAt: func(i int) batchingnudge.Kind { return kindOf(messages[i]) }}
	if input.sliced() {
		message.SliceBreach = func() (file, reason string) {
			return input.ToolInput.FilePath, sliceBreach(settings, messages, current, input.ToolInput.FilePath)
		}
	}
	return nudgeLines.FirstBreach(settings, message)
}

// sliceBreach returns why a sliced Read of filePath in message current breaks the rule, or "" when it does not:
// the file holds fewer than the settings' slice lines,
// or the latest earlier message that read it is not older than the file's last modification.
// A file that cannot be read is no breach,
// and neither is a long file that cannot be statted.
func sliceBreach(settings BatchingNudgeConfig, messages []tailMessage, current int, filePath string) string {
	lines, err := shuttleengine.CountLinesUpTo(filePath, settings.SliceLines)
	facts := batchingnudge.SliceFacts{LinesKnown: err == nil, Lines: lines}
	if info, err := os.Stat(filePath); err == nil {
		facts.Statted, facts.ModTime = true, info.ModTime()
	}
scan:
	for i := current - 1; i >= 0; i-- {
		for _, call := range messages[i].calls {
			if call.name == toolRead && call.filePath == filePath {
				facts.LastReadAt = messages[i].at
				break scan
			}
		}
	}
	return settings.SliceReason(facts)
}
