// runs_test.go covers which circling actions a halt takes.

package viewcli

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCirclingActions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	both := []string{"circling-continue", "circling-accept"}
	tests := []struct {
		name  string
		class stopclass.Class
		state shedengine.State
		row   string
		want  []string
	}{
		{"ReviewEscalation", stopclass.ClassReviewEscalation, shedengine.StateBlocked, "Code-Review", both},
		{"BudgetEscalation", stopclass.ClassBudgetEscalation, shedengine.StateBlocked, "Code-Review", both},
		{"OperatorStepAwaitingAtABouncer", stopclass.ClassOperatorStep, shedengine.StateAwaiting, loomshed.NameCodeBouncer, both},
		{"BlockedAtFinalize", stopclass.ClassUnnamed, shedengine.StateBlocked, loomshed.NameFinalize, []string{"circling-accept"}},
		{"OperatorStepBlockedAtAReview", stopclass.ClassOperatorStep, shedengine.StateBlocked, "Code-Review", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := circlingActions(tt.class, shedengine.Status{State: tt.state, CurrentProducer: tt.row})
			if !slices.Equal(got, tt.want) {
				t.Errorf("circlingActions(%s, %s at %s) = %v; want %v", tt.class, tt.state, tt.row, got, tt.want)
			}
		})
	}
}
