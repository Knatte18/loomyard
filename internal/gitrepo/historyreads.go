// historyreads.go holds the go-git history reads: TagRefs, BranchRefs, Log and SubdirsAtRevision.
// They resolve state already on disk, which is go-git's side of the package's Client Boundary Invariant.
// No method calls r.run or r.runChecked.

package gitrepo

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// TagRef is a tag resolved to the commit it names.
type TagRef struct {
	// Name is the tag's short name.
	Name string

	// Commit is the full hex object name of the commit the tag names, an annotated tag peeled.
	Commit string

	// Committed is that commit's committer time.
	Committed time.Time
}

// TagRefs returns every tag whose short name starts with prefix, sorted by the commit's committer time and then by name.
// An annotated tag is peeled to its commit, and a tag that names no commit is skipped.
func (r *Repo) TagRefs(prefix string) ([]TagRef, error) {
	return readGoGit(r, func(repo *git.Repository) ([]TagRef, error) {
		tags, err := repo.Tags()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: list tags: %w", err)
		}

		var found []TagRef
		err = tags.ForEach(func(ref *plumbing.Reference) error {
			name := ref.Name().Short()
			if !strings.HasPrefix(name, prefix) {
				return nil
			}
			hash := ref.Hash()
			if tag, err := repo.TagObject(hash); err == nil {
				commit, err := tag.Commit()
				if err != nil {
					return nil
				}
				hash = commit.Hash
			}
			commit, err := repo.CommitObject(hash)
			if err != nil {
				return nil
			}
			found = append(found, TagRef{Name: name, Commit: commit.Hash.String(), Committed: commit.Committer.When})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: iterate tags: %w", err)
		}

		sort.Slice(found, func(i, j int) bool {
			if !found[i].Committed.Equal(found[j].Committed) {
				return found[i].Committed.Before(found[j].Committed)
			}
			return found[i].Name < found[j].Name
		})
		return found, nil
	})
}

// BranchRef is a local branch resolved to the commit at its tip.
type BranchRef struct {
	// Name is the branch's short name.
	Name string

	// Commit is the full hex object name of the commit the branch names.
	Commit string

	// Committed is that commit's committer time.
	Committed time.Time
}

// BranchRefs returns every local branch resolved to its tip commit, sorted by name.
// A branch whose tip is no commit is an error naming the branch, since a branch git wrote always names one.
func (r *Repo) BranchRefs() ([]BranchRef, error) {
	return readGoGit(r, func(repo *git.Repository) ([]BranchRef, error) {
		branches, err := repo.Branches()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: list branches: %w", err)
		}

		var found []BranchRef
		err = branches.ForEach(func(ref *plumbing.Reference) error {
			name := ref.Name().Short()
			commit, err := repo.CommitObject(ref.Hash())
			if err != nil {
				return fmt.Errorf("gitrepo: branch %q tip %s is no commit: %w", name, ref.Hash(), err)
			}
			found = append(found, BranchRef{Name: name, Commit: commit.Hash.String(), Committed: commit.Committer.When})
			return nil
		})
		if err != nil {
			return nil, err
		}

		sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
		return found, nil
	})
}

// LogQuery shapes a walk of a commit history.
type LogQuery struct {
	// FirstParent follows only each commit's first parent; without it the walk covers every parent in committer-time order.
	FirstParent bool

	// Since, when non-zero, excludes commits committed before it.
	// A first-parent walk stops at the first such commit, and a full walk skips them.
	Since time.Time

	// PathPrefix, when non-empty, keeps only the commits that change a slash-separated path equal to or under it.
	// A commit is compared with its first parent, and every path of a root commit counts as changed.
	// Each returned commit then lists those changed paths.
	PathPrefix string

	// Limit, when positive, caps the number of commits returned.
	Limit int

	// MessageFilter, when non-nil, keeps only the commits whose message it accepts.
	// With a Limit the walk ends at the last commit it keeps, so a search for the newest match reads no further back.
	MessageFilter func(message string) bool
}

// LogCommit is one commit from a walk of a commit history.
type LogCommit struct {
	SHA       string
	Parents   []string
	Tree      string
	Committed time.Time
	Message   string

	// Paths holds the sorted changed paths under the query's path prefix, a deleted path included.
	// It is nil when the query names no prefix.
	Paths []string
}

// Log walks the commits reachable from tip, newest first, as q shapes the walk.
// tip must be a valid hex object name, else ErrInvalidSHA.
func (r *Repo) Log(tip string, q LogQuery) ([]LogCommit, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]LogCommit, error) {
		start, err := commitByHash(repo, tip)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: resolve commit %s: %w", tip, err)
		}

		var commits []LogCommit
		visit := func(commit *object.Commit) error {
			entry, keep, err := logEntry(commit, q)
			if err != nil {
				return err
			}
			if !keep {
				return nil
			}
			commits = append(commits, entry)
			if q.Limit > 0 && len(commits) >= q.Limit {
				return storer.ErrStop
			}
			return nil
		}

		if q.FirstParent {
			for commit := start; ; {
				if !q.Since.IsZero() && commit.Committer.When.Before(q.Since) {
					break
				}
				if err := visit(commit); err != nil {
					if errors.Is(err, storer.ErrStop) {
						break
					}
					return nil, err
				}
				if commit.NumParents() == 0 {
					break
				}
				if commit, err = commit.Parent(0); err != nil {
					return nil, fmt.Errorf("gitrepo: read first parent: %w", err)
				}
			}
			return commits, nil
		}

		commitIter, err := repo.Log(&git.LogOptions{From: start.Hash, Order: git.LogOrderCommitterTime})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: log from %s: %w", tip, err)
		}
		err = commitIter.ForEach(func(commit *object.Commit) error {
			if !q.Since.IsZero() && commit.Committer.When.Before(q.Since) {
				return nil
			}
			return visit(commit)
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: walk history from %s: %w", tip, err)
		}
		return commits, nil
	})
}

// logEntry builds the LogCommit for commit and reports whether q keeps it.
func logEntry(commit *object.Commit, q LogQuery) (LogCommit, bool, error) {
	if q.MessageFilter != nil && !q.MessageFilter(commit.Message) {
		return LogCommit{}, false, nil
	}
	entry := LogCommit{
		SHA:       commit.Hash.String(),
		Tree:      commit.TreeHash.String(),
		Committed: commit.Committer.When,
		Message:   commit.Message,
	}
	for _, parent := range commit.ParentHashes {
		entry.Parents = append(entry.Parents, parent.String())
	}
	if q.PathPrefix == "" {
		return entry, true, nil
	}

	changed, err := changedPaths(commit)
	if err != nil {
		return LogCommit{}, false, err
	}
	for _, path := range changed {
		if path == q.PathPrefix || strings.HasPrefix(path, q.PathPrefix+"/") {
			entry.Paths = append(entry.Paths, path)
		}
	}
	return entry, len(entry.Paths) > 0, nil
}

// SubdirsAtRevision returns the names of the directories directly in dir in rev's tree, sorted.
// dir is slash-separated and repo-relative; "" or "." names the root.
// An absent directory is an empty result, not an error; an invalid rev is ErrInvalidSHA.
func (r *Repo) SubdirsAtRevision(rev, dir string) ([]string, error) {
	if !validSHA(rev) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		tree, err := dirTreeAtRevision(repo, rev, dir)
		if err != nil || tree == nil {
			return nil, err
		}

		var names []string
		for _, entry := range tree.Entries {
			if entry.Mode == filemode.Dir {
				names = append(names, entry.Name)
			}
		}
		sort.Strings(names)
		return names, nil
	})
}
