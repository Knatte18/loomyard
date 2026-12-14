// remoteonly.go implements Fabric.RemoteOnlyCommits.
// It reads how far a remote task branch has run ahead of a local commit.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// RemoteOnlyCommits fetches the warp origin and returns the tip of the matching remote branch.
// That branch is named like the warp checkout's current branch.
// It also returns the commits on that tip that HEAD lacks, newest first.
// The tip and the list are empty when there is no origin remote or the remote has no such branch.
// A failed fetch or branch read returns the error, and the caller decides whether it refuses or degrades.
func (f *Fabric) RemoteOnlyCommits() (tip string, commits []string, err error) {
	// The origin check comes ahead of the HEAD reads, so a repository with no origin needs no branch.
	if _, urlErr := f.code.RemoteURL(originRemoteName); urlErr != nil {
		return "", nil, nil
	}

	branch, err := f.code.CurrentBranch()
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: %w", err)
	}
	head, err := f.code.CurrentSHA()
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: %w", err)
	}

	return remoteOnlyCommitsOf(f.code, f.warpPath, branch, head)
}

// remoteOnlyCommitsOf fetches origin into repo, the repository at dir, and returns origin's tip of branch.
// It also returns the commits on that tip that the commit tip lacks, newest first.
// The origin tip and the list are empty when there is no origin remote or origin has no such branch.
// The fetch writes no FETCH_HEAD, which a confined session could have replaced with a link.
func remoteOnlyCommitsOf(repo *gitrepo.Repo, dir, branch, tip string) (originTip string, commits []string, err error) {
	_, urlErr := repo.RemoteURL(originRemoteName)
	hasOrigin := urlErr == nil
	if _, read := fabriccore.RemoteOnly(hasOrigin, nil, ""); !read {
		return "", nil, nil
	}

	// The tip is read from the remote itself, not the tracking ref.
	// A branch deleted on the remote leaves a stale tracking ref behind.
	tips, err := remoteBranchTips(repo, dir)
	if err != nil {
		return "", nil, err
	}
	originTip, read := fabriccore.RemoteOnly(hasOrigin, tips, branch)
	if !read {
		return "", nil, nil
	}

	// The fetch comes after the tip is read, so a tip that advances in between still has its ancestor's objects local.
	if _, err := repo.FetchWithArgs("--no-tags", "--no-write-fetch-head", originRemoteName); err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: fetch %q: %w", originRemoteName, err)
	}

	commits, err = repo.CommitsNotIn(originTip, tip)
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: %w", err)
	}
	return originTip, commits, nil
}
