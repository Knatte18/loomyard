// freespace.go samples the free space of the RAM root while a run works in it.

package farmserve

import (
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// lowFreeMB is the free space in MB under which a run's result is not to be trusted.
const lowFreeMB = 256

// watchFreeSpace reads freeMB at once and then once a second, and reports whether it fell under lowFreeMB.
// It returns at the first such reading, or once stop is closed.
func watchFreeSpace(stop <-chan struct{}, freeMB func() (int64, error), after func(time.Duration) <-chan time.Time) bool {
	for {
		free, err := freeMB()
		if err != nil {
			logger.Debug("farmserve: the free space was not read", "err", err)
		} else if free < lowFreeMB {
			return true
		}
		select {
		case <-stop:
			return false
		case <-after(time.Second):
		}
	}
}
