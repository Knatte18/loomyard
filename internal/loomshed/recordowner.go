// recordowner.go tells which rows own the decision record while they run.

package loomshed

// OwnsDecisionRecord reports whether the session of row writes the run's decision record,
// so that nothing else may write it while the row runs.
func OwnsDecisionRecord(row string) bool {
	return row == NameDiscussionWrite || row == NameGoalApproval
}
