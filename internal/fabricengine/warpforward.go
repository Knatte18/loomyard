// warpforward.go holds the warp-only forwarding methods on *Fabric.
// Most of them delegate to gitrepo.Repo verbs on f.code,
// so an out-of-package caller can run warp git verbs through Fabric's public API.
// That keeps the one-repo illusion, since no caller touches f.code directly.
// The methods sit apart from fabric.go's construction and cross-repo plumbing.
// It also holds the read-only functions that take a repository's path in place of a *Fabric.

package fabricengine

import (
	"errors"
	"sync"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// CurrentBranch returns the short name of the branch the warp checkout's HEAD currently points at.
// It returns an error when HEAD is detached.
func (f *Fabric) CurrentBranch() (string, error) {
	return f.code.CurrentBranch()
}

// HeadSHA returns the full commit SHA the warp checkout's HEAD currently points at.
// It is read-only.
func (f *Fabric) HeadSHA() (string, error) {
	return f.code.CurrentSHA()
}

// IsAncestor reports whether sha is an ancestor of ref in the warp checkout.
// It is read-only.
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

// CommitExists reports whether the warp checkout holds the commit sha.
// It is read-only, and an invalid SHA or a read error reports false.
func (f *Fabric) CommitExists(sha string) bool {
	return f.code.SHAExists(sha)
}

// MergeBase returns the SHA of the best common ancestor of the warp checkout's HEAD and ref.
// ref is a branch, a remote-tracking ref or a SHA.
// It is read-only; a caller uses it to read a task branch's fork point.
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

// keptHeadContains is one worktree's newest HeadContains answer, with the HEAD commit and the sha it was asked for.
type keptHeadContains struct {
	head string
	sha  string
	held bool
}

// keptHeadAnswers holds the newest HeadContains answer per worktree path for the life of the process.
// An answer is a function of the two commits, so it stays true while HEAD does not move.
var keptHeadAnswers = struct {
	sync.Mutex
	answers map[string]keptHeadContains
}{answers: map[string]keptHeadContains{}}

// HeadContains reports whether sha is the commit at HEAD of the worktree at worktreePath, or one of its ancestors.
// It takes a path rather than a *Fabric, so a caller in any worktree of a hub, paired or not, can ask.
// Asked again for the same sha while HEAD names the same commit, it gives the previous answer and walks no history,
// so a caller that polls an unchanged worktree reads HEAD alone.
func HeadContains(worktreePath, sha string) (bool, error) {
	reader := newSnapshotReader("", nil)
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

// CommitExistsAt reports whether the repository at worktreePath holds the commit sha.
// It is read-only, and an invalid SHA or a read error reports false.
func CommitExistsAt(worktreePath, sha string) bool {
	return newSnapshotReader("", nil).repo(worktreePath).SHAExists(sha)
}

// IsAncestorAt reports whether ancestor is an ancestor of descendant in the repository at worktreePath.
// It is read-only.
func IsAncestorAt(worktreePath, ancestor, descendant string) (bool, error) {
	return newSnapshotReader("", nil).repo(worktreePath).IsAncestor(ancestor, descendant)
}

// PathRevisions lists the revisions that touch relPath in the repository at repoDir, newest first.
// A revision that deletes the path is listed too.
// It is read-only.
func PathRevisions(repoDir, relPath string) ([]string, error) {
	return newSnapshotReader("", nil).repo(repoDir).PathRevisions(relPath, 0)
}

// FileAtRevision returns the bytes of relPath at rev in the repository at repoDir.
// found is false with a nil error when rev does not hold the path.
// It is read-only.
func FileAtRevision(repoDir, rev, relPath string) (data []byte, found bool, err error) {
	data, err = newSnapshotReader("", nil).repo(repoDir).FileAtRevision(rev, relPath)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// ResetHard is not a thin delegation: its gated executor lives in destroy.go.
// It sits beside the rest of the destructive surface.
// Resetting this Fabric's warp checkout has exactly one correct ownership and dirtiness declaration,
// so the gated wrapper hardcodes it rather than exposing it.
