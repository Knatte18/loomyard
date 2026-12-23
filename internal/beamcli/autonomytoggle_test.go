// autonomytoggle_test.go pins the level a click on the auto toggle of reed's bar sets.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyLevelsByName_HoldTheTwoLevelsAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		level     string
		wantLevel dobbyengine.AutonomyLevel
		wantKnown bool
	}{
		{"Halts", "halts", dobbyengine.AutonomyHalts, true},
		{"Full", "full", dobbyengine.AutonomyFull, true},
		{"RetiredOffIsNoLevel", "off", "", false},
		{"AStateWordIsNoLevel", "autonomy-full", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, known := autonomyLevelsByName[tt.level]; got != tt.wantLevel || known != tt.wantKnown {
				t.Errorf("autonomyLevelsByName[%q] = %q, %v; want %q, %v", tt.level, got, known, tt.wantLevel, tt.wantKnown)
			}
		})
	}
}
