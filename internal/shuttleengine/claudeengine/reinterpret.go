// reinterpret.go carries a hub's claude.yaml across the change of the scales the pick factors score on.

package claudeengine

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// PacingWeightsRescaledReinterpretationID names the rescaling of the pick factors.
// Each now scores about 1 at its own even reference, which changes the balance a set claude.pacing.weights gives.
const PacingWeightsRescaledReinterpretationID = "claude-pacing-weights-rescaled"

// FlagRescaledPacingWeights carries a hub claude.yaml across the rescaling of the pick factors.
// A weight tuned against the points-an-hour scales has no equivalent on the new ones,
// so a file that sets claude.pacing.weights is flagged with a way forward and left unchanged.
// A file that sets none is neither changed nor flagged.
// The worktrees argument is unused, as the check judges the file alone.
func FlagRescaledPacingWeights(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document struct {
		Pacing map[string]yaml.Node `yaml:"pacing"`
	}
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the claude config: %w", err)
	}
	if _, set := document.Pacing["weights"]; !set {
		return existing, nil, nil, nil
	}
	return existing, nil, []string{fmt.Sprintf(
		"sets %s, but each pick factor now scores about 1 at its own even reference instead of in points an hour, "+
			"so the same weights give a different balance; re-tune them, "+
			"or unset them with `lym config claude --layer default --unset %s` from the prime",
		keyName(pacingWeightsKey), pacingWeightsKey)}, nil
}
