// serveopen_test.go checks the refusals lym board open and serve make before they start anything.

package boardcli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServeOpenRefusals sets the caller's strand name, process-global state, so it is not parallel.
func TestServeOpenRefusals(t *testing.T) {
	tiergate.Require(t, 0)

	const noHub = "needs the hub's board config, which only a run from a worktree of the hub resolves: way forward: run it from a worktree of the hub, without --board-path"
	const runAgent = "ly:some-task:webster"
	const orch = "ly:some-task:orch"
	tests := []struct {
		name, strand, verb, want string
	}{
		{"OpenOutsideAHub", "", "open", "lym board open " + noHub},
		{"ServeOutsideAHub", "", "serve", "lym board serve " + noHub},
		// An orch is no run agent, so only the missing hub stops it.
		{"OpenFromAnOrch", orch, "open", "lym board open " + noHub},
		{"OpenFromARunAgent", runAgent, "open", "the run session " + runAgent + " cannot run lym board open: the board viewer and its server are the operator's tools"},
		{"ServeFromARunAgent", runAgent, "serve", "the run session " + runAgent + " cannot run lym board serve: the board viewer and its server are the operator's tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.strand)

			code, stdout := runCLI(t, tt.verb, "--board-path", t.TempDir())

			var envelope struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
				t.Fatalf("decode %q: %v", stdout, err)
			}
			if code != 1 || envelope.OK || !strings.HasPrefix(envelope.Error, tt.want) {
				t.Errorf("board %s = %d %q; want 1 and %q", tt.verb, code, envelope.Error, tt.want)
			}
		})
	}
}
