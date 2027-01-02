// clock.go holds the time source of a run: the clock its deadlines and sleeps come from, and the awake reading beside it.

package shuttleengine

import (
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// Clock is a run's time source.
// Now reads the time deadlines are measured against, and Sleep waits for the given duration.
type Clock interface {
	Now() time.Time
	Sleep(d time.Duration)
}

// realClock is the production clock: real wall-clock time, real sleeping.
type realClock struct{}

func (realClock) Now() time.Time        { return time.Now() }
func (realClock) Sleep(d time.Duration) { time.Sleep(d) }

// AwakeClock is a Clock that also reads a monotonic awake time, one that stops while the machine sleeps.
// A run whose clock lacks it detects no sleep.
type AwakeClock interface {
	Clock
	// Awake returns the time elapsed on a clock that does not run during a machine sleep.
	Awake() time.Duration
}

// awakeReading returns the awake reading of realClock, whose origin is taken at first use.
var awakeReading = sync.OnceValue(pauserecord.MonotonicAwake)

// Awake returns the time since the process first read it on the monotonic clock.
// Where the platform stops that clock during suspend, the reading excludes time spent asleep.
func (realClock) Awake() time.Duration { return awakeReading()() }
