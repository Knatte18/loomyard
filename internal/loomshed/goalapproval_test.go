// goalapproval_test.go covers how the Goal-Approval row ends on the session's outcome and the operator's approval.

package loomshed

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGoalApproval_IsDoneOnlyOnTheOperatorsApproval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const approvalPath = "/run/goal-approval.json"
	ended := shedengine.OutputPointer{Path: approvalPath}

	tests := []struct {
		name        string
		inner       planInnerProducer
		approved    bool
		want        shedengine.Outcome
		wantReason  string
		wantSettled int
	}{
		{"TheSessionEndedOnTheApproval", planInnerProducer{outcome: shedengine.Done, pointer: ended}, true, shedengine.Done, "", 1},
		{"ApprovedBeforeAnySession", planInnerProducer{err: fmt.Errorf("prepare: %w", ErrGoalApproved)}, true, shedengine.Done, "", 1},
		{"TheRecordChangedAfterTheApproval", planInnerProducer{outcome: shedengine.Done, pointer: ended}, false, shedengine.Stuck, "way forward: run `lym loom resume`", 0},
		{"TheSessionIsStuck", planInnerProducer{outcome: shedengine.Stuck, pointer: shedengine.OutputPointer{Path: approvalPath, Reason: "timed out"}}, true, shedengine.Stuck, "timed out", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			settle := &planCommitRecorder{}
			row := NewGoalApproval(NameGoalApproval, &tt.inner, GoalApprovalDeps{
				ApprovalPath: approvalPath,
				Approved:     func() (bool, error) { return tt.approved, nil },
				Settle:       settle.Commit,
			})

			outcome, pointer, err := row.Call(context.Background())
			if err != nil || outcome != tt.want || pointer.Path != approvalPath || !strings.Contains(pointer.Reason, tt.wantReason) {
				t.Errorf("Call() = %q, %+v, %v; want %q at %s with a reason holding %q", outcome, pointer, err, tt.want, approvalPath, tt.wantReason)
			}
			if settle.calls != tt.wantSettled {
				t.Errorf("Settle calls = %d; want %d", settle.calls, tt.wantSettled)
			}
		})
	}
}
