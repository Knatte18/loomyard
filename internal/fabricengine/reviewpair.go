// reviewpair.go reads whether a pair stands over another author's branch, and whether origin holds a code branch.
// It also reads and fetches the default branch a review's diff is taken against.

package fabricengine

import (
	"context"
	"errors"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// IsReviewPair reports whether the origin record of slug's pair in the hub at hubPath carries the review mark.
// Such a pair stands over another author's branch, so no push may carry either of its sides.
// A pair with no origin record, an absent pair included, reads false.
// It spawns no git.
func IsReviewPair(hubPath, slug string) (bool, error) {
	pair, err := lymcwd.NamedWorktree(hubPath, slug)
	if err != nil {
		return false, err
	}
	origin, found, err := ReadOriginFor(pair, slug)
	return found && origin.Review, err
}

// isReviewSibling reports whether the records worktree whose directory name is weftBase belongs to a review pair.
// A name that is no pair's records worktree reads false.
func isReviewSibling(hubPath, weftBase string) (bool, error) {
	slug, paired := fabriclayout.WeftWarpSlug(weftBase)
	if !paired {
		return false, nil
	}
	return IsReviewPair(hubPath, slug)
}

// CodeBranchOnOrigin reports whether origin holds the code branch named branch, asked of origin itself.
// A failed lookup is returned, so a caller never reads an unreachable origin as a deleted branch.
func CodeBranchOnOrigin(l *lymcwd.Location, branch string) (bool, error) {
	tip, err := remoteHeadTip(newSnapshotReader(l.HubPath, nil).repo(l.WorktreePath()), l.WorktreePath(), branch)
	return tip != "", err
}

// OriginDefaultRef returns the remote-tracking ref of the code origin's default branch, as the last fetch left it.
func OriginDefaultRef(l *lymcwd.Location) (string, error) {
	return originDefaultRef(newSnapshotReader(l.HubPath, nil).repo(l.WorktreePath()))
}

// originDefaultRef returns the remote-tracking ref of the default branch of the code origin repo fetches from.
func originDefaultRef(repo *gitrepo.Repo) (string, error) {
	branch, err := warpDefaultBranch(repo, AddOptions{})
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", errors.New("origin names no default branch to take the merge base with; way forward: set one on origin, then run the command again")
	}
	return originRefPrefix + branch, nil
}

// FetchDefaultBranch brings the remote-tracking ref of the code origin's default branch up to date.
// A review diffs against that branch, and a stale ref would count the branch's own history as the author's change.
// Its calls to origin go through the network gate ctx carries, ahead of the process's installed gate.
// The end of ctx also ends a remote git call that runs under it.
func FetchDefaultBranch(ctx context.Context, l *lymcwd.Location) error {
	reader := newSnapshotReader(l.HubPath, nil)
	reader.network = ctx
	repo := reader.repo(l.WorktreePath())
	ref, err := originDefaultRef(repo)
	if err != nil {
		return err
	}
	branch := strings.TrimPrefix(ref, originRefPrefix)
	_, err = repo.FetchWithArgs("--no-tags", originRemoteName, "+refs/heads/"+branch+":"+ref)
	return err
}
