// inprocess_test.go pins what a pass run in process returns and writes when its body returns or panics.

package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gopanic"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldPanic is a panic value whose formatting blocks until release closes, which holds the catcher that logs it.
type heldPanic struct {
	// formatting closes when the value is first formatted.
	formatting chan struct{}
	once       *sync.Once
	release    <-chan struct{}
}

// String implements fmt.Stringer.
func (p heldPanic) String() string {
	p.once.Do(func() { close(p.formatting) })
	<-p.release
	return "held boom"
}

func TestRunPassInProcess_AnExitDoesNotOvertakeAPanicStillBeingLogged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		held := heldPanic{formatting: make(chan struct{}), once: new(sync.Once), release: release}
		returned := make(chan int, 1)
		go func() {
			var out bytes.Buffer
			returned <- runPassInProcess(context.Background(), nil, &out, func(ctx context.Context) int {
				gopanic.Go(ctx, func() { panic(held) })
				<-held.formatting
				return 0
			})
		}()

		synctest.Wait()
		select {
		case code := <-returned:
			t.Errorf("runPassInProcess() = %d while the panic was being logged; want no return yet", code)
			close(release)
			return
		default:
		}
		close(release)
		if code := <-returned; code != dobbyengine.PassExitPanicked {
			t.Errorf("runPassInProcess() = %d; want %d", code, dobbyengine.PassExitPanicked)
		}
	})
}

func TestRunPassInProcess_APanicEndsThePassAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// run is the pass's body; release stays open until the row's assertions are done.
		run      func(ctx context.Context, release <-chan struct{}) int
		wantCode int
		// wantPanic is the panic value the error envelope names, empty for a pass that writes none.
		wantPanic string
	}{
		{
			name: "APanicOfAGoroutineTheBodyStartedReturnsWhileTheBodyStillRuns",
			run: func(ctx context.Context, release <-chan struct{}) int {
				gopanic.Go(ctx, func() { panic("boom in a goroutine") })
				<-release
				return 0
			},
			wantCode:  dobbyengine.PassExitPanicked,
			wantPanic: "boom in a goroutine",
		},
		{
			name:      "APanicOfTheBody",
			run:       func(context.Context, <-chan struct{}) int { panic("boom in the body") },
			wantCode:  dobbyengine.PassExitPanicked,
			wantPanic: "boom in the body",
		},
		{
			name: "ABodyThatReturns",
			run:  func(context.Context, <-chan struct{}) int { return 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			var out bytes.Buffer
			code := runPassInProcess(context.Background(), []string{"run", "task"}, &out, func(ctx context.Context) int {
				return tt.run(ctx, release)
			})
			if code != tt.wantCode {
				t.Errorf("runPassInProcess() = %d; want %d", code, tt.wantCode)
			}
			if tt.wantPanic == "" {
				if out.Len() != 0 {
					t.Errorf("out = %q; want nothing written", out.String())
				}
				return
			}
			var envelope struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("out = %q; want one envelope: %v", out.String(), err)
			}
			if envelope.OK || !strings.Contains(envelope.Error, tt.wantPanic) {
				t.Errorf("envelope = %+v; want an error naming %q", envelope, tt.wantPanic)
			}
		})
	}
}
