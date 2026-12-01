// runwriter.go turns a byte stream into data frames of a connection: a run's, or the caller's Go distribution's.

package farmwire

import "io"

// frameWriter sends what is written to it as data frames of one type and run id.
type frameWriter struct {
	conn      *Conn
	frameType FrameType
	runID     uint32
}

// NewRunWriter returns a writer that sends its bytes over conn as the data of the run runID.
// A write longer than MaxFrameBytes goes out as several frames, in order.
func NewRunWriter(conn *Conn, runID uint32) io.Writer {
	return &frameWriter{conn: conn, frameType: FrameRunData, runID: runID}
}

// NewGoWriter returns a writer that sends its bytes over conn as FrameGoData frames, the stream of a Go distribution.
// A write longer than MaxFrameBytes goes out as several frames, in order.
func NewGoWriter(conn *Conn) io.Writer {
	return &frameWriter{conn: conn, frameType: FrameGoData}
}

// Write implements io.Writer.
func (w *frameWriter) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		body := p[written:min(written+MaxFrameBytes, len(p))]
		if err := w.conn.Send(Frame{Type: w.frameType, RunID: w.runID, Body: body}); err != nil {
			return written, err
		}
		written += len(body)
	}
	return written, nil
}
