// parkwait_test.go covers the pause schedule of the wait for a run's driver to park.

package loomcore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParkPause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const ceiling = 8 * time.Second
	tests := []struct {
		name              string
		pause, left       time.Duration
		wantNow, wantNext time.Duration
	}{
		{"TheFirstPauseDoubles", time.Second, 10 * time.Second, time.Second, 2 * time.Second},
		{"ALaterPauseDoubles", 2 * time.Second, 9 * time.Second, 2 * time.Second, 4 * time.Second},
		{"APauseIsCutToWhatIsLeftOfTheCap", 4 * time.Second, 3 * time.Second, 3 * time.Second, ceiling},
		{"TheNextPauseStopsAtTheCeiling", ceiling, 20 * time.Second, ceiling, ceiling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			now, next := loomcore.ParkPause(tt.pause, tt.left, ceiling)
			if now != tt.wantNow || next != tt.wantNext {
				t.Errorf("ParkPause(%v, %v, %v) = %v, %v; want %v, %v", tt.pause, tt.left, ceiling, now, next, tt.wantNow, tt.wantNext)
			}
		})
	}
}
