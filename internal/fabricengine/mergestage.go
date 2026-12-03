// mergestage.go implements the verbs that stage a conflict session's edits into the merge index.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// MergeStageResolved takes unified, worktree-relative paths and stages each on the side whose index lists it unmerged.
// A path listed by neither side is an error, as is a `./`-prefixed or absolute spelling of a conflicted path.
// Foreign git-level merge state is refused with *ErrForeignMergeState and left untouched.
// Empty or nil paths are a no-op.
// The verb takes no weft write lock and asserts no merge-record precondition.
func (f *Fabric) MergeStageResolved(paths []string) (res fabriclayout.StageResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbStageResolved, "", paths)
	return fabriclayout.StageResult{}, err
}

// MergeStageTracked stages every tracked modification and deletion in the warp checkout of an in-progress fabric merge,
// so edits a conflict session made to tracked files land in the merge commit.
// Untracked files are never staged, and only the warp side is.
// With no fabric merge record it refuses with *ErrForeignMergeState or *ErrNoMergeInProgress and stages nothing.
// It takes no weft write lock: with a record present the guarded sibling verbs already refuse,
// so no other fabric writer can be in the index concurrently.
func (f *Fabric) MergeStageTracked() (res fabriclayout.StageResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbStageTracked, "", nil)
	return fabriclayout.StageResult{}, err
}

// MergeUntrackedFiles returns the untracked, non-ignored, worktree-relative paths in the task worktree's warp checkout.
// The weft is not read, since an untracked weft file never enters the merge commit.
// It returns an empty slice, never nil, when there are none.
func (f *Fabric) MergeUntrackedFiles() ([]string, error) {
	untracked, err := f.code.UntrackedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list untracked files: %w", err)
	}
	return untracked, nil
}
