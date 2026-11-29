// serveopen_test.go covers the refusals of `lym board open` and `lym board serve`.
// Each refuses a run agent's session, and a run without the hub's config, before it starts a process.

package boardcli_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServeOpenRefusals runs both verbs through runCLI with --board-path, so no hub is resolved.
// It is not parallel, since it sets the strand name variable.
func TestServeOpenRefusals(t *testing.T) {
	tiergate.Require(t, 0)

	boardPath := t.TempDir()
	tests := []struct {
		name     string
		verb     string
		strand   string
		wantSays string
	}{
		{"OpenWithoutAHubRefuses", "open", "", "a worktree of the hub"},
		{"ServeWithoutAHubRefuses", "serve", "", "a worktree of the hub"},
		{"OpenRefusesARunAgent", "open", "ly:task-a:driver", "the operator's tools"},
		{"ServeRefusesARunAgent", "serve", "ly:task-a:driver", "the operator's tools"},
		// An orch passes the run-agent check and so reaches the hub refusal.
		{"OpenLetsAnOrchProceed", "open", "ly:task-a:orch", "a worktree of the hub"},
		{"ServeLetsAnOrchProceed", "serve", "ly:task-a:orch", "a worktree of the hub"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LYM_STRAND_NAME", tt.strand)
			code, stdout := runCLI(t, tt.verb, "--board-path", boardPath)
			if code == 0 {
				t.Fatalf("lym board %s exited 0; want a refusal: %s", tt.verb, stdout)
			}
			if !strings.Contains(stdout, tt.wantSays) {
				t.Errorf("lym board %s output = %s; want it to contain %q", tt.verb, stdout, tt.wantSays)
			}
		})
	}
}
