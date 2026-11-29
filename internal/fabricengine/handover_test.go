// handover_test.go covers how a hand-over words the error of its failed action.

package fabricengine

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHandOverError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cause := errors.New("git said no")
	lostLease := fmt.Errorf("push: %w", gitrepo.ErrLeaseRejected)
	leaseWording := fabriccore.HandOverOutcome{Stop: "stop", WayForward: "way", LostLeaseOnly: true}
	tests := []struct {
		name      string
		verdict   fabriccore.HandOverOutcome
		actionErr error
		want      string
		wantWraps bool
	}{
		{"ALostLeaseIsReplacedByTheStopAndItsWayForward", leaseWording, lostLease, "stop; way", false},
		{"AnotherErrorUnderALostLeaseWordingStandsAsItIs", leaseWording, cause, "git said no", true},
		{"NoStopLeavesTheActionsError", fabriccore.HandOverOutcome{}, cause, "git said no", true},
		{"AWayForwardFollowsTheError", fabriccore.HandOverOutcome{Stop: "stop", WayForward: "way"}, cause, "stop: git said no; way", true},
		{"APlainStopPrefixesTheError", fabriccore.HandOverOutcome{Stop: "stop"}, cause, "stop: git said no", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := handOverError(tt.verdict, tt.actionErr)
			if got.Error() != tt.want || errors.Is(got, tt.actionErr) != tt.wantWraps {
				t.Errorf("handOverError() = %q, wrapping %v; want %q, wrapping %v", got, errors.Is(got, tt.actionErr), tt.want, tt.wantWraps)
			}
		})
	}
}
