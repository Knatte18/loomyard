// autonomytoggle_test.go pins the level a click on the auto toggle of reed's bar sets.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyLevelNamed_TakesTheTwoLevelsAndTheirFormerNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		level     string
		wantLevel dobbyengine.AutonomyLevel
		wantKnown bool
	}{
		{"Off", "off", dobbyengine.AutonomyOff, true},
		{"On", "on", dobbyengine.AutonomyOn, true},
		{"FormerNameOfOff", "halts", dobbyengine.AutonomyOff, true},
		{"FormerNameOfOn", "full", dobbyengine.AutonomyOn, true},
		{"AStateWordIsNoLevel", "autonomy-on", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, known := autonomyLevelNamed(tt.level); got != tt.wantLevel || known != tt.wantKnown {
				t.Errorf("autonomyLevelNamed(%q) = %q, %v; want %q, %v", tt.level, got, known, tt.wantLevel, tt.wantKnown)
			}
		})
	}
}
