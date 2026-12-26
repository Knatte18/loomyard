// entries_goalapproval.go implements the Constructor of the "GoalApproval" registry row.
// It also declares GoalApprovalEnv, which holds the seams the row reads.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// GoalApprovalEnv carries what the GoalApproval entry reads.
type GoalApprovalEnv struct {
	Deps loomshed.GoalApprovalDeps
	// Table builds the seat table of the session that puts the record to the operator, evaluated once per Call.
	Table shedadapters.TableSource
	// PrepareSession runs before each new session, and before none that is resumed.
	PrepareSession func() error
}

// goalApprovalEntry builds the producer of the "GoalApproval" registry row, which runs a seat table.
// It takes no Config key.
// Env.GoalApproval.Deps.ApprovalPath must be absolute, and every seam of Env.GoalApproval and Env.Seats non-nil.
func goalApprovalEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	const entry = "GoalApproval"
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	approval := env.GoalApproval
	if err := requireAbsRoot(entry, "GoalApproval.Deps.ApprovalPath", approval.Deps.ApprovalPath); err != nil {
		return nil, err
	}
	for _, seam := range []struct {
		field string
		value any
	}{
		{"GoalApproval.Deps.Approved", approval.Deps.Approved},
		{"GoalApproval.Deps.Settle", approval.Deps.Settle},
		{"GoalApproval.Table", approval.Table},
		{"GoalApproval.PrepareSession", approval.PrepareSession},
		{"Seats", env.Seats},
	} {
		if err := requireSeam(entry, seam.field, seam.value); err != nil {
			return nil, err
		}
	}

	prepare := func() (string, error) {
		approved, err := approval.Deps.Approved()
		if err != nil {
			return "", err
		}
		if approved {
			return "", loomshed.ErrGoalApproved
		}
		return "", approval.PrepareSession()
	}
	inner := shedadapters.NewMultiLLMProducerSourced(row.Name, approval.Table, env.Seats, env.Now, prepare)
	return loomshed.NewGoalApproval(row.Name, inner, approval.Deps), nil
}
