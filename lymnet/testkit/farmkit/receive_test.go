// receive_test.go covers when a bounded read fails its test and when it returns, over an in-memory connection.

package farmkit_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// recordingTB stands in for a *testing.T to observe whether a read fails it.
// Fatalf ends the calling goroutine, as the real one does.
type recordingTB struct {
	testing.TB
	failure string
}

// Helper implements testing.TB.
func (r *recordingTB) Helper() {}

// Fatalf records the message in place of failing the test.
func (r *recordingTB) Fatalf(format string, args ...any) {
	r.failure = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// connectedEnds returns the two ends of a connection whose farm end sends a heartbeat every millisecond.
func connectedEnds(t *testing.T) (farm, caller *farmwire.Conn) {
	t.Helper()
	farmRaw, callerRaw := net.Pipe()
	beating := farmwire.DefaultTiming()
	beating.Heartbeat = time.Millisecond
	farmEnd := make(chan *farmwire.Conn, 1)
	go func() {
		conn, err := farmwire.Handshake(context.Background(), farmRaw, farmwire.RoleFarm, farmkit.Token, rand.Reader, beating)
		if err != nil {
			t.Errorf("Handshake() of the farm error = %v", err)
		}
		farmEnd <- conn
	}()
	caller, err := farmwire.Handshake(
		context.Background(), callerRaw, farmwire.RoleCaller, farmkit.Token, rand.Reader, farmwire.DefaultTiming())
	farm = <-farmEnd
	if err != nil || farm == nil {
		t.Fatalf("Handshake() of the caller error = %v, farm end %v; want both ends connected", err, farm)
	}
	t.Cleanup(func() {
		farm.Close()
		caller.Close()
	})
	return farm, caller
}

func TestReceive(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// act is what the peer does while the test reads.
		act   func(peer *farmwire.Conn)
		bound time.Duration
		// wantFailure is what the test's failure names; empty means the read returns.
		wantFailure string
		wantType    farmwire.FrameType
		wantErr     bool
	}{
		{"APeerThatOnlySendsHeartbeatsFailsTheTest", func(*farmwire.Conn) {}, 50 * time.Millisecond, "no frame within 50ms", 0, false},
		{"AFrameIsReturned", func(peer *farmwire.Conn) { _ = peer.Send(farmwire.Frame{Type: farmwire.FrameHello}) },
			time.Minute, "", farmwire.FrameHello, false},
		{"AClosedConnectionIsReturnedAsAnError", func(peer *farmwire.Conn) { peer.Close() }, time.Minute, "", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farm, caller := connectedEnds(t)
			recorder := &recordingTB{TB: t}
			var frame farmwire.Frame
			var err error
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				frame, err = farmkit.ReceiveWithin(recorder, caller, tt.bound)
			}()

			tt.act(farm)
			// Past every row's bound, so a read that ends at its own bound is judged below.
			select {
			case <-finished:
			case <-time.After(2 * time.Minute):
				t.Fatal("the read outlasted its bound")
			}

			if (recorder.failure != "") != (tt.wantFailure != "") || !strings.Contains(recorder.failure, tt.wantFailure) {
				t.Errorf("Receive() failed the test with %q; want %q", recorder.failure, tt.wantFailure)
			}
			if frame.Type != tt.wantType || (err != nil) != tt.wantErr {
				t.Errorf("Receive() = type %d, %v; want type %d and an error %v", frame.Type, err, tt.wantType, tt.wantErr)
			}
		})
	}
}
