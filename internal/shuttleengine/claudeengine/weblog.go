// weblog.go implements the web hook: the PreToolUse entry that runs on each WebSearch and WebFetch call.
// It also holds WebLookup, which parses that call's hook input for the hub's web log.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.WebLookupParser = (*Claude)(nil)

// The tools whose calls the web hook logs.
const (
	toolWebSearch = "WebSearch"
	toolWebFetch  = "WebFetch"
)

// webLookupMatcher is the PreToolUse matcher of the web hook.
// Claude Code reads a matcher of letters and `|` alone as a list of exact tool names.
const webLookupMatcher = toolWebSearch + "|" + toolWebFetch

// webLookupHookCommand returns the PreToolUse command of the web hook:
// the shuttle verb, told this engine's registry name, run from the session's project directory,
// so the verb finds the hub of a session that moved out of it.
// Its output is discarded and it ends in `; true`, so a missing or failing lym never reaches the session.
func webLookupHookCommand() string {
	return `(cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null; lym shuttle ` + shuttleengine.WebHookVerb + ` ` + engineName + `) >/dev/null 2>&1; true`
}

// webLookupHookEntry returns the PreToolUse entry of the web hook.
// It runs in the background, so the call never waits on the log and the hook can never deny it.
func webLookupHookEntry() hookEntry {
	return hookEntry{Matcher: webLookupMatcher, Hooks: []hookCommand{{Type: "command", Command: webLookupHookCommand(), Async: true}}}
}

// webLookupInput is the part of a PreToolUse hook input the web hook reads.
type webLookupInput struct {
	SessionID string          `json:"session_id"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}

// WebLookup parses a PreToolUse hook input into the web search or page fetch it asks for.
// The target is the tool input's `query` for WebSearch and its `url` for WebFetch.
// Claude Code's hooks reference names both fields.
// When that field is missing or empty, the target is the whole tool input as compact JSON,
// or `null` when the call carries no tool input, so the line still shows what the call held.
// A call of any other tool reports false, and a payload that is not JSON is an error.
func (c *Claude) WebLookup(payload []byte) (shuttleengine.WebLookup, bool, error) {
	var input webLookupInput
	if err := json.Unmarshal(payload, &input); err != nil {
		return shuttleengine.WebLookup{}, false, fmt.Errorf("claudeengine: parse the web hook input: %w", err)
	}
	if input.ToolName != toolWebSearch && input.ToolName != toolWebFetch {
		return shuttleengine.WebLookup{}, false, nil
	}
	var fields struct {
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	// A tool input that is not an object leaves both fields empty, and the whole input stands as the target.
	_ = json.Unmarshal(input.ToolInput, &fields)
	lookup := shuttleengine.WebLookup{Fetch: input.ToolName == toolWebFetch, Target: fields.Query, SessionID: input.SessionID}
	if lookup.Fetch {
		lookup.Target = fields.URL
	}
	if lookup.Target == "" {
		lookup.Target = compactJSON(input.ToolInput)
	}
	if lookup.Target == "" {
		lookup.Target = "null"
	}
	return lookup, true, nil
}

// compactJSON returns raw with its insignificant whitespace removed, or raw as it stands when it does not compact.
func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}
