// freespace.go samples the free space of the RAM root while a run works in it.

package farmserve

import (
	"time"

	"github.com/Knatte18/lymnet/netlog"
)

// lowFreeMB is the free space in MB under which a run's result is not to be trusted.
const lowFreeMB = 256

// watchFreeSpace watches the free space in MB that freeMB gives, and reports whether it fell under lowFreeMB.
// It returns once the free space is under lowFreeMB, or once stop is closed.
func watchFreeSpace(stop <-chan struct{}, freeMB func() (int64, error), after func(time.Duration) <-chan time.Time) bool {
	for {
		free, err := freeMB()
		if err != nil {
			netlog.Debug("farmserve: the free space was not read", "err", err)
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
