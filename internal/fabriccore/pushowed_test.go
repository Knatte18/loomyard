// pushowed_test.go tests when a failed push is owed.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIsPushOwed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		lockBusy     bool
		takeoverOwed bool
		classes      []fabriclayout.PushFailureClass
		want         bool
	}{
		{"BusyLockIsOwed", true, false, nil, true},
		{"BusyLockIsOwedWithARejection", true, false, []fabriclayout.PushFailureClass{fabriclayout.PushFailureNotFastForward}, true},
		{"OwedTakeoverPassIsOwed", false, true, nil, true},
		{"EveryOwedClassIsOwed", false, false, []fabriclayout.PushFailureClass{
			fabriclayout.PushFailureTransport, fabriclayout.PushFailureDeferred, fabriclayout.PushFailureTeardownLock,
		}, true},
		{"OneRejectionAmongOwedClassesIsNot", false, false, []fabriclayout.PushFailureClass{
			fabriclayout.PushFailureTransport, fabriclayout.PushFailureNotFastForward,
		}, false},
		{"NoFailureIsNotOwed", false, false, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.IsPushOwed(tt.lockBusy, tt.takeoverOwed, tt.classes); got != tt.want {
				t.Errorf("IsPushOwed(%v, %v, %v) = %v; want %v", tt.lockBusy, tt.takeoverOwed, tt.classes, got, tt.want)
			}
		})
	}
}
