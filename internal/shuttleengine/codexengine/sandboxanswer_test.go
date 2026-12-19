// sandboxanswer_test.go pins which answer about Codex's sandbox each way a probe can end gives.

package codexengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSandboxProbeAnswer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const refusal = "bwrap: setting up uid map: Permission denied"
	tests := []struct {
		name      string
		exit      sandboxExit
		want      sandboxAnswer
		wantCause string
	}{
		{"ExitZero", sandboxExit{output: "noise"}, sandboxStarted, ""},
		{"NonZeroExitWithOutput", sandboxExit{failed: true, exitError: true, exitCode: 1, output: " " + refusal + "\n"}, sandboxCannotStart, refusal},
		{"NonZeroExitWithoutOutput", sandboxExit{failed: true, exitError: true, exitCode: 1, output: "\n"}, sandboxCannotStart, ""},
		{"ContextEnded", sandboxExit{failed: true, contextEnded: true, exitError: true, exitCode: 1, output: refusal}, sandboxDidNotRun, ""},
		{"NoExitError", sandboxExit{failed: true}, sandboxDidNotRun, ""},
		{"NegativeExitCode", sandboxExit{failed: true, exitError: true, exitCode: -1}, sandboxDidNotRun, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, cause := sandboxProbeAnswer(tt.exit); got != tt.want || cause != tt.wantCause {
				t.Errorf("sandboxProbeAnswer(%+v) = %d, %q; want %d, %q", tt.exit, got, cause, tt.want, tt.wantCause)
			}
		})
	}
}
