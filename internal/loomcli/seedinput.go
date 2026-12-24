// seedinput.go resolves the two pure inputs a run's status file is seeded with.
// The parent branch comes from the pair's recorded provenance, never inferred;
// the seed slug comes from the worktree's own resolved name.

package loomcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// resolveParentBranch returns the parent branch a run is seeded with,
// and whether the recorded provenance needs writing.
// recorded and found are the origin record, and parentFlag is the --parent flag, empty when unset.
// A recorded parent is returned when parentFlag is empty or matches it.
// There is deliberately no override flag for a recorded parent:
// changing it would silently re-target the eventual merge-back.
// write is true only when no parent is recorded and parentFlag is non-empty, the legacy-worktree repair path;
// parent is then parentFlag.
// A present-but-empty recorded value is treated as an absent record.
func resolveParentBranch(recorded fabriclayout.Origin, found bool, parentFlag string) (parent string, write bool, err error) {
	haveRecord := found && recorded.ParentBranch != ""

	if haveRecord {
		if parentFlag == "" || parentFlag == recorded.ParentBranch {
			return recorded.ParentBranch, false, nil
		}
		return "", false, fmt.Errorf(
			"loom: recorded parent branch %q disagrees with --parent %q; there is no override flag once a parent is recorded",
			recorded.ParentBranch, parentFlag,
		)
	}

	if parentFlag != "" {
		return parentFlag, true, nil
	}
	return "", false, fmt.Errorf(
		"loom: no recorded parent branch for this worktree pair; pass --parent once to record it",
	)
}

// resolveLandingParent returns the parent branch a landing run is seeded with, taken from the origin record.
func resolveLandingParent(recorded fabriclayout.Origin, found bool, taskBranch string) (parentBranch string, err error) {
	parent, _, err := resolveParentBranch(recorded, found, "")
	if err != nil {
		return "", err
	}
	if parent == taskBranch {
		return "", fmt.Errorf(
			"loom: recorded parent branch %q equals the task's own branch %q; a task may not be its own parent",
			parent, taskBranch,
		)
	}
	return parent, nil
}

// seedSlug returns worktreeName unchanged as the seed's slug.
//
// The slug is the worktree's own resolved name.
func seedSlug(worktreeName string) string {
	return worktreeName
}
