// pushowed_test.go pins that IsPushOwed feeds the core's owed-push rule from the errors a push returns.

package fabricengine_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// failedWithClass returns a push failure recorded with class.
func failedWithClass(class fabriclayout.PushFailureClass, cause error) error {
	return &fabricengine.PushFailedError{Record: fabriclayout.FailedPush{Class: class}, Err: cause}
}

func TestIsPushOwed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"PushLockBusy", fmt.Errorf("lock held: %w", fabricengine.ErrPushLockBusy), true},
		{"BareTeardownRefusal", fmt.Errorf("pair is being removed: %w", fabricengine.ErrPairPushRunning), false},
		{"HandedOver", fmt.Errorf("pushing: %w", fabricengine.ErrHandedOver), false},
		{"TakeoverPassOwed", fmt.Errorf("pushing: %w", fabricengine.ErrTakeoverPassOwed), true},
		{"TakeoversError", &fabricengine.TakeoversError{Takeovers: []*fabricengine.TakeoverError{{Slug: "run"}}}, false},
		{"Nil", nil, false},
		{"OwedFailuresJoined", errors.Join(
			failedWithClass(fabriclayout.PushFailureTransport, errors.New("code")),
			failedWithClass(fabriclayout.PushFailureDeferred, errors.New("records")),
		), true},
		{"OwedJoinedWithRejection", errors.Join(
			failedWithClass(fabriclayout.PushFailureTransport, errors.New("code")),
			failedWithClass(fabriclayout.PushFailureNotFastForward, gitrepo.ErrPushRejected),
		), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabricengine.IsPushOwed(tt.err); got != tt.want {
				t.Errorf("IsPushOwed(%v) = %v; want %v", tt.err, got, tt.want)
			}
		})
	}
}
