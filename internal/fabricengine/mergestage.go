// mergestage.go implements the verbs that stage a conflict session's edits into the merge index.
// MergeStageResolved stages agent-resolved conflict paths.
// Content edits alone never clear the index's conflict state, which the continue guard reads.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// MergeStageResolved takes unified, worktree-relative paths and stages each on the side whose index lists it unmerged.
// A path listed by neither side is an error, not a silent skip:
// the caller passed something that is not conflicted, and silently staging it would hide a caller bug.
// Deletions stage rather than error, because a delete/modify conflict is resolved by the file being gone.
// Empty or nil paths are a no-op: the call returns StageResult{} with an empty mutation record and a nil error.
// It leaves the continue guard untouched: the two are independent gates.
//
// Foreign git-level merge state, a MERGE_HEAD or unmerged index entries fabric did not start, is refused:
// the call returns *ErrForeignMergeState and leaves that state untouched, as the other mutating merge verbs do.
// A `./`-prefixed or absolute spelling of a conflicted path counts as listed by neither side.
//
// The verb takes no weft write lock and asserts no merge-record precondition.
func (f *Fabric) MergeStageResolved(paths []string) (res fabriclayout.StageResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbStageResolved, "", paths)
	return fabriclayout.StageResult{}, err
}

// MergeStageTracked stages every tracked modification and deletion in the warp checkout of an in-progress fabric merge,
// so edits a conflict session made to tracked files land in the merge commit.
// Untracked files are never staged;
// MergeUntrackedFiles lists them so a caller can halt on them.
// Only the warp side is staged, since weft content is never a merge participant for a caller's own edits.
//
// With no fabric merge record it refuses with *ErrForeignMergeState when foreign git-level merge state is present;
// otherwise it refuses with *ErrNoMergeInProgress, and it stages nothing either way.
// It takes no weft write lock: with a record present, the guarded sibling verbs already refuse,
// so no other fabric writer can be in the index concurrently.
func (f *Fabric) MergeStageTracked() (res fabriclayout.StageResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbStageTracked, "", nil)
	return fabriclayout.StageResult{}, err
}

// MergeUntrackedFiles returns the untracked, non-ignored, worktree-relative paths in the task worktree's warp checkout,
// so a caller never names a fabric side.
// The weft is not read, since it is no merge participant.
// An untracked weft file never enters the merge commit, so listing one would only halt a merge that was right.
// Junctioned `_lym` and `.lym` are excluded through `.git/info/exclude`, so they never appear.
// It returns an empty slice, never nil, when there are none.
func (f *Fabric) MergeUntrackedFiles() ([]string, error) {
	untracked, err := f.code.UntrackedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list untracked files: %w", err)
	}
	return untracked, nil
}
