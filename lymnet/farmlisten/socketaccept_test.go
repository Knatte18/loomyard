// socketaccept_test.go covers the gate call socket's accept loop over a listener whose accepts fail.

package farmlisten

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// failingListener is a listener whose first accepts fail, and whose later ones take the connections of conns.
type failingListener struct {
	failures int
	conns    chan net.Conn
	closed   chan struct{}
}

// Accept implements net.Listener.
func (l *failingListener) Accept() (net.Conn, error) {
	if l.failures > 0 {
		l.failures--
		return nil, errors.New("accept4: too many open files")
	}
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close implements net.Listener.
func (l *failingListener) Close() error {
	close(l.closed)
	return nil
}

// Addr implements net.Listener.
func (l *failingListener) Addr() net.Addr { return &net.UnixAddr{Net: "unix"} }

func TestGateCallsAreServedAfterFailedAccepts(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		listener := &failingListener{failures: 3, conns: make(chan net.Conn), closed: make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			newHub(Options{}, State{}).serveSocket(ctx, listener)
		}()

		call, accepted := net.Pipe()
		defer call.Close()
		start := time.Now()
		select {
		case listener.conns <- accepted:
		case <-time.After(time.Hour):
			t.Fatal("the gate call was not accepted within an hour of three failed accepts")
		}
		if waited := time.Since(start); waited < 3*time.Second {
			t.Errorf("three failed accepts were retried within %v; want a pause of a second or more after each", waited)
		}

		request := farmwire.SocketMessage{
			Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion + 1, LeaseRequest: &farmwire.LeaseRequest{},
		}
		if err := json.NewEncoder(call).Encode(request); err != nil {
			t.Fatalf("send the lease request: %v", err)
		}
		var answer farmwire.SocketMessage
		if err := json.NewDecoder(call).Decode(&answer); err != nil {
			t.Fatalf("read the lease answer: %v", err)
		}
		if answer.LeaseAnswer == nil || !strings.Contains(answer.LeaseAnswer.Refusal, "protocol") {
			t.Errorf("answer = %+v; want the refusal of another protocol version", answer)
		}

		cancel()
		<-ended
	})
}
