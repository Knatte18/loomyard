// cardgate.go derives each card's gate steps, which a batch prompt renders.
// The batch's attempt runs these steps, never Go itself.
// An attempt that skips them is caught by the plan-level verify.

package runplan

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// CardPointerPath returns c's card file path re-rooted onto planDirDisplay.
// Its pointer bullet and its card gate bullet both spell this path.
func CardPointerPath(c planparser.Card, planDirDisplay string) string {
	return planDirDisplay + "/" + filepath.Base(c.SourcePath)
}

// CardGateCommand returns the gate for card as its ordered steps:
// the hub's `card` gate call over the card's own scope.
// The call also runs the lint steps that the `card` key lists.
// It refuses, with the config's way forward, a hub whose `card` list the config does not hold.
func CardGateCommand(card planparser.Card, gate gateslot.Config) ([]string, error) {
	call, err := gate.AgentGateCall(gateslot.CardGateKey, card.ID())
	if err != nil {
		return nil, err
	}
	return []string{call}, nil
}

// RenderCardGates renders each card in declared order as its pointer bullet with one indented sub-bullet per gate step.
// Each step is its own backticked command, never chained, so an agent runs each as its own Bash call.
func RenderCardGates(cards []planparser.Card, planDirDisplay string, gate gateslot.Config) (string, error) {
	var lines []string
	for _, c := range cards {
		lines = append(lines, fmt.Sprintf("- `%s`:", CardPointerPath(c, planDirDisplay)))
		steps, err := CardGateCommand(c, gate)
		if err != nil {
			return "", err
		}
		for _, step := range steps {
			lines = append(lines, fmt.Sprintf("  - `%s`", step))
		}
	}
	return strings.Join(lines, "\n"), nil
}
