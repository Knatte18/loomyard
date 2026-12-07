// autonomytoggle_test.go pins the levels the autonomy toggle steps through.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAutonomyToggle_StepsOffHaltsFullAndBackToOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		level    dobbyengine.AutonomyLevel
		wantNext dobbyengine.AutonomyLevel
	}{
		{"Off", dobbyengine.AutonomyOff, dobbyengine.AutonomyHalts},
		{"Halts", dobbyengine.AutonomyHalts, dobbyengine.AutonomyFull},
		{"Full", dobbyengine.AutonomyFull, dobbyengine.AutonomyOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := nextAutonomy(tt.level); got != tt.wantNext {
				t.Errorf("nextAutonomy(%q) = %q; want %q", tt.level, got, tt.wantNext)
			}
		})
	}
}
