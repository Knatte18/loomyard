package loomshed

import (
	"context"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFrictionReflect_Call covers the stub's two answers:
// Done with an empty pointer on a live context, and an error on a cancelled one.
func TestFrictionReflect_Call(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name        string
		ctx         context.Context
		wantOutcome shedengine.Outcome
		wantErr     bool
	}{
		{"LiveContextReportsDone", context.Background(), shedengine.Done, false},
		{"CancelledContextFails", cancelled, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			outcome, pointer, err := NewFrictionReflect("Friction-Reflect").Call(tt.ctx)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Call error = %v; want error %t", err, tt.wantErr)
			}
			if outcome != tt.wantOutcome {
				t.Errorf("Call outcome = %q; want %q", outcome, tt.wantOutcome)
			}
			if !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
				t.Errorf("Call pointer = %+v; want empty", pointer)
			}
		})
	}
}
