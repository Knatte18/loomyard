// autonomytoggle_test.go pins the level a click on each of reed's autonomy buttons sets.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyButtonLevels_SetTheClickedButtonsLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		button    string
		wantLevel dobbyengine.AutonomyLevel
		wantKnown bool
	}{
		{"Off", "autonomy-off", dobbyengine.AutonomyOff, true},
		{"Halts", "autonomy-halts", dobbyengine.AutonomyHalts, true},
		{"Full", "autonomy-full", dobbyengine.AutonomyFull, true},
		{"BareLevelIsNoButton", "halts", "", false},
		{"RetiredToggleIsNoButton", "autonomy", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, known := autonomyButtonLevels[tt.button]; got != tt.wantLevel || known != tt.wantKnown {
				t.Errorf("autonomyButtonLevels[%q] = %q, %v; want %q, %v", tt.button, got, known, tt.wantLevel, tt.wantKnown)
			}
		})
	}
}
