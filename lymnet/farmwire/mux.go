// mux.go hands the frames of one held connection to the runs they belong to.

package farmwire

import "sync"

// RunBufferBytes is how many bytes of one run's incoming output frames are buffered for a reader that lags behind.
const RunBufferBytes = 8 << 20

// ResultsBufferBytes is how many bytes of one run's incoming results chunk frames are buffered for a lagging reader.
// It holds a whole results file of MaxResultsFileBytes, whose chunks carry their data base64-encoded in JSON.
const ResultsBufferBytes = 2 * MaxResultsFileBytes

// Mux multiplexes runs over one connection.
// Register and Unregister are safe to call while Serve runs.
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

// Unregister forgets the receiver of runID, so later run frames that carry it go to Serve's control receiver.
func (m *Mux) Unregister(runID uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runs, runID)
}

// Serve reads frames until the connection fails, and returns that failure.
// A run's data, results chunk and end frames go to the receiver registered for their run id.
// Every other frame goes to control, a run frame of an unregistered run id included.
// Both are called from Serve's goroutine, in the order the frames arrived.
func (m *Mux) Serve(control func(Frame)) error {
	for {
		frame, err := m.conn.Receive()
		if err != nil {
			return err
		}
		deliver := control
		if frame.Type == FrameRunData || frame.Type == FrameResultsChunk || frame.Type == FrameRunEnd {
			m.mu.Lock()
			if registered := m.runs[frame.RunID]; registered != nil {
				deliver = registered
			}
			m.mu.Unlock()
		}
		deliver(frame)
	}
}
