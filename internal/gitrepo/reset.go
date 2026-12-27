// reset.go implements the hard and keeping resets of a checkout to a commit.
// It also implements the unstaging of paths and the test for a reset refused over a local change.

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
// that refusal is a wrapped *gitexec.GitError, which holds git's message.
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
// Any other failure of the reset, such as a held index lock, is not a refusal.
func IsLocalChangeRefusal(err error) bool {
	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) {
		return false
	}
	stderr := strings.ToLower(gitErr.Stderr)
	return strings.Contains(stderr, "not uptodate") || strings.Contains(stderr, "would be overwritten")
}
