// turnendrule_test.go tables the choice for a waiting turn end.

package shuttleengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChooseTurnEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		gated, filesExist, turnEndRecorded, shellsPastBound bool
		want                                                turnEndChoice
	}{
		{false, false, false, false, turnEndKeepWaiting},
		{false, false, false, true, turnEndKeepWaiting},
		{false, false, true, false, turnEndKeepWaiting},
		{false, false, true, true, turnEndHold},
		{false, true, false, false, turnEndCountDone},
		{false, true, false, true, turnEndCountDone},
		{false, true, true, false, turnEndCountDone},
		{false, true, true, true, turnEndCountDone},
		{true, false, false, false, turnEndKeepWaiting},
		{true, false, false, true, turnEndKeepWaiting},
		{true, false, true, false, turnEndKeepWaiting},
		{true, false, true, true, turnEndKeepWaiting},
		{true, true, false, false, turnEndKeepWaiting},
		{true, true, false, true, turnEndCountDone},
		{true, true, true, false, turnEndKeepWaiting},
		{true, true, true, true, turnEndCountDone},
	}
	for _, tt := range tests {
		facts := turnEndFacts{
			gated: tt.gated, filesExist: tt.filesExist,
			turnEndRecorded: tt.turnEndRecorded, shellsPastBound: tt.shellsPastBound,
		}
		if got := chooseTurnEnd(facts); got != tt.want {
			t.Errorf("chooseTurnEnd(%+v) = %d; want %d", facts, got, tt.want)
		}
	}
}
