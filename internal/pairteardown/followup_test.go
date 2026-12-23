// followup_test.go covers the step a removal names for a batten run that has reached its landing.

package pairteardown_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBattenFollowUp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	atLand := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: battenrecipe.NameLand}
	got := pairteardown.BattenFollowUp("slug", atLand, true)
	if !strings.Contains(got, "lym batten run slug") || strings.Contains(got, "lym batten cancel") {
		t.Errorf("BattenFollowUp() at Land = %q; want it to name the batten run and never the cancel", got)
	}
}
