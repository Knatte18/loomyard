// mergestateactive.go holds MergeStateActive, the weft-only probe for git-level mid-merge state.
// A path-scoped commit consults it before it lands.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// MergeStateActive reports whether the weft worktree of l is mid-merge at the git level.
// Mid-merge means a live MERGE_HEAD or a non-empty conflicted index.
// It does not report whether fabric itself has a merge in progress.
//
// It is weft-only: the status commit it guards runs in the weft worktree alone,
// and a warp-side check would freeze status commits during a live warp conflict-resolution session.
// A read error is returned; whether an unreadable probe means skip is the caller's decision.
func MergeStateActive(l *lymcwd.Location) (bool, error) {
	repo := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l))

	mergeHeadPresent, err := repo.MergeHeadPresent()
	if err != nil {
		return false, fmt.Errorf("fabricengine: check merge head: %w", err)
	}
	conflicted, err := repo.ConflictedFiles()
	if err != nil {
		return false, fmt.Errorf("fabricengine: check conflicted files: %w", err)
	}

	return fabriccore.RecordsMidMerge(mergeHeadPresent, conflicted), nil
}
