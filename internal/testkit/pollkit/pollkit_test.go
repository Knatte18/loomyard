// pollkit_test.go checks how many times Until checks its condition and what it reports.

package pollkit_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUntil(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		timeout   time.Duration
		holdsFrom int
		want      bool
		wantCalls int
	}{
		{"HoldsAtOnce", 0, 1, true, 1},
		{"HoldsOnTheThirdCheck", time.Minute, 3, true, 3},
		{"NeverHoldsWithinNoTime", 0, 0, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			done := func() bool {
				calls++
				return tt.holdsFrom > 0 && calls >= tt.holdsFrom
			}
			if got := pollkit.Until(tt.timeout, time.Millisecond, done); got != tt.want || calls != tt.wantCalls {
				t.Errorf("Until(%s) = %v after %d checks; want %v after %d", tt.timeout, got, calls, tt.want, tt.wantCalls)
			}
		})
	}
}
