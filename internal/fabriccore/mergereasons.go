// mergereasons.go declares the closed set of reasons a refused merge carries, and their aggregation.

package fabriccore

import "sort"

// The closed set of guard-reason strings a refused merge may carry.
// A member is an aggregatable precondition, one of several reasons a single refusal may carry at once.
// A terminal disposition with nothing to aggregate alongside it is an error of its own.
// No member may name a side, carry a path or imply an order.
// The set is declared in this file alone, and TestMergeReasons pins every member verbatim.
const (
	MergeReasonAlreadyInProgress   = "merge already in progress"
	MergeReasonUnresolvedConflicts = "unresolved conflicts remain"
	MergeReasonWorktreeDirty       = "worktree dirty"
	MergeReasonNotSynced           = "branch not synced to upstream"
	MergeReasonSourceNotFound      = "source branch not found"
	MergeReasonNotFabricManaged    = "source branch is not fabric-managed"
	MergeReasonDetachedHead        = "checkout is not on a branch"
	MergeReasonAttemptIncomplete   = "merge attempt did not reach both sides"
	MergeReasonConcludeLanded      = "merge conclude already landed"
	MergeReasonRecordedMergeGone   = "checkout no longer carries the recorded merge"
)

// MergeGuardReasons returns reasons sorted and deduplicated, never nil,
// so a reported list reveals neither the evaluation order nor how often a precondition failed.
func MergeGuardReasons(reasons []string) []string {
	seen := make(map[string]bool, len(reasons))
	unique := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if seen[r] {
			continue
		}
		seen[r] = true
		unique = append(unique, r)
	}
	sort.Strings(unique)
	return unique
}
