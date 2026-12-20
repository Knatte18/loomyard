// aheadwiring_test.go covers the retry of the plan-ahead mark's write.

package loomcli

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWriteThroughDeferredPush covers the plan-ahead mark's write while a held board lock defers its push:
// it is made again after a wait until the push lands or the attempts run out, and any other result ends it at once.
func TestWriteThroughDeferredPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	deferred := fmt.Errorf("%w: run `lym board sync`, then re-run the verb", boardengine.ErrPushDeferred)
	other := errors.New("board: open the board")
	tests := []struct {
		name string
		// results are the errors the writes return in turn; the last repeats.
		results    []error
		wantWrites int
		wantErr    error
	}{
		{name: "PushLands", results: []error{nil}, wantWrites: 1},
		{name: "DeferredThenLands", results: []error{deferred, deferred, nil}, wantWrites: 3},
		{name: "DeferredEveryAttempt", results: []error{deferred}, wantWrites: 4, wantErr: boardengine.ErrPushDeferred},
		{name: "OtherFailure", results: []error{other}, wantWrites: 1, wantErr: other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			writes := 0
			var waits []time.Duration
			write := func() error {
				writes++
				return tt.results[min(writes, len(tt.results))-1]
			}

			err := writeThroughDeferredPush(write, func(wait time.Duration) { waits = append(waits, wait) })

			if (tt.wantErr == nil) != (err == nil) || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Errorf("writeThroughDeferredPush() error = %v; want %v", err, tt.wantErr)
			}
			if writes != tt.wantWrites {
				t.Errorf("writeThroughDeferredPush() made %d writes; want %d", writes, tt.wantWrites)
			}
			if len(waits) != tt.wantWrites-1 {
				t.Errorf("writeThroughDeferredPush() waited %d times; want %d", len(waits), tt.wantWrites-1)
			}
			for _, wait := range waits {
				if wait != 10*time.Second {
					t.Errorf("writeThroughDeferredPush() waited %v; want 10s", wait)
				}
			}
		})
	}
}
