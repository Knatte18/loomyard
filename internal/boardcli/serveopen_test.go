// serveopen_test.go pins the refusals of the serve and open verbs, which come before they start anything.

package boardcli_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Not parallel: it sets the strand name environment variable.
func TestServeOpenRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name   string
		strand string
		want   string
	}{
		{"OutsideAHubWorktree", "", "run it from a worktree of the hub"},
		{"RunAgentSession", "ly:some-task:implementer", "the operator's tools"},
	}
	for _, tt := range tests {
		for _, verb := range []string{"serve", "open"} {
			t.Run(tt.name+"_"+verb, func(t *testing.T) {
				t.Setenv(agentname.StrandNameEnv, tt.strand)
				boardDir := t.TempDir()

				code, stdout := runCLI(t, "--board-path", boardDir, verb)

				if code != 1 || !strings.Contains(stdout, tt.want) || !strings.Contains(stdout, "lym board "+verb) {
					t.Errorf("lym board %s = %d, %s; want exit 1 refusing with %q", verb, code, stdout, tt.want)
				}
				if entries, err := os.ReadDir(boardDir); err != nil || len(entries) != 0 {
					t.Errorf("board dir holds %v, %v; want it left empty", entries, err)
				}
			})
		}
	}
}
