// hookweb_test.go pins the hidden hook-web verb over a real hub:
// the web log lines it appends, its silence on success, and the exit code 0 it keeps outside a hub.

package shuttlecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHookWebVerb_LogsEachWebLookupInTheHubsWebLog runs the verb through the shuttle command tree.
// From a hub's prime worktree a search and a fetch each append a line to the hub's web log and print nothing,
// and a call of another tool appends nothing.
// From a directory outside any worktree it exits 0 and reports why on standard error.
func TestHookWebVerb_LogsEachWebLookupInTheHubsWebLog(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	hub := hubforge.NewHub(t, ".")
	run := func(dir, input string) (int, string) {
		cmd := Command()
		cmd.SetIn(strings.NewReader(input))
		var out bytes.Buffer
		code := clihelp.ExecuteIn(cmd, dir, &out, []string{shuttleengine.WebHookVerb, "claude"})
		return code, out.String()
	}

	for _, input := range []string{
		`{"session_id":"s1","tool_name":"WebSearch","tool_input":{"query":"landlock abi"}}`,
		`{"session_id":"s1","tool_name":"WebFetch","tool_input":{"url":"https://example.org/a","prompt":"summarize"}}`,
		`{"session_id":"s1","tool_name":"Bash","tool_input":{"command":"ls"}}`,
	} {
		if code, out := run(hub.PrimeWorktree(), input); code != 0 || out != "" {
			t.Errorf("hook-web on %s = exit %d, output %q; want exit 0 and no output", input, code, out)
		}
	}

	data, err := os.ReadFile(filepath.Join(hub.BoardDir(), filepath.FromSlash(hubevents.WebLogFileRel)))
	if err != nil {
		t.Fatalf("read the web log: %v", err)
	}
	var got []string
	for _, raw := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var line hubevents.Event
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("parse web log line %q: %v", raw, err)
		}
		got = append(got, line.Kind+" "+line.What+" "+line.Session+" "+line.Actor)
	}
	want := []string{"web-search landlock abi s1 operator", "web-fetch https://example.org/a s1 operator"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("web log lines = %q; want %q", got, want)
	}

	if code, out := run(t.TempDir(), `{"tool_name":"WebSearch","tool_input":{"query":"x"}}`); code != 0 || !strings.HasPrefix(out, "shuttle: ") {
		t.Errorf("hook-web outside a hub = exit %d, output %q; want exit 0 and the verb's own report", code, out)
	}
}
