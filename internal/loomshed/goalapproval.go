// goalapproval.go implements the producer of the Goal-Approval row.
// The row ends a goal interview on the operator's approval of its reviewed record.

package loomshed

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ErrGoalApproved is what a session's preparation returns when the operator has approved the record as it stands,
// so that no session is needed.
var ErrGoalApproved = errors.New("the operator has approved the record already")

// GoalApprovalDeps holds the path and the seams of the Goal-Approval producer.
type GoalApprovalDeps struct {
	// ApprovalPath is the note of the approval, which the session ends on.
	ApprovalPath string
	// Approved reports whether the operator has approved the record as it stands, and the project holds that approval.
	Approved func() (bool, error)
	// Settle stores the approved record on the run's board entry and commits the discussion directory.
	// A repeat changes nothing.
	Settle func() error
}

// goalApproval is the Goal-Approval producer.
type goalApproval struct {
	name  string
	inner shedengine.ShedProducer
	deps  GoalApprovalDeps
}

var _ shedengine.ShedProducer = (*goalApproval)(nil)

// NewGoalApproval returns the producer of the Goal-Approval row, named name.
// It wraps inner, the session that puts the record to the operator.
func NewGoalApproval(name string, inner shedengine.ShedProducer, deps GoalApprovalDeps) shedengine.ShedProducer {
	return &goalApproval{name: name, inner: inner, deps: deps}
}

// Call implements shedengine.ShedProducer.
// Done means that the operator approved the record as it stands and that the board entry holds it.
// A session that ended with the record changed after the approval is Stuck.
func (p *goalApproval) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	outcome, pointer, err := p.inner.Call(ctx)
	if errors.Is(err, ErrGoalApproved) {
		outcome, pointer, err = shedengine.Done, shedengine.OutputPointer{Path: p.deps.ApprovalPath}, nil
	}
	if err != nil || outcome != shedengine.Done {
		return outcome, pointer, err
	}

	approved, err := p.deps.Approved()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the operator's approval: %w; way forward: settle what the error names, then run `lym loom resume`", p.name, err)
	}
	if !approved {
		pointer.Reason = "the decision record is not the one the operator approved, or the project's approval was withdrawn; " +
			"way forward: run `lym loom resume`, which starts a session that puts the record to the operator again"
		return shedengine.Stuck, pointer, nil
	}
	if err := p.deps.Settle(); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: store the approved record: %w; way forward: settle what the error names, then run `lym loom resume`; the approval stands", p.name, err)
	}
	return outcome, pointer, nil
}
