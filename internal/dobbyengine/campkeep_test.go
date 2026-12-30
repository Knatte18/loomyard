// campkeep_test.go pins when a dobby's ticks look at the hub's tent camp.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTicksKeepTheTentCampWithABackoffAndNoSecondLook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h := newPassHarness(t)
		var looks []int
		tick, lookErr := 0, error(nil)
		release := make(chan struct{})
		h.d.deps.KeepCamp = func(context.Context) error {
			looks = append(looks, tick)
			if tick == 1 {
				<-release
			}
			return lookErr
		}
		ticks := func(n int) {
			for range n {
				tick++
				h.tick(false)
				synctest.Wait()
			}
		}

		// Ticks are ten seconds apart, and no second look starts while the first is in flight.
		ticks(8)
		close(release)
		synctest.Wait()
		// Tick 9 reads the outcome, and the next look comes a minute later, at tick 15.
		lookErr = errors.New("no yes")
		ticks(7)
		// Ticks 16 and 29 read a failure each, so the waits are two and four minutes.
		ticks(13)
		lookErr = nil
		ticks(25)
		// The look of tick 53 finds the camp up, so the next one comes a minute after its outcome.
		ticks(7)

		if want := []int{1, 15, 28, 53, 60}; !slices.Equal(looks, want) {
			t.Errorf("ticks that looked at the camp = %v; want %v", looks, want)
		}
	})
}
