// runwriter.go turns a run's byte stream into data frames of a connection.

package farmwire

import "io"

// runWriter sends what is written to it as the data frames of one run.
type runWriter struct {
	conn  *Conn
	runID uint32
}

// NewRunWriter returns a writer that sends its bytes over conn as the data of the run runID.
// A write longer than MaxFrameBytes goes out as several frames, in order.
func NewRunWriter(conn *Conn, runID uint32) io.Writer {
	return &runWriter{conn: conn, runID: runID}
}

// Write implements io.Writer.
func (w *runWriter) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		body := p[written:min(written+MaxFrameBytes, len(p))]
		if err := w.conn.Send(Frame{Type: FrameRunData, RunID: w.runID, Body: body}); err != nil {
			return written, err
		}
		written += len(body)
	}
	return written, nil
}
