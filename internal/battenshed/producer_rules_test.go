// producer_rules_test.go tables how the create and teardown producers classify a step's end.

package battenshed

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProducerVerdicts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	failed := errors.New("failed")

	t.Run("CreateVerdict", func(t *testing.T) {
		t.Parallel()
		precondition := &PreconditionError{Unmet: "dirty", WayForward: "commit"}
		tests := []struct {
			name      string
			err       error
			cancelled bool
			want      producerVerdict
		}{
			{name: "a created pair", want: verdictDone},
			{name: "a create failure", err: failed, want: verdictStuck},
			{name: "a precondition", err: precondition, want: verdictHalt},
			{name: "a wrapped precondition", err: fmt.Errorf("add: %w", precondition), want: verdictHalt},
			{name: "a busy prime lock", err: &PrimeLockBusyError{Reason: "held"}, want: verdictLockBusy},
			{name: "an acquire error", err: &primeLockFailure{err: failed}, want: verdictHardError},
			{name: "a cancel before or during the create", err: failed, cancelled: true, want: verdictCancelled},
			{name: "a cancel after a successful create", cancelled: true, want: verdictCancelled},
		}
		for _, tt := range tests {
			if got := createVerdict(tt.err, tt.cancelled); got != tt.want {
				t.Errorf("%s: createVerdict = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("TeardownVerdict", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			reason string
			err    error
			want   producerVerdict
		}{
			{name: "a step that ended clean, a false level among them", want: verdictDone},
			{name: "a failed shutdown", reason: "session shutdown failed: x", want: verdictStuck},
			{name: "a failed removal", reason: "worktree removal failed: x", want: verdictStuck},
			{name: "a prime lock held past the bound", reason: "prime lock still held", want: verdictStuck},
			{name: "a prime lock acquire error", err: failed, want: verdictHardError},
		}
		for _, tt := range tests {
			if got := teardownVerdict(tt.reason, tt.err); got != tt.want {
				t.Errorf("%s: teardownVerdict = %v; want %v", tt.name, got, tt.want)
			}
		}
	})
}
