// autonomytoggle_test.go pins the levels the autonomy toggle steps through and the words its state line prints.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyToggle_StepsOffOnFullAndPrintsEachLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		level    dobbyengine.AutonomyLevel
		wantNext dobbyengine.AutonomyLevel
		wantWord string
	}{
		{"Off", dobbyengine.AutonomyOff, dobbyengine.AutonomyHalts, "autonomy-off"},
		{"Halts", dobbyengine.AutonomyHalts, dobbyengine.AutonomyFull, "autonomy-halts"},
		{"Full", dobbyengine.AutonomyFull, dobbyengine.AutonomyOff, "autonomy-full"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := nextAutonomy(tt.level); got != tt.wantNext {
				t.Errorf("nextAutonomy(%q) = %q; want %q", tt.level, got, tt.wantNext)
			}
			if got := autonomyToggleWord(tt.level); got != tt.wantWord {
				t.Errorf("autonomyToggleWord(%q) = %q; want %q", tt.level, got, tt.wantWord)
			}
		})
	}
}
