// carry.go stands in for the two peer services that carry a farm connection between a listener and a farm server.

package farmkit

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerservice"
)

// carryRetry is the wait before a farm connection is opened again.
const carryRetry = 20 * time.Millisecond

// FarmEnd is a local end of farm connections: a hub's farm listener, or a farm server.
type FarmEnd = peerservice.FarmEnd

// Carry keeps a farm connection of pairing open between listener and server, as two peer services do.
// It opens another when one ends, and waits for an end that takes none yet.
// The returned stop ends the connection and opens no other; cleanup calls it too.
func Carry(t testing.TB, listener, server FarmEnd, pairing farmwire.Pairing) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			carryOnce(ctx, listener, server, pairing)
			select {
			case <-ctx.Done():
			case <-time.After(carryRetry):
			}
		}
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	t.Cleanup(stop)
	return stop
}

// carryOnce passes the bytes of one farm connection between listener and server until either end or ctx ends it.
// It returns at once when an end takes no connection.
func carryOnce(ctx context.Context, listener, server FarmEnd, pairing farmwire.Pairing) {
	caller, err := listener.ConnectFarm(ctx, pairing)
	if err != nil {
		return
	}
	defer caller.Close()
	farm, err := server.ConnectFarm(ctx, pairing)
	if err != nil {
		return
	}
	defer farm.Close()
	closeBoth := func() {
		_, _ = caller.Close(), farm.Close()
	}
	defer context.AfterFunc(ctx, closeBoth)()
	var copying sync.WaitGroup
	copying.Go(func() {
		defer closeBoth()
		_, _ = io.Copy(caller, farm)
	})
	_, _ = io.Copy(farm, caller)
	closeBoth()
	copying.Wait()
}
