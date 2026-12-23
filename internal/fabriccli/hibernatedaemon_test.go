// hibernatedaemon_test.go pins which hibernate request phases the anchor verb counts as ended.

package fabriccli_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHibernateEndedPhases_AreTheEnginesTerminalPhases(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	terminal := hibernateengine.TerminalPhases()
	ended := fabriccli.HibernateEndedPhasesForTest()

	for _, phase := range terminal {
		if !slices.Contains(ended, string(phase)) {
			t.Errorf("ended phases = %v; want the engine's terminal phase %q in them", ended, phase)
		}
	}
	for _, name := range ended {
		if !slices.Contains(terminal, hibernateengine.Phase(name)) {
			t.Errorf("ended phase %q is not a terminal phase of the engine %v", name, terminal)
		}
	}
}
