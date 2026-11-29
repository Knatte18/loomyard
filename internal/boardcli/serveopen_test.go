// serveopen_test.go covers the callers `lym board open` and `lym board serve` refuse before starting anything.

package boardcli_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Not parallel: each row sets the strand name in the process environment.
func TestServeOpenRefusals(t *testing.T) {
	tiergate.Require(t, 0)

	const (
		runAgent  = "the board viewer and its server are the operator's tools"
		boardPath = "run it from a worktree of the hub, without --board-path"
	)
	tests := []struct {
		name   string
		strand string
		want   string
	}{
		{"Operator", "", boardPath},
		{"Orch", "ly:orch", boardPath},
		{"RunAgent", "ly:some-task:webster", runAgent},
	}
	for _, verb := range []string{"open", "serve"} {
		for _, tt := range tests {
			t.Run(verb+"_"+tt.name, func(t *testing.T) {
				t.Setenv(agentname.StrandNameEnv, tt.strand)

				code, stdout := runCLI(t, verb, "--board-path", t.TempDir())

				if code != 1 || !strings.Contains(stdout, tt.want) {
					t.Errorf("board %s = %d, %s; want 1 naming %q", verb, code, stdout, tt.want)
				}
			})
		}
	}
}
