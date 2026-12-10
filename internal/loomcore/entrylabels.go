// entrylabels.go decides what a run's board entry labels let a decision through, read afresh at each call.

package loomcore

import "slices"

// RedFirstLiftPassesClosedScope reports whether a decision that only lifts the red-first check passes a closed scope.
// labels are the labels of the run's board entry at the call.
// Only an entry labelled bugLabel has a red-first check.
// On any other entry the decision records nothing, and the closed scope refuses it.
func RedFirstLiftPassesClosedScope(labels []string, bugLabel string) bool {
	return slices.Contains(labels, bugLabel)
}
