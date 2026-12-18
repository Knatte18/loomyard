// gotomove.go decides what a written goto does once it moved a run: which records it sets aside or settles,
// and the refusal of each step that fails with the move already written.

package loomcore

import "fmt"

// GotoRows names the recipe rows a goto's after-move steps turn on.
type GotoRows struct {
	// DriftVerify and DriftRecheck are the drift check rows, whose judge reads a snapshot.
	DriftVerify, DriftRecheck string
	// PlanWrite is the row whose new plan is written against the merged tree.
	PlanWrite string
	// AheadCheck is the row that judges a run's dependencies afresh.
	AheadCheck string
}

// ReopensJudgeWindow reports whether a goto onto target sets aside the drift judge's snapshot:
// a goto onto a drift check row, whose next pass then takes a fresh snapshot and opens a fresh judge window.
func (r GotoRows) ReopensJudgeWindow(target string) bool {
	return target == r.DriftVerify || target == r.DriftRecheck
}

// SettlesMergedRecord reports whether a goto onto target also marks a merged plan-ahead record settled:
// a goto onto PlanWrite, whose new plan is written against the merged tree.
func (r GotoRows) SettlesMergedRecord(target string) bool {
	return target == r.PlanWrite
}

// JudgeWindowRefusal returns the error of a goto onto target whose judge snapshot cause kept from being set aside.
// recordsDiffer marks drift records that differ from their commit:
// the way forward first restores them at the halt a resume reaches, since the goto leaves the run paused.
// Any other cause is cleared by the same goto.
func (r GotoRows) JudgeWindowRefusal(target string, cause error, recordsDiffer bool) error {
	if recordsDiffer {
		return fmt.Errorf("loom: the goto moved the run to %s, but %w; "+
			"way forward: run \"lym loom resume\", whose pass halts on the differing records, "+
			"then \"lym drift amend <slug> --restore\" at that halt, then \"lym loom goto --to %s\" again", target, cause, target)
	}
	return fmt.Errorf("loom: the goto moved the run to %s, but the drift judge's snapshot could not be set aside: %w; "+
		"way forward: run \"lym loom goto --to %s\" again, which sets it aside so the row's next pass takes a fresh one", target, cause, target)
}

// ParkClearRefusal returns the error of a goto onto target whose park mark cause kept from being cleared.
// The run is left paused with its mark, and the same goto moves it and clears the mark.
// undecodable marks a plan-ahead record at recordPath that decodes neither in the working tree nor at its last commit:
// its way forward removes the record, so AheadCheck judges the dependencies afresh.
func (r GotoRows) ParkClearRefusal(target, recordPath string, cause error, undecodable bool) error {
	if undecodable {
		return fmt.Errorf("loom: the goto moved the run to %s, but its park mark could not be cleared: "+
			"the plan-ahead record %s does not decode, in the working tree or at its last commit: %w; "+
			"way forward: remove %s, commit the removal with \"lym fabric commit\" in the task worktree, "+
			"then run \"lym loom goto --to %s\", which moves the paused run so %s judges its dependencies afresh",
			target, recordPath, cause, recordPath, r.AheadCheck, r.AheadCheck)
	}
	return fmt.Errorf("loom: the goto moved the run to %s, but its park mark could not be cleared: %w; "+
		"way forward: run \"lym loom goto --to %s\" again, which moves the paused run and clears the mark", target, cause, target)
}
