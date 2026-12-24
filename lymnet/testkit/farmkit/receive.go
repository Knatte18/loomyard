// receive.go reads a frame in a test under a deadline.

package farmkit

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
)

// receiveDeadline bounds one read of a test's connection end.
// Only a failing test reaches it, so it leaves room for a loaded machine.
const receiveDeadline = time.Minute

// Receive returns what conn.Receive returns, and fails the test when no frame arrives within a minute.
// A live peer's heartbeats keep a connection open, so a bare read of a frame the peer never sends blocks forever.
// An error that is no timeout, such as a closed connection, is returned for the test to judge.
// It ends the test on a timeout, so only the test's own goroutine may call it.
func Receive(t testing.TB, conn *farmwire.Conn) (farmwire.Frame, error) {
	t.Helper()
	return receiveWithin(t, conn, receiveDeadline)
}

// receiveWithin returns what conn.Receive returns, and fails the test when no frame arrives within bound.
// It ends the test on a timeout, so only the test's own goroutine may call it.
func receiveWithin(t testing.TB, conn *farmwire.Conn, bound time.Duration) (farmwire.Frame, error) {
	t.Helper()
	expiry := time.AfterFunc(bound, func() { conn.Close() })
	frame, err := conn.Receive()
	if !expiry.Stop() || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Receive() got no frame within %v; the peer never sent the frame the test waits for", bound)
	}
	return frame, err
}
