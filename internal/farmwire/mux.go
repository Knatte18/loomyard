// mux.go hands the frames of one held connection to the runs they belong to.

package farmwire

import "sync"

// Mux multiplexes runs over one connection.
// Register is safe to call while Serve runs.
type Mux struct {
	conn *Conn

	mu   sync.Mutex
	runs map[uint32]func(Frame)
}

// NewMux returns a Mux that reads conn.
func NewMux(conn *Conn) *Mux {
	return &Mux{conn: conn, runs: map[uint32]func(Frame){}}
}

// Register makes deliver the receiver of the run frames that carry runID.
func (m *Mux) Register(runID uint32, deliver func(Frame)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[runID] = deliver
}

// Serve reads frames until the connection fails, and returns that failure.
// A run's data and end frames go to the receiver registered for their run id.
// Every other frame goes to control, a run frame of an unregistered run id included.
// Both are called from Serve's goroutine, in the order the frames arrived.
func (m *Mux) Serve(control func(Frame)) error {
	for {
		frame, err := m.conn.Receive()
		if err != nil {
			return err
		}
		deliver := control
		if frame.Type == FrameRunData || frame.Type == FrameRunEnd {
			m.mu.Lock()
			if registered := m.runs[frame.RunID]; registered != nil {
				deliver = registered
			}
			m.mu.Unlock()
		}
		deliver(frame)
	}
}
