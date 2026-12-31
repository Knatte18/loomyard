// goalapproval.go composes the seat table of the Goal-Approval row and declares the paths of its two files.
// The row's session puts a goal interview's reviewed record to the operator and takes their approval.

package loomengine

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// GoalApprovalPhrase is what the operator types to approve the goal, as a message of its own.
	GoalApprovalPhrase = "approve goal"

	// GoalApprovalRole is the agent-name role of the Goal-Approval session.
	GoalApprovalRole = "goal-approval"
	// goalApprovalStencil is the stencil that opens the Goal-Approval session.
	goalApprovalStencil = "loom-template-goal-approval"
)

// GoalProposal returns the path of the note of the record last put to the operator, in the worktree at l.
func GoalProposal(l *lymcwd.Location) string {
	return filepath.Join(DiscussionDir(l), "goal-proposal.json")
}

// GoalApproval returns the path of the note of the record the operator approved, in the worktree at l.
func GoalApproval(l *lymcwd.Location) string {
	return filepath.Join(DiscussionDir(l), "goal-approval.json")
}

// GoalApprovalTable builds the seatengine.Table of one Goal-Approval session for the goal of the project slug.
// The table holds one interactive seat, on the Discussion lead's model and timeout, that ends on the approval note.
// stencilsDir holds the seat's opening stencil, and the prompt points at the record's format spec under specsDir.
func GoalApprovalTable(layout *lymcwd.Location, stencilsDir, specsDir string, cfg Config, reg modelspec.Registry, project string) (seatengine.Table, error) {
	choice, err := shuttleengine.ResolveModelChoice(cfg.Discussion.Model, reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: GoalApprovalTable: discussion role model-spec: %w", err)
	}
	return seatengine.Table{
		RolePrefix:  GoalApprovalRole,
		Segment:     segmentcolor.Discussion,
		Timeout:     time.Duration(cfg.Discussion.TimeoutMin) * time.Minute,
		Interactive: true,
		Values: map[string]string{
			"project":              project,
			"specs_dir":            specsDir,
			"decision_record_path": DiscussionDecisionRecord(layout),
			"support_log_path":     DiscussionSupportLog(layout),
			"approval_phrase":      GoalApprovalPhrase,
			"mode_rules":           modeRules(false),
		},
		Seats: []seatengine.Seat{{
			Stencil:     goalApprovalStencil,
			ModelChoice: choice,
			Outputs:     []string{GoalApproval(layout)},
			ConfigRole:  agentconfig.RoleDiscussion,
			ModelKey:    DiscussionModel,
		}},
	}, nil
}
