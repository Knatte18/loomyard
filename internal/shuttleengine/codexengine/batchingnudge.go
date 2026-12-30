// batchingnudge.go implements the Codex batching nudge: the codex.batching_nudge block, the PostToolUse hook command,
// the per-run state file, and the judgment of the calling thread's rollout for a breach of lym's batching rules,
// which answers with one line of additional context.

package codexengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/bashlookup"
	"github.com/Knatte18/loomyard/internal/shuttleengine/batchingnudge"
	"github.com/Knatte18/loomyard/internal/state"
)

var _ shuttleengine.BatchingNudger = (*Codex)(nil)

// BatchingNudgeConfig is the codex.batching_nudge block.
// It holds the switches and thresholds of the after-tool-call hook that nudges a session back to batching its calls.
// A chain is one thread of a run, the session's or a child's, and a message is one top-level call of it.
// A running session keeps the values it started with.
type BatchingNudgeConfig = batchingnudge.Config

// batchingNudgeKey is the key of the codex.batching_nudge block.
const batchingNudgeKey = "batching_nudge"

// validateBatchingNudge refuses a codex.batching_nudge block a run could not use while the hook is on:
// a negative codex.batching_nudge.context_tokens, or a codex.batching_nudge.lookup_run below 1.
// So is a codex.batching_nudge.edit_run, codex.batching_nudge.slice_lines or codex.batching_nudge.max_nudges below 1.
func validateBatchingNudge(nudge BatchingNudgeConfig) error {
	low, found := nudge.LowThreshold()
	if !found {
		return nil
	}
	return fmt.Errorf("%s is %d, below its least value %d", keyName(batchingNudgeKey+"."+low.Key), low.Value, low.Least)
}

// toolNameApplyPatch is the tool name a nested apply_patch call's PostToolUse payload carries.
const toolNameApplyPatch = "apply_patch"

// batchingNudgeStateFileName is the file in a run's hook folder that holds the run's nudge settings and counts.
const batchingNudgeStateFileName = "batching-nudge.json"

// batchingNudgeHookCommand returns the PostToolUse command of the batching hook over the run's state file at statePath:
// the shuttle verb, told this engine's registry name.
// It prints the verb's output when the verb prints one and the empty hook output otherwise, exiting 0 either way,
// so a missing or failing lym never shows the session a hook error.
func batchingNudgeHookCommand(statePath string) string {
	verb := "lym shuttle " + shuttleengine.BatchingHookVerb + " " + engineName + " " + shell.Posix().Quote(statePath)
	return `out=$(` + verb + `); [ -n "$out" ] && printf '%s\n' "$out" || ` + emptyHookOutput
}

// The nudge lines, one per breach; each names the breach and quotes the rule it breaks in Codex's terms.
const (
	lookupChainNudge = "[lym batching] Your last %d exec calls each ran one lookup and nothing else. The rule: list every question, then run every grep and read for all of them in one exec call; wait for a result only to choose the next call, then run every call it unlocks and every call you know in one exec call."
	readSliceNudge   = "[lym batching] You printed a line range of %s, %s. The rule: read a file whole, or every span you need from it, in one exec call, and never grep for a line and then print a range around it."
	editChainNudge   = "[lym batching] Your last %d exec calls each held only apply_patch edits. The rule: decide every edit before you make any, then make all of them in one exec call."
)

// nudgeLines are the nudge lines by breach.
var nudgeLines = batchingnudge.Lines{LookupChain: lookupChainNudge, ReadSlice: readSliceNudge, EditChain: editChainNudge}

// batchingNudgeCount is the nudges one thread of a run got.
type batchingNudgeCount struct {
	Nudges int `json:"nudges"`
	// Nudged is the call id of the exec cell the latest nudge answered.
	Nudged string `json:"nudged_cell"`
}

// batchingNudgeState is a run's nudge state file.
// It holds the run's settings, copied from codex.yaml, and each thread's nudge count.
type batchingNudgeState struct {
	Settings BatchingNudgeConfig `json:"settings"`
	// Threads holds each thread's count, keyed by the rollout path its hook payloads carry as transcript_path:
	// a Codex payload carries no agent id, and a child's carries its parent's session id.
	Threads map[string]batchingNudgeCount `json:"threads,omitempty"`
}

// NudgeSettings returns the settings the run started with.
func (s batchingNudgeState) NudgeSettings() BatchingNudgeConfig {
	return s.Settings
}

// NudgeCount returns the nudge count of the thread whose rollout is rolloutPath.
func (s batchingNudgeState) NudgeCount(rolloutPath string) batchingnudge.Count {
	return batchingnudge.Count(s.Threads[rolloutPath])
}

// WithNudgeCount returns s with the nudge count of the thread whose rollout is rolloutPath set to count.
// The map of s itself is left unchanged.
func (s batchingNudgeState) WithNudgeCount(rolloutPath string, count batchingnudge.Count) batchingNudgeState {
	threads := maps.Clone(s.Threads)
	if threads == nil {
		threads = map[string]batchingNudgeCount{}
	}
	threads[rolloutPath] = batchingNudgeCount(count)
	s.Threads = threads
	return s
}

// seedBatchingNudgeState seeds the state file of the run in runDir with settings and returns the file's path.
// It is called before the run's session starts.
func seedBatchingNudgeState(runDir string, settings BatchingNudgeConfig) (string, error) {
	statePath := filepath.Join(shuttleengine.HookDir(runDir), batchingNudgeStateFileName)
	return statePath, writeBatchingNudgeState(statePath, settings)
}

// writeBatchingNudgeState seeds the state file at statePath with settings and no nudges.
func writeBatchingNudgeState(statePath string, settings BatchingNudgeConfig) error {
	return state.WriteJSON(statePath, batchingnudge.LockPath(statePath), batchingNudgeState{Settings: settings})
}

// batchingHookInput is the part of Codex's PostToolUse input the judgment reads.
type batchingHookInput struct {
	TranscriptPath string `json:"transcript_path"`
	ToolName       string `json:"tool_name"`
	ToolUseID      string `json:"tool_use_id"`
	ToolInput      struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

// nestedCall is one tool call an exec cell ran: a shell command or an apply_patch.
type nestedCall struct {
	id string
	// patch reports an apply_patch call; a shell call has a command instead.
	patch   bool
	command string
	// recorded reports whether the call's item is in the rollout; a call known only from its hook payload is not.
	recorded bool
	// cwd is the directory the shell call ran in, from its item; empty when unknown.
	cwd string
	// reads are the paths the shell call's item marks as read in its parsed_cmd, as the command wrote them.
	reads []string
}

// lookup reports whether the call is a shell call whose command is a read-only lookup.
func (call nestedCall) lookup() bool {
	return !call.patch && bashlookup.IsReadOnlyLookup(call.command)
}

// topCall is one top-level call item of a rollout, one model call.
// An exec cell holds the nested calls whose items fall between its call and its output.
// Any other call holds none.
type topCall struct {
	callID string
	at     time.Time
	exec   bool
	nested []nestedCall
}

// Rollout names the judgment reads.
const (
	rolloutCustomToolCall       = "custom_tool_call"
	rolloutCustomToolCallOutput = "custom_tool_call_output"
	rolloutFunctionCall         = "function_call"
	rolloutFunctionCallOutput   = "function_call_output"
	rolloutItemCompleted        = "item_completed"
	itemCommandExecution        = "CommandExecution"
	itemFileChange              = "FileChange"
	parsedCommandRead           = "read"
	execCellToolName            = "exec"
)

// rolloutCalls lists the top-level call items of a rollout tail in rollout order.
// An exec custom_tool_call opens a cell, and its output closes it.
// A CommandExecution or FileChange item joins the latest cell open when it completes.
// One outside every open cell is skipped.
// Every other custom_tool_call and every function_call is a top-level call holding no nested call.
// Other items, and lines that do not parse, are skipped.
func rolloutCalls(tail []byte) []topCall {
	var calls []topCall
	// open maps the call id of each exec cell whose output is not written to its index in calls.
	open := map[string]int{}
	for _, line := range bytes.Split(tail, []byte("\n")) {
		var record struct {
			Timestamp string `json:"timestamp"`
			Type      string `json:"type"`
			Payload   struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Name   string `json:"name"`
				Item   *struct {
					Type      string   `json:"type"`
					ID        string   `json:"id"`
					Command   []string `json:"command"`
					Cwd       string   `json:"cwd"`
					ParsedCmd []struct {
						Type string `json:"type"`
						Path string `json:"path"`
					} `json:"parsed_cmd"`
				} `json:"item"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		payload := record.Payload
		switch {
		case record.Type == rolloutResponseItem && (payload.Type == rolloutCustomToolCall || payload.Type == rolloutFunctionCall):
			call := topCall{callID: payload.CallID, exec: payload.Type == rolloutCustomToolCall && payload.Name == execCellToolName}
			call.at, _ = time.Parse(time.RFC3339Nano, record.Timestamp)
			if call.exec {
				open[call.callID] = len(calls)
			}
			calls = append(calls, call)
		case record.Type == rolloutResponseItem && (payload.Type == rolloutCustomToolCallOutput || payload.Type == rolloutFunctionCallOutput):
			delete(open, payload.CallID)
		case record.Type == rolloutEventMessage && payload.Type == rolloutItemCompleted && payload.Item != nil && len(open) > 0:
			item := payload.Item
			nested := nestedCall{id: item.ID, recorded: true}
			switch item.Type {
			case itemCommandExecution:
				nested.command = shellCommandOf(item.Command)
				nested.cwd = localPath(item.Cwd)
				for _, parsed := range item.ParsedCmd {
					if parsed.Type == parsedCommandRead && parsed.Path != "" {
						nested.reads = append(nested.reads, parsed.Path)
					}
				}
			case itemFileChange:
				nested.patch = true
			default:
				continue
			}
			cell := slices.Max(slices.Collect(maps.Values(open)))
			calls[cell].nested = append(calls[cell].nested, nested)
		}
	}
	return calls
}

// shellCommandOf returns the command line a CommandExecution's argv runs:
// the script of a `<shell> -c` or `<shell> -lc` argv, and the argv joined by spaces otherwise.
func shellCommandOf(argv []string) string {
	if n := len(argv); n >= 2 && (argv[n-2] == "-c" || argv[n-2] == "-lc") {
		return argv[n-1]
	}
	return strings.Join(argv, " ")
}

// localPath returns the local path a CommandExecution's cwd names, a file:// URL or a plain path.
// On Windows a file URL's drive path, such as /C:/x, loses its leading slash so the result keeps its volume.
func localPath(cwd string) string {
	if parsed, err := url.Parse(cwd); err == nil && parsed.Scheme == "file" {
		path := parsed.Path
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' && path[1]|0x20 >= 'a' && path[1]|0x20 <= 'z' {
			path = path[1:]
		}
		return filepath.FromSlash(path)
	}
	return cwd
}

// resolvePath returns path as an absolute, cleaned path, resolved against cwd when it is relative.
// It returns "" for a relative path with no cwd to resolve it against.
func resolvePath(cwd, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if cwd == "" {
		return ""
	}
	return filepath.Join(cwd, path)
}

// latestExecCell returns the index of the last exec cell of calls, or -1 when calls hold none.
func latestExecCell(calls []topCall) int {
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].exec {
			return i
		}
	}
	return -1
}

// withCall returns nested with call added, unless an item of the same id is already there.
// A recorded item carries the call's cwd and reads, which the hook payload lacks.
func withCall(nested []nestedCall, call nestedCall) []nestedCall {
	if slices.ContainsFunc(nested, func(n nestedCall) bool { return n.id == call.id }) {
		return nested
	}
	return append(slices.Clone(nested), call)
}

// holdsItem reports whether a cell of calls holds the item id.
func holdsItem(calls []topCall, id string) bool {
	return slices.ContainsFunc(calls, func(call topCall) bool {
		return slices.ContainsFunc(call.nested, func(n nestedCall) bool { return n.id == id })
	})
}

// kindOf classes call by its nested calls; the edits are its apply_patch calls.
// A call that is no exec cell makes no chain.
func kindOf(call topCall) batchingnudge.Kind {
	if !call.exec || len(call.nested) == 0 {
		return batchingnudge.KindOther
	}
	if len(call.nested) == 1 && call.nested[0].lookup() {
		return batchingnudge.KindLookup
	}
	for _, nested := range call.nested {
		if !nested.patch {
			return batchingnudge.KindOther
		}
	}
	return batchingnudge.KindEdits
}

// BatchingNudge judges the nested tool call a Codex PostToolUse input describes.
// It returns the hook output that adds one nudge line to the calling thread's context, or nil when no nudge is due.
// One top-level call counts as one message, and the breaches are a run of single-lookup cells,
// a line-range read of a short file or of one an earlier cell read and unchanged since,
// and a run of apply_patch-only cells.
// Each thread's count and cap, kept in the state file at statePath, are keyed by the payload's transcript_path.
// A payload whose tool is neither Bash nor apply_patch gets no nudge.
// Nor does a Bash call that is no read-only lookup.
// A run with no state file, a thread below the context threshold and a thread past its nudge cap get none either.
// A cell is nudged at most once, even when its nested calls are judged concurrently.
// A line-range read can block for a bounded time until the rollout records it,
// and one still unrecorded then gets no read-slice nudge.
// A rollout that cannot be read gets no nudge and no error, since its format is a Codex internal.
func (c *Codex) BatchingNudge(statePath string, payload []byte) ([]byte, error) {
	var input batchingHookInput
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil, fmt.Errorf("codexengine: parse the batching hook input: %w", err)
	}
	if input.TranscriptPath == "" || input.ToolUseID == "" {
		return nil, nil
	}
	current := nestedCall{id: input.ToolUseID, patch: input.ToolName == toolNameApplyPatch, command: input.ToolInput.Command}
	if !current.patch && (input.ToolName != toolMatcherBash || !current.lookup()) {
		return nil, nil
	}
	sliceFile, sliced := "", false
	if !current.patch {
		sliceFile, sliced = bashlookup.LineRangeFile(current.command)
	}
	line, err := batchingnudge.Call[batchingNudgeState]{
		StatePath: statePath,
		Chain:     input.TranscriptPath,
		Await: func(settings BatchingNudgeConfig) ([]byte, bool) {
			return c.awaitRollout(input.TranscriptPath, input.ToolUseID, sliced && settings.ReadSlice, settings.ContextTokens)
		},
		Judge: func(settings BatchingNudgeConfig, tail []byte, lastNudged string) (messageID, line string) {
			calls := rolloutCalls(tail)
			cell := latestExecCell(calls)
			if cell < 0 || calls[cell].callID == lastNudged {
				return "", ""
			}
			calls[cell].nested = withCall(calls[cell].nested, current)
			return calls[cell].callID, judgeBatching(settings, calls, cell, input.ToolUseID, sliceFile, sliced)
		},
	}.Nudge()
	if err != nil {
		return nil, fmt.Errorf("codexengine: %w", err)
	}
	if line == "" {
		return nil, nil
	}
	return batchingHookOutput(line)
}

// awaitRollout returns the tail of the rollout at rolloutPath for the judgment.
// It reports false at once for a rollout that cannot be read.
// It reports false at once too for a thread whose context, as its newest token_count gives it,
// is below contextTokens or unknown.
// With needItem it waits a bounded time until a cell of the tail holds the item toolUseID,
// and returns the latest tail without that item when the bound passes first.
func (c *Codex) awaitRollout(rolloutPath, toolUseID string, needItem bool, contextTokens int) ([]byte, bool) {
	tail, _ := c.rolloutWait.Tail(batchingnudge.Record{
		Path: rolloutPath,
		WorthWaiting: func(tail []byte) bool {
			reading := latestContext(parseRolloutEvents(tail))
			return reading.Known && reading.Tokens >= contextTokens
		},
		HoldsCall: func(tail []byte) bool { return !needItem || holdsItem(rolloutCalls(tail), toolUseID) },
	})
	return tail, tail != nil
}

// judgeBatching returns the nudge line for the first breach the call toolUseID in cell makes, or "" for none.
// sliceFile is the file the call prints a line range of when sliced.
func judgeBatching(settings BatchingNudgeConfig, calls []topCall, cell int, toolUseID, sliceFile string, sliced bool) string {
	message := batchingnudge.Message{Current: cell, KindAt: func(i int) batchingnudge.Kind { return kindOf(calls[i]) }}
	if sliced {
		message.SliceBreach = func() (file, reason string) {
			index := slices.IndexFunc(calls[cell].nested, func(n nestedCall) bool { return n.id == toolUseID })
			return sliceFile, sliceBreach(settings, calls, cell, calls[cell].nested[index], sliceFile)
		}
	}
	return nudgeLines.FirstBreach(settings, message)
}

// sliceBreach returns why the line-range read current of sliceFile, in cell, breaks the rule, or "" when it does not.
// The file is resolved against the read's own cwd, and an earlier read's path against that call's own cwd.
// A read whose item is not in the rollout is no breach, and neither is a file that does not resolve.
func sliceBreach(settings BatchingNudgeConfig, calls []topCall, cell int, current nestedCall, sliceFile string) string {
	if !current.recorded {
		return ""
	}
	path := resolvePath(current.cwd, sliceFile)
	if path == "" {
		return ""
	}
	lines, err := shuttleengine.CountLinesUpTo(path, settings.SliceLines)
	facts := batchingnudge.SliceFacts{LinesKnown: err == nil, Lines: lines}
	// A short file is a breach whatever its history, so only a long one is statted and looked up in earlier cells.
	if facts.LinesKnown && facts.Lines >= settings.SliceLines {
		if info, err := os.Stat(path); err == nil {
			facts.Statted, facts.ModTime = true, info.ModTime()
		}
	}
	if facts.Statted {
	scan:
		for i := cell - 1; i >= 0; i-- {
			for _, nested := range calls[i].nested {
				if slices.ContainsFunc(nested.reads, func(read string) bool { return resolvePath(nested.cwd, read) == path }) {
					facts.LastReadAt = calls[i].at
					break scan
				}
			}
		}
	}
	return settings.SliceReason(facts)
}

// batchingHookOutput renders the PostToolUse output that hands line to the model as additional context.
// The line is also the system message the operator sees.
// Codex never reads the output as a failed call, as it would a block.
func batchingHookOutput(line string) ([]byte, error) {
	type specificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	}
	data, err := json.Marshal(struct {
		SystemMessage      string         `json:"systemMessage"`
		HookSpecificOutput specificOutput `json:"hookSpecificOutput"`
	}{SystemMessage: line, HookSpecificOutput: specificOutput{HookEventName: hookEventPostToolUse, AdditionalContext: line}})
	if err != nil {
		return nil, fmt.Errorf("codexengine: marshal the batching hook output: %w", err)
	}
	return data, nil
}
