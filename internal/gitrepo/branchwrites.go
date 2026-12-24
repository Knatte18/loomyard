// branchwrites.go creates local branches.
// No existing branch is moved or overwritten.

package gitrepo

import (
	"fmt"
)

// CreateBranchAt creates refs/heads/<branch> at the commit sha.
// It runs in a bare repository too, and leaves HEAD, the index and any work tree as they are.
// An invalid sha returns ErrInvalidSHA.
func (r *Repo) CreateBranchAt(branch, sha string) error {
	if !validSHA(sha) {
		return ErrInvalidSHA
	}
	if _, err := r.runChecked("update-ref", "refs/heads/"+branch, sha, ""); err != nil {
		return fmt.Errorf("gitrepo: create branch %s at %s in %s: %w", branch, sha, r.path, err)
	}
	return nil
}

// CreateTrackingBranch creates branch at the remote-tracking ref startRef and makes startRef its upstream.
// HEAD, the index and the work tree stay as they are.
func (r *Repo) CreateTrackingBranch(branch, startRef string) error {
	if _, err := r.runChecked("branch", "--track", branch, startRef); err != nil {
		return fmt.Errorf("gitrepo: create branch %s tracking %s in %s: %w", branch, startRef, r.path, err)
	}
	return nil
}

// SwitchToNewBranch creates branch at HEAD's commit and points HEAD at it.
// The index and the work tree stay as they are, since the commit does not change.
// On an unborn HEAD the new branch is unborn too, and no ref is written until its first commit.
func (r *Repo) SwitchToNewBranch(branch string) error {
	if _, err := r.runChecked("checkout", "-b", branch); err != nil {
		return fmt.Errorf("gitrepo: switch to the new branch %s in %s: %w", branch, r.path, err)
	}
	return nil
}
