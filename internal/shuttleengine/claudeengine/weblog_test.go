// weblog_test.go pins the lookup WebLookup parses from a web hook input.

package claudeengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWebLookup pins the lookup a PreToolUse hook input parses into:
// a search's query, a fetch's URL, and the whole tool input when the field is missing.
// It also pins `null` for a call with no tool input, and nothing for another tool.
func TestWebLookup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		payload string
		want    shuttleengine.WebLookup
		wantWeb bool
		wantErr bool
	}{
		{
			name:    "ASearchLogsItsQuery",
			payload: `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"WebSearch","tool_input":{"query":"landlock abi","allowed_domains":["kernel.org"]}}`,
			want:    shuttleengine.WebLookup{Target: "landlock abi", SessionID: "s1"},
			wantWeb: true,
		},
		{
			name:    "AFetchLogsItsURL",
			payload: `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.org/a","prompt":"summarize"}}`,
			want:    shuttleengine.WebLookup{Fetch: true, Target: "https://example.org/a", SessionID: "s1"},
			wantWeb: true,
		},
		{
			name:    "AFetchWithNoURLLogsItsWholeInput",
			payload: `{"session_id":"s2","tool_name":"WebFetch","tool_input":{ "uri": "https://example.org/b" }}`,
			want:    shuttleengine.WebLookup{Fetch: true, Target: `{"uri":"https://example.org/b"}`, SessionID: "s2"},
			wantWeb: true,
		},
		{
			name:    "ASearchWithNoToolInputLogsNull",
			payload: `{"session_id":"s3","tool_name":"WebSearch"}`,
			want:    shuttleengine.WebLookup{Target: "null", SessionID: "s3"},
			wantWeb: true,
		},
		{name: "AnotherToolLogsNothing", payload: `{"session_id":"s1","tool_name":"Bash","tool_input":{"command":"curl https://example.org"}}`},
		{name: "AnInputThatIsNotJSONIsAnError", payload: `{not json`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, web, err := New().WebLookup([]byte(tt.payload))
			if (err != nil) != tt.wantErr {
				t.Fatalf("WebLookup() error = %v; want an error %t", err, tt.wantErr)
			}
			if got != tt.want || web != tt.wantWeb {
				t.Errorf("WebLookup() = %+v, %t; want %+v, %t", got, web, tt.want, tt.wantWeb)
			}
		})
	}
}
