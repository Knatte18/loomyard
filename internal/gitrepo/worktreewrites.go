// worktreewrites.go holds the writes that add a linked worktree and point a moved one's registration at its new path.
// Neither removes a worktree or overwrites work.

package gitrepo

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
)

// worktreeRegistrationFileName is the file in a linked worktree's git dir that names the worktree's `.git` entry.
const worktreeRegistrationFileName = "gitdir"

// relativeWorktreePathsKey makes git write a worktree's registration as a relative path.
// It is spelt lower-cased, as a config listing holds it.
const relativeWorktreePathsKey = "worktree.userelativepaths"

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
// A worktree needs no git when its `.git` file still names its git dir by an absolute path,
// and its registration holds an absolute path.
func (r *Repo) RepairWorktree(path string) error {
	if r.repairMovedWorktreeInProcess(path) {
		return nil
	}
	if _, err := r.runChecked("worktree", "repair", path); err != nil {
		return fmt.Errorf("gitrepo: repair the worktree at %s from %s: %w", path, r.path, err)
	}
	return nil
}

// repairMovedWorktreeInProcess writes into the registration of the linked worktree at path the path git would write:
// the real path of the worktree's `.git` entry.
// It reports false, having written nothing, wherever git's repair could do more or write otherwise.
// That covers a `.git` entry that does not name a git dir of this Repo's repository by an absolute path.
// It also covers a registration that is missing or relative, and a config that asks for relative worktree paths.
func (r *Repo) repairMovedWorktreeInProcess(path string) bool {
	worktree, err := dotgit.Read(path)
	if err != nil || worktree.GitDir == worktree.CommonDir {
		return false
	}
	// git's repair rewrites a relative gitdir line as absolute.
	if named, err := dotgit.ReadGitFile(filepath.Join(path, ".git")); err != nil || !filepath.IsAbs(named) {
		return false
	}
	if own, err := r.CommonDir(); err != nil || own != worktree.CommonDir {
		return false
	}
	listing, answered := r.configListingInProcess()
	if !answered || slices.ContainsFunc(listing, func(entry dotgit.ConfigEntry) bool { return entry.Key == relativeWorktreePathsKey }) {
		return false
	}
	registration := filepath.Join(worktree.GitDir, worktreeRegistrationFileName)
	current, err := os.ReadFile(registration)
	if err != nil || !filepath.IsAbs(strings.TrimSpace(string(current))) {
		return false
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	entry := filepath.ToSlash(filepath.Join(realPath, ".git")) + "\n"
	return os.WriteFile(registration, []byte(entry), 0o666) == nil
}
