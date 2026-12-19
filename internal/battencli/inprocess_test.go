// inprocess_test.go pins what a pass run in process returns and writes when its body returns or panics.

package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gopanic"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
