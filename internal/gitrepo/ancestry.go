// ancestry.go implements the reachability queries that rebase detection and the nearest-older anchor walk need.
// Object existence does not show reachability.
// A commit's object can stay in the store after a rebase walks it off history.
// IsAncestor walks a short history in process and asks git about a long one.
// The reads that list or count commits run git, and MergeBase reads the object store through go-git.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-git/go-git/v5"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// sameFullSHA reports whether a and b are one full-length hex object name, compared without regard to case.
func sameFullSHA(a, b string) bool {
	return (len(a) == 40 || len(a) == 64) && strings.EqualFold(a, b)
}

// requireCommit returns an error naming sha when the object store holds no commit for it.
// It reads the store through go-git and never runs git.
func (r *Repo) requireCommit(sha string) error {
	_, err := readGoGit(r, func(repo *git.Repository) (struct{}, error) {
		_, err := commitByHash(repo, sha)
		return struct{}{}, err
	})
	if err != nil {
		return fmt.Errorf("gitrepo: resolve commit %s in %s: %w", sha, r.path, err)
	}
	return nil
}

// IsAncestor reports whether sha is an ancestor of ref, as `git merge-base --is-ancestor` answers it.
// A commit that is not an ancestor gives false with a nil error; any other git failure is an error.
// sha and ref are validated before reaching git, returning ErrInvalidSHA.
// A ref that is the full hex name of sha itself answers true without running git when that commit exists.
// It answers in process when sha is a full hex name and ref is a full hex name, HEAD or a full ref name.
// The answer also needs sha to lie within a few hundred commits of ref.
// It further needs a repository with no replace ref or grafts file.
// git answers every other question.
func (r *Repo) IsAncestor(sha, ref string) (bool, error) {
	if !validSHA(sha) {
		return false, ErrInvalidSHA
	}
	if strings.HasPrefix(ref, "-") {
		return false, ErrInvalidSHA
	}
	if sameFullSHA(sha, ref) && r.requireCommit(sha) == nil {
		return true, nil
	}
	if reachable, answered := r.reachesInProcess(ref, sha); answered {
		return reachable, nil
	}

	_, err := r.runChecked("merge-base", "--is-ancestor", sha, ref)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return false, nil
	default:
		return false, fmt.Errorf("gitrepo: merge-base --is-ancestor %s %s in %s: %w", sha, ref, r.path, err)
	}
}

// AncestorSHAs returns the SHAs of every commit reachable from tip, tip included, with one `git rev-list`.
// It answers which of many commits tip holds in one read instead of one IsAncestor run each.
// tip is validated before reaching git, returning ErrInvalidSHA; an object git does not know is an error naming it.
func (r *Repo) AncestorSHAs(tip string) ([]string, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	stdout, err := r.runChecked("rev-list", tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: rev-list %s in %s: %w", tip, r.path, err)
	}
	return strings.Fields(stdout), nil
}

// MergeBase returns the SHA of the best common ancestor of the commits a and b.
// a and b are validated before the object store is read, returning ErrInvalidSHA;
// an object the store does not know, and two commits with no common ancestor, are errors naming both.
// It reads the object store through go-git and never runs git.
func (r *Repo) MergeBase(a, b string) (string, error) {
	if !validSHA(a) || !validSHA(b) {
		return "", ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) (string, error) {
		first, err := commitByHash(repo, a)
		if err != nil {
			return "", fmt.Errorf("gitrepo: resolve commit %s in %s: %w", a, r.path, err)
		}
		second, err := commitByHash(repo, b)
		if err != nil {
			return "", fmt.Errorf("gitrepo: resolve commit %s in %s: %w", b, r.path, err)
		}
		bases, err := first.MergeBase(second)
		if err != nil {
			return "", fmt.Errorf("gitrepo: merge base of %s and %s in %s: %w", a, b, r.path, err)
		}
		if len(bases) == 0 {
			return "", fmt.Errorf("gitrepo: %s and %s in %s have no common ancestor", a, b, r.path)
		}
		return bases[0].Hash.String(), nil
	})
}

// AheadBehind is the count of commits on each side of a pair of commits.
type AheadBehind struct {
	// Ahead counts the commits reachable from the first commit of the pair and not from the second.
	Ahead int

	// Behind counts the commits reachable from the second commit of the pair and not from the first.
	// It is 0 exactly when the second commit is an ancestor of the first.
	Behind int
}

// AheadBehind counts the commits that separate a and b with one `git rev-list --left-right --count a...b`.
// a and b may be any revision git resolves, such as a SHA, a full ref name, HEAD or `@{u}`.
// A revision starting with a dash is ErrInvalidSHA, and one git cannot resolve is an error naming both.
func (r *Repo) AheadBehind(a, b string) (AheadBehind, error) {
	if strings.HasPrefix(a, "-") || strings.HasPrefix(b, "-") {
		return AheadBehind{}, ErrInvalidSHA
	}

	stdout, err := r.runChecked("rev-list", "--left-right", "--count", a+"..."+b, "--")
	if err != nil {
		return AheadBehind{}, fmt.Errorf("gitrepo: rev-list --left-right --count %s...%s in %s: %w", a, b, r.path, err)
	}
	var counts AheadBehind
	if _, err := fmt.Sscanf(stdout, "%d\t%d", &counts.Ahead, &counts.Behind); err != nil {
		return AheadBehind{}, fmt.Errorf("gitrepo: parse rev-list --left-right --count output %q in %s: %w", stdout, r.path, err)
	}
	return counts, nil
}

// FirstParentsNotIn maps each commit reachable from tip and not from base to its first parent, empty for a root commit.
// One git run reads them all, however many there are.
// tip and base are validated before reaching git, returning ErrInvalidSHA.
// When they are one full hex name, the map is empty and no git runs; a commit the store does not know is an error.
func (r *Repo) FirstParentsNotIn(tip, base string) (map[string]string, error) {
	if !validSHA(tip) || !validSHA(base) {
		return nil, ErrInvalidSHA
	}
	if sameFullSHA(tip, base) {
		if err := r.requireCommit(tip); err != nil {
			return nil, err
		}
		return map[string]string{}, nil
	}

	stdout, err := r.runChecked("rev-list", "--parents", base+".."+tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: rev-list --parents %s..%s in %s: %w", base, tip, r.path, err)
	}
	parents := map[string]string{}
	for _, line := range strings.Split(stdout, "\n") {
		// A line is the commit followed by its parents.
		switch fields := strings.Fields(line); len(fields) {
		case 0:
		case 1:
			parents[fields[0]] = ""
		default:
			parents[fields[0]] = fields[1]
		}
	}
	return parents, nil
}

// CommitsNotIn returns the SHAs of the commits reachable from tip and not from base, newest first.
// An empty slice means tip adds nothing over base.
// tip and base are validated before reaching git, returning ErrInvalidSHA;
// an object git does not know is an error naming it.
// When tip and base are one full hex name, the answer is empty and no git runs.
func (r *Repo) CommitsNotIn(tip, base string) ([]string, error) {
	if !validSHA(tip) || !validSHA(base) {
		return nil, ErrInvalidSHA
	}
	if sameFullSHA(tip, base) {
		if err := r.requireCommit(tip); err != nil {
			return nil, err
		}
		return []string{}, nil
	}

	stdout, err := r.runChecked("rev-list", base+".."+tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: rev-list %s..%s in %s: %w", base, tip, r.path, err)
	}
	return strings.Fields(stdout), nil
}
