// support_test.go starts listeners on loopback and waits on their state records.

package farmlisten_test

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
)

var farmToken = bytes.Repeat([]byte{1}, 32)

// freeAddress returns a loopback address that nothing listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

// listenerOptions returns the options of a listener on address that tells its farms to dial candidates.
func listenerOptions(address string, paths farmlisten.Paths, candidates ...string) farmlisten.Options {
	return farmlisten.Options{
		Addr: address, Token: farmToken, Paths: paths,
		Candidates: func() []string { return candidates },
		Register:   func() error { return nil },
		Timing:     farmwire.DefaultTiming(),
	}
}

// startListener runs a listener and returns once it is bound.
// The returned stop ends it and waits for it; cleanup calls it too.
func startListener(t *testing.T, opts farmlisten.Options) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := farmlisten.Run(ctx, opts); err != nil {
			t.Errorf("Run() error = %v", err)
		}
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	waitState(t, opts.Paths, func(farmlisten.State) bool { return true })
	return stop
}

// waitState polls the state record until it satisfies holds, and returns it.
func waitState(t *testing.T, paths farmlisten.Paths, holds func(farmlisten.State) bool) farmlisten.State {
	t.Helper()
	deadline := time.After(time.Minute)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		record, found, err := farmlisten.ReadState(paths)
		if err != nil {
			t.Fatalf("ReadState() error = %v", err)
		}
		if found && holds(record) {
			return record
		}
		select {
		case <-deadline:
			t.Fatalf("state never held what the test waits for; last = %+v, found %v", record, found)
		case <-tick.C:
		}
	}
}
