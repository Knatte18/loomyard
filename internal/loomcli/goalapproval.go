// goalapproval.go wires the Goal-Approval row, where the operator approves a goal interview's reviewed record.
// The record reaches the run's board entry only there.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
)

// goalApprovalEnv returns the Goal-Approval row's seams for the run runID at location.
// Building the result opens nothing; each seam reads or writes only when called.
func goalApprovalEnv(location *lymcwd.Location, cfg loomengine.Config, stencilsDir, specsDir string, reg modelspec.Registry, runID string) shedrecipe.GoalApprovalEnv {
	return shedrecipe.GoalApprovalEnv{
		Deps: loomshed.GoalApprovalDeps{
			ApprovalPath: loomengine.GoalApproval(location),
			Approved:     func() (bool, error) { return recordGoalApproved(location) },
			Settle: func() error {
				if err := approveDiscussion(location, runID); err != nil {
					return err
				}
				return commitDiscussion(location)
			},
		},
		Table: func() (seatengine.Table, error) {
			project, err := goalProject(location)
			if err != nil {
				return seatengine.Table{}, err
			}
			return loomengine.GoalApprovalTable(location, stencilsDir, specsDir, cfg, reg, project.Slug)
		},
		PrepareSession: func() error { return prepareGoalApproval(location) },
	}
}

// recordGoalApproved reports whether the operator has approved the decision record at location as it stands,
// and the project still holds an approval of the same goal, checks, budget and level.
func recordGoalApproved(location *lymcwd.Location) (bool, error) {
	var approval goalApprovalNote
	found, err := readGoalNote(loomengine.GoalApproval(location), &approval)
	if err != nil || !found {
		return false, err
	}
	record, err := os.ReadFile(loomengine.DiscussionDecisionRecord(location))
	if err != nil {
		return false, err
	}
	if recordHash(record) != approval.Hash {
		return false, nil
	}
	project, err := goalProject(location)
	if err != nil || project.Slug != approval.Project || project.GoalApproved.IsZero() {
		return false, err
	}
	goal, err := boardengine.ParseGoal(string(record))
	if err != nil {
		return false, err
	}
	budget, err := boardengine.ParseGoalBudget(string(record))
	if err != nil {
		return false, err
	}
	level, err := boardengine.ParseGoalLevel(string(record))
	if err != nil {
		return false, err
	}
	return project.HoldsGoal(goal, budget, level), nil
}

// storeBeforeApprovalRefusal returns the refusal of a manual store of the record, with the way forward.
// It serves a run that stands at currentRow and has not passed its Discussion approval.
func storeBeforeApprovalRefusal(currentRow string) string {
	const refusal = "the run has not passed its Discussion approval, which stores the record itself; way forward: "
	const approveGoal = `stores the record itself once the operator approves the goal in that session's pane, reached with "lym loom resume" when the run is halted`
	if currentRow == loomshed.NameGoalApproval {
		return refusal + "the run " + approveGoal
	}
	return refusal + `let the run settle Discussion-Review, by "lym loom resume" or, when it waits on an escalation, by answering it with the "lym loom circling" verb its escalation names; ` +
		"a run standing at Goal-Approval " + approveGoal + `; re-run this verb if "lym loom status" shows it past Discussion-Bouncer without a stored record`
}

// prepareGoalApproval readies location for a new approval session.
// It removes the note of the record an earlier session put to the operator.
// It tells the run's parent that the operator is awaited in the run's pane.
func prepareGoalApproval(location *lymcwd.Location) error {
	if err := os.Remove(loomengine.GoalProposal(location)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the note of the last proposed record: %w", err)
	}
	slug := seedSlug(location.WorktreeName)
	line := fmt.Sprintf("goal interview: the record of %s is reviewed and waits for the operator in the run's pane, who settles what is open and approves the goal there; way forward: tell the operator, since only what they type in that pane approves it", slug)
	if _, err := orchcli.NotifyParent(location, loomProgram, line); err != nil {
		logger.Warn("loom: the notice that a goal waits for approval was not posted", "slug", slug, "error", err)
	}
	return nil
}

// approveReviewedDiscussion stores the reviewed decision record on the run's board entry.
// The record of a goal interview is not stored, since the operator has yet to approve it.
func approveReviewedDiscussion(location *lymcwd.Location, runID string, goalInterview bool) error {
	if goalInterview {
		return nil
	}
	return approveDiscussion(location, runID)
}
