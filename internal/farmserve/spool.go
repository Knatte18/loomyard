// spool.go holds a run's tree stream on disk between the connection's reader and the unpack.

package farmserve

import (
	"errors"
	"io"
	"os"
	"sync"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// spoolName is the spool's file under a run's temporary directory.
const spoolName = "tree.tar"

// errSpoolClosed is what a read of a spool closed before its end returns.
var errSpoolClosed = errors.New("farmserve: the run was cancelled before its tree arrived")

// spool is a file that one goroutine appends to while another reads it from the start.
// A read waits at the file's end until more arrives, the spool is finished or it is closed.
// An append never waits for the reader. It is safe for concurrent use by one writer, one reader and Close.
type spool struct {
	mu      sync.Mutex
	changed *sync.Cond
	file    *os.File
	// size is how much was appended and read how much of it was read.
	size, read int64
	complete   bool
	// failure ends every later read and append.
	failure error
}

// newSpool creates the spool file at path.
// A file it cannot create is the failure every read of the spool returns.
func newSpool(path string) *spool {
	s := &spool{}
	s.changed = sync.NewCond(&s.mu)
	s.file, s.failure = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	return s
}

// receive takes a data frame, or the run's or Go distribution's end frame that finishes the spool.
func (s *spool) receive(frame farmwire.Frame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.changed.Broadcast()
	if frame.Type == farmwire.FrameRunEnd || frame.Type == farmwire.FrameToolchainEnd {
		s.complete = true
		return
	}
	if s.failure != nil {
		return
	}
	n, err := s.file.WriteAt(frame.Body, s.size)
	s.size += int64(n)
	s.failure = err
}

// Read implements io.Reader. It returns the failure of an append, and an error once the spool is closed.
func (s *spool) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.failure == nil && !s.complete && s.read == s.size {
		s.changed.Wait()
	}
	if s.failure != nil {
		return 0, s.failure
	}
	if s.read == s.size {
		return 0, io.EOF
	}
	n, err := s.file.ReadAt(p[:min(int64(len(p)), s.size-s.read)], s.read)
	s.read += int64(n)
	return n, err
}

// Close implements io.Closer: it ends a waiting read and closes the file. Later calls do nothing.
func (s *spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.changed.Broadcast()
	if s.failure == nil {
		s.failure = errSpoolClosed
	}
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
