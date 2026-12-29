// creelkeep_test.go pins when a dobby's ticks start the hub's creel daemon.

package dobbyengine

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTicksStartTheCreelDaemonWithABackoffAndACap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newPassHarness(t)
	answers, startErr := true, error(nil)
	var starts []int
	tick := 0
	h.d.deps.CreelAnswers = func() (bool, error) { return answers, nil }
	h.d.deps.StartCreel = func() error {
		starts = append(starts, tick)
		return startErr
	}
	ticks := func(n int) {
		for range n {
			tick++
			h.tick(false)
		}
	}

	// Ticks are ten seconds apart: nothing starts while the daemon answers.
	ticks(2)
	// The waits after the starts of ticks 3, 4, 5, 7 and 11 are 5, 10, 20, 40 and 60 seconds.
	answers = false
	ticks(4)
	// The starts of ticks 7 and 11 fail, and they count towards the cap of five.
	startErr = errors.New("no binary")
	ticks(14)
	// Tick 21 finds the daemon answering, which clears the count and the backoff.
	answers, startErr = true, nil
	ticks(1)
	answers = false
	ticks(2)

	if want := []int{3, 4, 5, 7, 11, 22, 23}; !slices.Equal(starts, want) {
		t.Errorf("ticks that started the daemon = %v; want %v", starts, want)
	}
}
