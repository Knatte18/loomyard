// commitguard.go holds the rule of which merge state refuses a commit before it classifies or locks anything.

package fabriccore

// CommitRefusal names why a commit is refused before any work, and is CommitRefusalNone when it is not.
type CommitRefusal string

const (
	// CommitRefusalNone means the pair holds no merge state that blocks a commit.
	CommitRefusalNone CommitRefusal = ""
	// CommitRefusalMergeInProgress means a merge record exists, so a merge of the pair is live.
	CommitRefusalMergeInProgress CommitRefusal = "merge_in_progress"
	// CommitRefusalForeignMergeState means git-level merge state exists with no merge record.
	// An example is a plain git conflicted merge, which only plain git clears.
	CommitRefusalForeignMergeState CommitRefusal = "foreign_merge_state"
)

// CommitGuard decides which merge state, if any, refuses a commit.
// A merge record wins over foreign git-level merge state, because the record names the way forward.
// Probes need not be read when a record exists.
func CommitGuard(recordExists bool, probes ForeignProbes) CommitRefusal {
	switch {
	case recordExists:
		return CommitRefusalMergeInProgress
	case probes.Present():
		return CommitRefusalForeignMergeState
	}
	return CommitRefusalNone
}
