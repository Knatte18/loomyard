// heartbeat.go holds a connection's timing: the heartbeat a quiet end sends and the bound on a silent peer.
// It also holds the ceiling of a farm server's wait between dials.

package farmwire

import (
	"fmt"
	"os"
	"time"
)

// RedialBackoffCeiling is the longest a farm server waits after a pass in which none of its caller's addresses answered.
// A listener that starts is so dialled within it by a farm server that dials its address.
const RedialBackoffCeiling = 30 * time.Second

// Timing holds the durations of a connection and the function its waits use.
type Timing struct {
	// Heartbeat is how long an end that sent nothing waits before it sends a heartbeat.
	Heartbeat time.Duration
	// Silence is how long a read may go without a whole frame, or handshake item, before the connection ends.
	Silence time.Duration
	// After waits as time.After does.
	After func(time.Duration) <-chan time.Time
}

// DefaultTiming returns the timing every connection uses outside tests.
// Its silence bound spans many heartbeats,
// so a live peer that memory pressure stalls for tens of seconds keeps its connection.
func DefaultTiming() Timing {
	return Timing{Heartbeat: 5 * time.Second, Silence: time.Minute, After: time.After}
}

// heartbeats sends a heartbeat after every heartbeat period in which no other frame was sent.
// It wakes once per period while the connection lives, spawns nothing and returns when the connection closes.
func (c *Conn) heartbeats() {
	for {
		select {
		case <-c.done:
			return
		case <-c.timing.After(c.timing.Heartbeat):
		}
		if c.sent.Swap(false) {
			continue
		}
		// A failed write has closed the connection, which ends the loop.
		if err := c.write(Frame{Type: FrameHeartbeat}); err != nil {
			return
		}
	}
}

// readWithinSilence runs read and closes the connection when it does not return within the silence bound.
// The error of a read ended so wraps os.ErrDeadlineExceeded.
func (c *Conn) readWithinSilence(read func() error) error {
	finished := make(chan struct{})
	expired := make(chan bool, 1)
	go func() {
		select {
		case <-c.timing.After(c.timing.Silence):
			c.Close()
			expired <- true
		case <-finished:
			expired <- false
		}
	}()
	err := read()
	close(finished)
	if <-expired {
		return fmt.Errorf("farmwire: the peer sent no frame within %s: %w", c.timing.Silence, os.ErrDeadlineExceeded)
	}
	return err
}
