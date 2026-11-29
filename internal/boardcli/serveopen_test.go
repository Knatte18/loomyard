// serveopen_test.go tests the refusals of `lym board open` and `lym board serve`.
// The verbs run through the command tree in process.
// Each refusal comes before any process starts, so the test runs in tier0.

package boardcli_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServeOpenRefusals runs both verbs under --board-path and checks that each refusal names its way forward.
// A run agent's strand name is judged before --board-path, so an agent hears about the operator's tools.
// It is not parallel, since it sets the strand name variable.
func TestServeOpenRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")

	tests := []struct {
		name   string
		verb   string
		strand string
		want   string
	}{
		{"OpenOutsideAWorktree", "open", "", "from a worktree of the hub"},
		{"ServeOutsideAWorktree", "serve", "", "from a worktree of the hub"},
		{"OpenInARunAgentSession", "open", "ly:some-task:webster", "operator's tool"},
		{"ServeInARunAgentSession", "serve", "ly:some-task:webster", "operator's tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			code, stdout := runCLI(t, tt.verb, "--board-path", t.TempDir())
			if code == 0 {
				t.Fatalf("lym board %s exited 0; want a refusal", tt.verb)
			}
			for _, want := range []string{tt.want, "way forward"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("lym board %s refused with %s; want it to contain %q", tt.verb, stdout, want)
				}
			}
		})
	}
}
