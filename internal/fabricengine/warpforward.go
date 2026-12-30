// warpforward.go holds the warp-only forwarding methods on *Fabric.
// It also holds the read-only functions that take a repository's path in place of a *Fabric.

package fabricengine

import (
	"errors"
	"slices"
	"sync"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// CurrentBranch returns the short name of the branch the warp checkout's HEAD currently points at.
func (f *Fabric) CurrentBranch() (string, error) {
	return f.code.CurrentBranch()
}

// HeadSHA returns the full commit SHA the warp checkout's HEAD currently points at.
func (f *Fabric) HeadSHA() (string, error) {
	return f.code.CurrentSHA()
}

// IsAncestor reports whether sha is an ancestor of ref in the warp checkout.
func (f *Fabric) IsAncestor(sha, ref string) (bool, error) {
	return f.code.IsAncestor(sha, ref)
}

// HeadOnOrigin reports whether origin's tracking ref of branch holds the warp checkout's HEAD.
// It reads local refs with no network call, so it sees origin as the last fetch or push left that ref.
func (f *Fabric) HeadOnOrigin(branch string) (bool, error) {
	head, err := f.code.CurrentSHA()
	if err != nil {
		return false, err
	}
	return f.code.IsAncestor(head, originRefPrefix+branch)
}

// CommitExists reports whether the warp checkout holds the commit sha;
// an invalid SHA or a read error reports false.
func (f *Fabric) CommitExists(sha string) bool {
	return f.code.SHAExists(sha)
}

// MergeBase returns the SHA of the best common ancestor of the warp checkout's HEAD and ref.
// ref is a branch, a remote-tracking ref or a SHA.
func (f *Fabric) MergeBase(ref string) (string, error) {
	head, err := f.code.CurrentSHA()
	if err != nil {
		return "", err
	}
	refSHA, err := f.code.ResolveSHA(ref)
	if err != nil {
		return "", err
	}
	return f.code.MergeBase(head, refSHA)
}

// keptBranchPaths is the paths the commit head changed since its merge base with the commit parentTip.
type keptBranchPaths struct {
	head      string
	parentTip string
	paths     []string
}

// keptBranchChanges holds the newest changed paths read of each worktree's branch, by worktree path.
// They are a function of the two commits, so they stay true while neither moves.
var keptBranchChanges = struct {
	sync.Mutex
	changes map[string]keptBranchPaths
}{changes: map[string]keptBranchPaths{}}

// BranchChangedPaths returns the paths HEAD changed since its merge base with the local branch parentBranch.
// They are sorted and relative to the warp checkout's root.
// Asked again while neither HEAD nor parentBranch has moved, it costs no more than reading the two refs.
func (f *Fabric) BranchChangedPaths(parentBranch string) ([]string, error) {
	head, err := f.code.CurrentSHA()
	if err != nil {
		return nil, err
	}
	parentTip, err := revParseBranch(f.code, parentBranch)
	if err != nil {
		return nil, err
	}

	keptBranchChanges.Lock()
	kept, found := keptBranchChanges.changes[f.warpPath]
	keptBranchChanges.Unlock()
	if found && fabriccore.HeadAnswerKept(kept.head, kept.parentTip, head, parentTip) {
		return slices.Clone(kept.paths), nil
	}

	base, err := f.code.MergeBase(head, parentTip)
	if err != nil {
		return nil, err
	}
	paths, err := f.ChangedPaths(base, head)
	if err != nil {
		return nil, err
	}
	keptBranchChanges.Lock()
	keptBranchChanges.changes[f.warpPath] = keptBranchPaths{head: head, parentTip: parentTip, paths: slices.Clone(paths)}
	keptBranchChanges.Unlock()
	return paths, nil
}

// keptHeadContains is one answer to whether the commit head contains the commit sha:
// held reports whether sha is head or one of its ancestors.
type keptHeadContains struct {
	head string
	sha  string
	held bool
}

// keptHeadAnswers holds, for each worktree path, the newest answer to whether HEAD contains a commit,
// for the life of the process.
// An answer is a function of the two commits, so it stays true while HEAD does not move.
var keptHeadAnswers = struct {
	sync.Mutex
	answers map[string]keptHeadContains
}{answers: map[string]keptHeadContains{}}

// HeadContains reports whether sha is the commit at HEAD of the worktree at worktreePath, or one of its ancestors.
// Asked again for the same sha while HEAD names the same commit, it costs no more than reading HEAD.
func HeadContains(worktreePath, sha string) (bool, error) {
	reader := newSnapshotReader()
	repo := reader.repo(worktreePath)
	head, err := reader.headCommit(worktreePath)
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return repo.HeadContains(sha)
	}
	if err != nil {
		return false, err
	}

	keptHeadAnswers.Lock()
	kept, found := keptHeadAnswers.answers[worktreePath]
	keptHeadAnswers.Unlock()
	if found && fabriccore.HeadAnswerKept(kept.head, kept.sha, head, sha) {
		return kept.held, nil
	}

	held, err := repo.CommitContains(head, sha)
	if err != nil {
		return false, err
	}
	keptHeadAnswers.Lock()
	keptHeadAnswers.answers[worktreePath] = keptHeadContains{head: head, sha: sha, held: held}
	keptHeadAnswers.Unlock()
	return held, nil
}

// CommitExistsAt reports whether the repository at worktreePath holds the commit sha;
// an invalid SHA or a read error reports false.
func CommitExistsAt(worktreePath, sha string) bool {
	return newSnapshotReader().repo(worktreePath).SHAExists(sha)
}

// CommitTreeAt returns the id of the git tree that the commit sha records, in the repository at worktreePath.
func CommitTreeAt(worktreePath, sha string) (string, error) {
	return newSnapshotReader().repo(worktreePath).CommitTree(sha)
}

// IsAncestorAt reports whether ancestor is an ancestor of descendant in the repository at worktreePath.
func IsAncestorAt(worktreePath, ancestor, descendant string) (bool, error) {
	return newSnapshotReader().repo(worktreePath).IsAncestor(ancestor, descendant)
}

// BranchContainsAt reports whether branch, in the repository at worktreePath, holds the commit sha.
// A sha whose commit the repository does not hold reports false with no error.
func BranchContainsAt(worktreePath, branch, sha string) (bool, error) {
	repo := newSnapshotReader().repo(worktreePath)
	tip, err := repo.ResolveSHA(branch)
	if err != nil {
		return false, err
	}
	return repo.CommitContains(tip, sha)
}

// PathRevisions lists the revisions that touch relPath in the repository at repoDir, newest first.
// A revision that deletes the path is listed too.
func PathRevisions(repoDir, relPath string) ([]string, error) {
	return newSnapshotReader().repo(repoDir).PathRevisions(relPath, 0)
}

// FileAtRevision returns the bytes of relPath at rev in the repository at repoDir.
// found is false with a nil error when rev does not hold the path.
func FileAtRevision(repoDir, rev, relPath string) (data []byte, found bool, err error) {
	data, err = newSnapshotReader().repo(repoDir).FileAtRevision(rev, relPath)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}
