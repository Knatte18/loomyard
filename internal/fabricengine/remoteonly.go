// remoteonly.go implements Fabric.RemoteOnlyCommits.
// It reads how far the remote task branch has run ahead of the warp checkout's HEAD.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
)

// RemoteOnlyCommits fetches the warp origin.
// It returns the tip of the remote branch named like the warp checkout's current branch,
// and the commits on that tip that HEAD lacks, newest first.
// The tip and the commit list are both empty when the repository has no origin remote or the remote has no such branch;
// a remote branch at or behind HEAD returns its tip and no commits.
// A failed fetch or branch read returns the error, and the caller decides whether it refuses or degrades.
// It mutates no ref other than the remote-tracking refs the fetch refreshes.
func (f *Fabric) RemoteOnlyCommits() (tip string, commits []string, err error) {
	_, urlErr := f.code.RemoteURL(originRemoteName)
	hasOrigin := urlErr == nil
	if _, read := fabriccore.RemoteOnly(hasOrigin, nil, ""); !read {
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

	// The tip is read from the remote itself, not the tracking ref.
	// A branch deleted on the remote leaves a stale tracking ref behind.
	tips, err := remoteBranchTips(f.code, f.warpPath)
	if err != nil {
		return "", nil, err
	}
	tip, read := fabriccore.RemoteOnly(hasOrigin, tips, branch)
	if !read {
		return "", nil, nil
	}

	// The fetch comes after the tip is read, so a tip that advances in between still has its ancestor's objects local.
	if _, err := f.code.FetchWithArgs("--no-tags", originRemoteName); err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: fetch %q: %w", originRemoteName, err)
	}

	commits, err = f.code.CommitsNotIn(tip, head)
	if err != nil {
		return "", nil, fmt.Errorf("fabricengine: remote-only commits: %w", err)
	}
	return tip, commits, nil
}
