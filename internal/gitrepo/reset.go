// reset.go implements the operations that move a checkout's HEAD onto a given commit.
// ResetHard points HEAD, the index and the working tree at a commit exactly.
// It discards any local commits or uncommitted changes past that commit.
// ResetKeep moves HEAD and the index and carries uncommitted changes across.
// IsLocalChangeRefusal reports whether err is the refusal over a local change, not another failure.
// CherryPick replays one commit onto HEAD, and CherryPickAbort abandons a cherry-pick in progress.
// UnstagePaths puts the index entries of named paths back to HEAD's.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// ResetHard resets HEAD, index, and working tree to sha via `git reset --hard`.
// sha must be a valid hex object name, or ErrInvalidSHA is returned.
func (r *Repo) ResetHard(sha string) error {
	if !validSHA(sha) {
		return ErrInvalidSHA
	}

	_, err := r.runChecked("reset", "--hard", sha)
	if err != nil {
		return fmt.Errorf("gitrepo: reset --hard %s in %s: %w", sha, r.path, err)
	}
	return nil
}

// ResetKeep moves HEAD and the index to sha via `git reset --keep`, carrying every uncommitted change across.
// It refuses, with nothing changed, when an uncommitted change sits in a path that differs between HEAD and sha;
// that refusal is the checked *gitexec.GitError, wrapped, so a caller can surface git's message.
// sha must be a valid hex object name, or ErrInvalidSHA is returned.
func (r *Repo) ResetKeep(sha string) error {
	if !validSHA(sha) {
		return ErrInvalidSHA
	}

	_, err := r.runChecked("reset", "--keep", sha)
	if err != nil {
		return fmt.Errorf("gitrepo: reset --keep %s in %s: %w", sha, r.path, err)
	}
	return nil
}

// UnstagePaths puts the index entries of files back to HEAD's via `git reset`, leaving the working tree as it is.
// A path HEAD does not hold leaves the index.
// files must be plain paths relative to the checkout root.
func (r *Repo) UnstagePaths(files []string) error {
	if len(files) == 0 {
		return nil
	}
	if _, err := r.runChecked(append([]string{"reset", "-q", "HEAD", "--"}, files...)...); err != nil {
		return fmt.Errorf("gitrepo: reset the index of %s in %s: %w", strings.Join(files, ", "), r.path, err)
	}
	return nil
}

// IsLocalChangeRefusal reports whether err is the refusal `reset --keep` raises over an uncommitted change.
// It is a checked *gitexec.GitError whose stderr says an entry is not up to date or a local change would be overwritten.
// Any other failure of the reset, such as a held index lock, is not a refusal.
func IsLocalChangeRefusal(err error) bool {
	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) {
		return false
	}
	stderr := strings.ToLower(gitErr.Stderr)
	return strings.Contains(stderr, "not uptodate") || strings.Contains(stderr, "would be overwritten")
}

// CherryPick applies sha's change onto HEAD via `git cherry-pick`.
// A commit whose change the branch already carries is skipped with HEAD unmoved, as `pull --rebase` drops it.
// A commit that is empty from the start is refused with an error naming it,
// and the cherry-pick is left in progress for CherryPickAbort.
// sha must be a valid hex object name, or ErrInvalidSHA is returned.
// A conflict or any other failed pick returns the wrapped *gitexec.GitError.
// It leaves the cherry-pick in progress, when one started, for CherryPickAbort.
func (r *Repo) CherryPick(sha string) error {
	if !validSHA(sha) {
		return ErrInvalidSHA
	}

	_, pickErr := r.runChecked("cherry-pick", sha)
	if pickErr == nil {
		return nil
	}
	wrapped := fmt.Errorf("gitrepo: cherry-pick %s in %s: %w", sha, r.path, pickErr)

	// A pick stops empty when a cherry-pick is in progress, nothing is unmerged and the index equals HEAD.
	var gitErr *gitexec.GitError
	_, err := r.runChecked("rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD")
	switch {
	case err == nil:
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return wrapped
	default:
		return fmt.Errorf("gitrepo: rev-parse --verify --quiet CHERRY_PICK_HEAD in %s: %w", r.path, err)
	}

	unmerged, err := r.runChecked("ls-files", "--unmerged")
	if err != nil {
		return fmt.Errorf("gitrepo: ls-files --unmerged in %s: %w", r.path, err)
	}
	if strings.TrimSpace(unmerged) != "" {
		return wrapped
	}

	_, err = r.runChecked("diff", "--cached", "--quiet", "--ignore-submodules=none", "HEAD")
	switch {
	case err == nil:
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return wrapped
	default:
		return fmt.Errorf("gitrepo: diff --cached --quiet HEAD in %s: %w", r.path, err)
	}

	_, err = r.runChecked("diff-tree", "--quiet", "--root", sha)
	switch {
	case err == nil:
		return fmt.Errorf("gitrepo: cherry-pick %s in %s: the commit is empty from the start", sha, r.path)
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		// The commit has a change HEAD already carries.
		if _, err := r.runChecked("cherry-pick", "--skip"); err != nil {
			return fmt.Errorf("gitrepo: cherry-pick --skip %s in %s: %w", sha, r.path, err)
		}
		return nil
	default:
		return fmt.Errorf("gitrepo: diff-tree --quiet --root %s in %s: %w", sha, r.path, err)
	}
}

// CherryPickAbort abandons a cherry-pick in progress via `git cherry-pick --abort`.
// It restores HEAD and the working tree.
// With no cherry-pick in progress it succeeds.
func (r *Repo) CherryPickAbort() error {
	_, err := r.runChecked("cherry-pick", "--abort")
	if err == nil {
		return nil
	}

	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && strings.Contains(strings.ToLower(gitErr.Stderr), "no cherry-pick or revert in progress") {
		return nil
	}
	return fmt.Errorf("gitrepo: cherry-pick --abort in %s: %w", r.path, err)
}
