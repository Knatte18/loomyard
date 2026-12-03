// worktreewrites.go holds the writes that add a linked worktree and point a moved one's registration at its new path.
// Neither removes a worktree or overwrites work.

package gitrepo

import "fmt"

// WorktreeAdd selects what AddWorktree checks out and which branch it makes.
// Its zero value checks out the current HEAD detached.
type WorktreeAdd struct {
	// NewBranch is the branch the add creates at Start, empty to make none.
	NewBranch string
	// Start is the commit or branch the worktree checks out, or the start of NewBranch; empty is HEAD.
	Start string
	// Track sets NewBranch's upstream to Start, a remote-tracking branch.
	Track bool
	// Orphan makes NewBranch an unborn branch with an empty index, and takes no Start.
	Orphan bool
	// NoCheckout registers the worktree and its branch but writes no file and leaves the index empty.
	NoCheckout bool
}

// AddWorktree adds a linked worktree at path, which git creates, as add selects.
// It returns git's error unwrapped, so a caller reads its exit code and stderr with errors.As.
// git follows a symlink standing at path, so a caller that must keep the worktree in a directory checks where it landed.
func (r *Repo) AddWorktree(path string, add WorktreeAdd) error {
	args := []string{"worktree", "add"}
	if add.NoCheckout {
		args = append(args, "--no-checkout")
	}
	if add.Track {
		args = append(args, "--track")
	}
	if add.Orphan {
		args = append(args, "--orphan")
	}
	if add.NewBranch != "" {
		args = append(args, "-b", add.NewBranch)
	}
	args = append(args, path)
	if add.Start != "" {
		args = append(args, add.Start)
	}
	_, err := r.runChecked(args...)
	return err
}

// RepairWorktree rewrites the registration of the linked worktree standing at path so that it names path.
// It serves a worktree whose directory moved after git registered it.
// This Repo's checkout must belong to the worktree's repository.
func (r *Repo) RepairWorktree(path string) error {
	if _, err := r.runChecked("worktree", "repair", path); err != nil {
		return fmt.Errorf("gitrepo: repair the worktree at %s from %s: %w", path, r.path, err)
	}
	return nil
}
