// reinterpret_test.go covers FlagRescaledPacingWeights over hub claude.yaml bytes.

package claudeengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFlagRescaledPacingWeights pins that a file setting claude.pacing.weights is flagged with the step that unsets it,
// and that one setting none is not, both left unchanged.
func TestFlagRescaledPacingWeights(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wayForward = "`lym config claude --layer default --unset pacing.weights`"
	tests := []struct {
		name        string
		input       string
		wantFlagged bool
	}{
		{name: "WeightsSet", input: "pacing:\n  weights:\n    window_room: 2\n", wantFlagged: true},
		{name: "OtherPacingKeyOnly", input: "pacing:\n  horizon: 5h\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rewritten, rewrote, flagged, err := claudeengine.FlagRescaledPacingWeights([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("FlagRescaledPacingWeights(%q): %v", tt.input, err)
			}
			if string(rewritten) != tt.input {
				t.Errorf("FlagRescaledPacingWeights(%q) rewritten = %q; want the input unchanged", tt.input, rewritten)
			}
			if len(rewrote) != 0 {
				t.Errorf("FlagRescaledPacingWeights(%q) rewrote = %v; want none", tt.input, rewrote)
			}
			switch {
			case tt.wantFlagged && (len(flagged) != 1 || !strings.Contains(flagged[0], wayForward)):
				t.Errorf("FlagRescaledPacingWeights(%q) flagged = %v; want one line naming %s", tt.input, flagged, wayForward)
			case !tt.wantFlagged && len(flagged) != 0:
				t.Errorf("FlagRescaledPacingWeights(%q) flagged = %v; want none", tt.input, flagged)
			}
		})
	}
}
