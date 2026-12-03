// detach.go holds the detached checkout of a task pair's code worktree:
// the marker that says the detach is lym's own, the two checkouts, and the state read and restore.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// DetachMarkerPath returns the path of the detach marker of the code worktree l.
func DetachMarkerPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), lymdirs.DotLymDirName, lymdirs.DetachMarkerName)
}

// WriteDetachMarker records that the code worktree l is detached from the task branch branch.
// While the marker stands, reads of the worktree judge it by that branch, and its code side is not pushed.
func WriteDetachMarker(l *lymcwd.Location, branch string) error {
	if err := fsx.AtomicWriteBytes(DetachMarkerPath(l), []byte(branch+"\n")); err != nil {
		return fmt.Errorf("fabricengine: write the detach marker: %w", err)
	}
	return nil
}

// ReadDetachMarker returns the task branch the detach marker of l names, and whether a marker stands.
func ReadDetachMarker(l *lymcwd.Location) (string, bool, error) {
	data, err := os.ReadFile(DetachMarkerPath(l))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: read the detach marker: %w", err)
	}
	return strings.TrimSpace(string(data)), true, nil
}

// RemoveDetachMarker removes the detach marker of l; an absent one is no error.
func RemoveDetachMarker(l *lymcwd.Location) error {
	if err := os.Remove(DetachMarkerPath(l)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("fabricengine: remove the detach marker: %w", err)
	}
	return nil
}

// detachWayForward words the way out of a detach of l that lym cannot finish itself.
func detachWayForward(l *lymcwd.Location) string {
	return fmt.Sprintf("check the task branch out in %s with plain git, remove %s, then run `lym loom resume` in the task worktree",
		l.WorktreePath(), DetachMarkerPath(l))
}

// markedWorktree returns the location of the code worktree at path and the branch its detach marker names.
// marked is false when no marker stands, and for a path that is no code worktree.
func markedWorktree(path string) (l *lymcwd.Location, branch string, marked bool, err error) {
	l, err = lymcwd.ResolveWorktree(path)
	if err != nil {
		return nil, "", false, fmt.Errorf("fabricengine: resolve %s: %w", path, err)
	}
	if RequireWarpWorktree(l) != nil {
		return l, "", false, nil
	}
	branch, marked, err = ReadDetachMarker(l)
	return l, branch, marked, err
}

// markedBranchTip returns, reading through reader, the tip of the branch the standing detach marker of l names.
func markedBranchTip(reader *snapshotReader, l *lymcwd.Location, branch string) (string, error) {
	tip, err := reader.branchTip(l.WorktreePath(), branch)
	if err == nil && tip == "" {
		err = fmt.Errorf("%w: refs/heads/%s", gitrepo.ErrRefNotFound, branch)
	}
	if err != nil {
		return "", fmt.Errorf("fabricengine: the detach marker %s names the branch %s, which cannot be read: %w; way forward: %s",
			DetachMarkerPath(l), branch, err, detachWayForward(l))
	}
	return tip, nil
}

// CheckoutDetached checks commit out in the pair's code worktree with a detached HEAD.
// A worktree with uncommitted or untracked files is refused.
func (f *Fabric) CheckoutDetached(commit string) error {
	return checkoutClean(f.code, f.warpPath, "--detach", commit)
}

// CheckoutBranch checks branch out in the pair's code worktree and leaves the branch where it points.
// A worktree with uncommitted or untracked files is refused.
func (f *Fabric) CheckoutBranch(branch string) error {
	return checkoutClean(f.code, f.warpPath, branch, "--")
}

// allDirtyPaths returns the uncommitted and untracked paths of the checkout at dir, relative to it and slash-separated.
func allDirtyPaths(repo *gitrepo.Repo, dir string) ([]string, error) {
	entries, err := repo.Status(gitrepo.StatusQuery{})
	if err != nil {
		return nil, fmt.Errorf("check for uncommitted changes in %s: %w", dir, err)
	}
	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

// ReadHeadDetached reports whether the HEAD of the code worktree l is detached, and whether a detach marker stands.
// It reads no file status, so it suits a caller that has no use for the worktree's uncommitted paths.
func ReadHeadDetached(l *lymcwd.Location) (detached, marker bool, err error) {
	if _, detached, err = newSnapshotReader(l.HubPath, nil).headRef(l.WorktreePath()); err != nil {
		return false, false, fmt.Errorf("fabricengine: read the head of %s: %w", l.WorktreePath(), err)
	}
	if _, marker, err = ReadDetachMarker(l); err != nil {
		return false, false, err
	}
	return detached, marker, nil
}

// DetachState is how a code worktree stands towards its task branch.
type DetachState struct {
	// Detached reports a detached HEAD, and Commit is then the commit it holds.
	Detached bool
	Commit   string
	// Marker reports a standing detach marker, and Branch is the task branch it names.
	Marker bool
	Branch string
	// Dirty are the uncommitted and untracked paths of the worktree.
	Dirty []string
	// Restored reports that a restore put the worktree back on Branch.
	Restored bool
}

// ReadDetachState reads the head, the detach marker and the uncommitted paths of the code worktree l.
// It changes nothing and leaves Restored unset.
func ReadDetachState(l *lymcwd.Location) (DetachState, error) {
	return readDetachState(newSnapshotReader(l.HubPath, nil), l)
}

// readDetachState reads, through reader, the head, the detach marker and the uncommitted paths of the code worktree l.
func readDetachState(reader *snapshotReader, l *lymcwd.Location) (DetachState, error) {
	var state DetachState
	var err error
	if _, state.Detached, err = reader.headRef(l.WorktreePath()); err != nil {
		return DetachState{}, fmt.Errorf("fabricengine: read the head of %s: %w", l.WorktreePath(), err)
	}
	if state.Detached {
		if state.Commit, err = reader.headCommit(l.WorktreePath()); err != nil {
			return DetachState{}, fmt.Errorf("fabricengine: read the head of %s: %w", l.WorktreePath(), err)
		}
	}
	if state.Branch, state.Marker, err = ReadDetachMarker(l); err != nil {
		return DetachState{}, err
	}
	if state.Dirty, err = allDirtyPaths(reader.repo(l.WorktreePath()), l.WorktreePath()); err != nil {
		return DetachState{}, fmt.Errorf("fabricengine: %w", err)
	}
	return state, nil
}

// RestoreDetached puts a detached, clean code worktree with a detach marker back on the marker's branch.
// A worktree already on a branch only loses a stale marker.
// A detached worktree that is dirty or has no marker is left as it is, for the caller to judge from the state.
// A marker naming no existing branch is an error, and nothing moves.
func RestoreDetached(l *lymcwd.Location) (DetachState, error) {
	reader := newSnapshotReader(l.HubPath, nil)
	state, err := readDetachState(reader, l)
	if err != nil {
		return DetachState{}, err
	}
	switch fabriccore.DecideDetachRestore(state.Detached, state.Marker, len(state.Dirty) > 0) {
	case fabriccore.DetachRestoreDropMarker:
		return state, RemoveDetachMarker(l)
	case fabriccore.DetachRestoreStay:
		return state, nil
	}
	if _, err := markedBranchTip(reader, l, state.Branch); err != nil {
		return state, err
	}
	if err := checkoutClean(reader.repo(l.WorktreePath()), l.WorktreePath(), state.Branch, "--"); err != nil {
		return state, err
	}
	if _, err := RemoveIgnoredLeftovers(l, state.Commit); err != nil {
		return state, err
	}
	if err := RemoveDetachMarker(l); err != nil {
		return state, err
	}
	state.Restored = true
	return state, nil
}
