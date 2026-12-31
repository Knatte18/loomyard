// blobread.go implements the in-process, read-only queries on a repository: files and directory listings at a revision,
// commit history and whether it holds a commit, one commit's message and changed paths, and the current branch's upstream.
// It also writes a revision's files out.

package gitrepo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// ErrPathNotAtRevision reports that a path is absent from a revision's tree.
var ErrPathNotAtRevision = errors.New("gitrepo: path not present at revision")

// FileAtRevision returns relPath's blob contents as stored in rev's tree.
// relPath is slash-separated and relative to the repository root.
// It returns ErrPathNotAtRevision when relPath is absent from that revision's tree.
// It returns ErrInvalidSHA when rev is not a valid hex object name.
func (r *Repo) FileAtRevision(rev, relPath string) ([]byte, error) {
	if !validSHA(rev) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]byte, error) {
		tree, err := treeForRev(repo, rev)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: resolve tree for %s: %w", rev, err)
		}

		entry, err := entryAtPath(repo, tree, relPath)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: find %s at %s: %w", relPath, rev, err)
		}
		if entry == nil || entry.Mode == filemode.Dir || entry.Mode == filemode.Submodule {
			return nil, ErrPathNotAtRevision
		}

		blob, err := repo.BlobObject(entry.Hash)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read %s at %s: %w", relPath, rev, err)
		}
		contents, err := object.NewFile(relPath, entry.Mode, blob).Contents()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read %s at %s: %w", relPath, rev, err)
		}
		return []byte(contents), nil
	})
}

// headContainsCommitterSlack is how far before the target's committer time a history walk stops.
const headContainsCommitterSlack = 24 * time.Hour

// HeadContains reports whether sha names HEAD's commit or one of its ancestors.
// An unborn HEAD, and a sha whose commit is absent from the local object store, report false with no error;
// an invalid sha is ErrInvalidSHA.
// A target absent from HEAD's history costs a bounded read.
// Clock skew can leave a descendant of the target more than 24 hours older than the target's committer time,
// and the answer can then be false for a commit that is in HEAD.
func (r *Repo) HeadContains(sha string) (bool, error) {
	if !validSHA(sha) {
		return false, ErrInvalidSHA
	}

	head, err := r.CurrentSHA()
	if errors.Is(err, ErrNoCommits) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return r.CommitContains(head, sha)
}

// CommitContains reports whether sha names the commit head or one of its ancestors.
// A sha whose commit is absent from the local object store reports false with no error;
// an invalid head or sha is ErrInvalidSHA.
// A target absent from head's history costs a bounded read.
// Clock skew can leave a descendant of the target more than 24 hours older than the target's committer time,
// and the answer can then be false for a commit that head holds.
func (r *Repo) CommitContains(head, sha string) (bool, error) {
	if !validSHA(head) || !validSHA(sha) {
		return false, ErrInvalidSHA
	}

	target, err := readGoGit(r, func(repo *git.Repository) (*object.Commit, error) {
		return commitByHash(repo, sha)
	})
	if err != nil {
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("gitrepo: resolve commit %s: %w", sha, err)
	}

	return readGoGit(r, func(repo *git.Repository) (bool, error) {
		commitIter, err := repo.Log(&git.LogOptions{From: plumbing.NewHash(head), Order: git.LogOrderCommitterTime})
		if err != nil {
			return false, fmt.Errorf("gitrepo: log from %s: %w", head, err)
		}
		oldestWalked := target.Committer.When.Add(-headContainsCommitterSlack)
		found := false
		err = commitIter.ForEach(func(commit *object.Commit) error {
			if commit.Hash == target.Hash {
				found = true
				return storer.ErrStop
			}
			if commit.Committer.When.Before(oldestWalked) {
				return storer.ErrStop
			}
			return nil
		})
		if err != nil {
			return false, fmt.Errorf("gitrepo: walk the history of %s: %w", head, err)
		}
		return found, nil
	})
}

// PathRevisions returns the SHAs of the commits that touched relPath, newest first.
// A limit above zero caps the result at that many SHAs; a limit of zero or less leaves it uncapped.
// A path with no history returns an empty slice and no error.
func (r *Repo) PathRevisions(relPath string, limit int) ([]string, error) {
	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		commitIter, err := repo.Log(&git.LogOptions{
			FileName: &relPath,
			Order:    git.LogOrderCommitterTime,
		})
		if err != nil {
			if errors.Is(err, plumbing.ErrReferenceNotFound) {
				// Unborn HEAD: no commits exist yet, so the path has no history.
				return nil, nil
			}
			return nil, fmt.Errorf("gitrepo: log for %s: %w", relPath, err)
		}

		var revisions []string
		err = commitIter.ForEach(func(commit *object.Commit) error {
			if limit > 0 && len(revisions) >= limit {
				return storer.ErrStop
			}
			revisions = append(revisions, commit.Hash.String())
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: iterate log for %s: %w", relPath, err)
		}
		return revisions, nil
	})
}

// FilesInDirAtRevision returns the names of the regular files directly in dir in rev's tree, sorted.
// dir is slash-separated and repo-relative;
// "" or "." names the root.
// An absent directory gives an empty result, not an error.
// An invalid rev returns ErrInvalidSHA.
func (r *Repo) FilesInDirAtRevision(rev, dir string) ([]string, error) {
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
			if entry.Mode.IsRegular() {
				names = append(names, entry.Name)
			}
		}
		sort.Strings(names)
		return names, nil
	})
}

// FilesUnderDirAtRevision returns the regular files in dir's whole subtree in rev's tree, sorted.
// Each is a slash path relative to dir.
// dir is slash-separated and repo-relative;
// "" or "." names the root.
// An absent directory gives an empty result, not an error.
// An invalid rev returns ErrInvalidSHA.
func (r *Repo) FilesUnderDirAtRevision(rev, dir string) ([]string, error) {
	if !validSHA(rev) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		tree, err := dirTreeAtRevision(repo, rev, dir)
		if err != nil || tree == nil {
			return nil, err
		}

		var names []string
		err = walkTreeEntries(repo, tree, "", func(entryPath string, entry object.TreeEntry) error {
			if entry.Mode.IsRegular() {
				names = append(names, entryPath)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: walk %s at %s: %w", dir, rev, err)
		}
		sort.Strings(names)
		return names, nil
	})
}

// TreeEntryKind names what a tree entry stores.
type TreeEntryKind string

// The kinds of a tree entry.
const (
	// TreeEntryFile is a regular file.
	TreeEntryFile TreeEntryKind = "file"
	// TreeEntryExecutable is a regular file with the executable bit set.
	TreeEntryExecutable TreeEntryKind = "executable"
	// TreeEntrySymlink is a symbolic link.
	TreeEntrySymlink TreeEntryKind = "symlink"
	// TreeEntrySubmodule is a submodule (gitlink) entry.
	TreeEntrySubmodule TreeEntryKind = "submodule"
)

// TreeEntry is one non-directory entry of a tree: its slash path relative to the directory read, and what it stores.
type TreeEntry struct {
	Path string
	Kind TreeEntryKind
}

// TreeEntriesUnderDirAtRevision returns every non-directory entry in dir's whole subtree in rev's tree, sorted by path.
// Symbolic links and submodules are listed with their kind.
// dir is slash-separated and repo-relative;
// "" or "." names the root.
// An absent directory gives an empty result, not an error.
// An invalid rev returns ErrInvalidSHA.
func (r *Repo) TreeEntriesUnderDirAtRevision(rev, dir string) ([]TreeEntry, error) {
	if !validSHA(rev) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]TreeEntry, error) {
		tree, err := dirTreeAtRevision(repo, rev, dir)
		if err != nil || tree == nil {
			return nil, err
		}

		var entries []TreeEntry
		err = walkTreeEntries(repo, tree, "", func(entryPath string, entry object.TreeEntry) error {
			if kind, ok := treeEntryKindOf(entry.Mode); ok {
				entries = append(entries, TreeEntry{Path: entryPath, Kind: kind})
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: walk %s at %s: %w", dir, rev, err)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
		return entries, nil
	})
}

// treeEntryKindOf maps a tree entry's mode to its kind;
// a directory has none.
func treeEntryKindOf(mode filemode.FileMode) (TreeEntryKind, bool) {
	switch mode {
	case filemode.Regular, filemode.Deprecated:
		return TreeEntryFile, true
	case filemode.Executable:
		return TreeEntryExecutable, true
	case filemode.Symlink:
		return TreeEntrySymlink, true
	case filemode.Submodule:
		return TreeEntrySubmodule, true
	}
	return "", false
}

// WriteTreeAtRevision writes every regular and executable file of rev's tree under dest.
// Each lands at its path below the tree's root.
// It reads the stored blobs, so the working tree's copies never reach dest.
// An executable file is written with mode 0o755 and any other with 0o644, and the directories are created.
// A symbolic link and a submodule are not written.
// It returns ErrInvalidSHA when rev is not a valid hex object name.
func (r *Repo) WriteTreeAtRevision(rev, dest string) error {
	if !validSHA(rev) {
		return ErrInvalidSHA
	}

	_, err := readGoGit(r, func(repo *git.Repository) (struct{}, error) {
		tree, err := treeForRev(repo, rev)
		if err != nil {
			return struct{}{}, fmt.Errorf("gitrepo: resolve tree for %s: %w", rev, err)
		}
		err = walkTreeEntries(repo, tree, "", func(entryPath string, entry object.TreeEntry) error {
			switch entry.Mode {
			case filemode.Regular, filemode.Deprecated, filemode.Executable:
				blob, err := repo.BlobObject(entry.Hash)
				if err != nil {
					return fmt.Errorf("read %s: %w", entryPath, err)
				}
				file := object.NewFile(entryPath, entry.Mode, blob)
				return writeBlobFile(file, filepath.Join(dest, filepath.FromSlash(entryPath)))
			}
			return nil
		})
		if err != nil {
			return struct{}{}, fmt.Errorf("gitrepo: write the tree of %s into %s: %w", rev, dest, err)
		}
		return struct{}{}, nil
	})
	return err
}

// writeBlobFile writes file's stored contents to target, creating its directory.
// An executable file gets mode 0o755 and any other 0o644.
func writeBlobFile(file *object.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if file.Mode == filemode.Executable {
		mode = 0o755
	}
	reader, err := file.Reader()
	if err != nil {
		return fmt.Errorf("open %s: %w", file.Name, err)
	}
	defer reader.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, reader); err != nil {
		out.Close()
		return fmt.Errorf("write %s: %w", file.Name, err)
	}
	return out.Close()
}

// SubjectCommit identifies a commit by its full SHA and committer time.
type SubjectCommit struct {
	SHA string

	Committed time.Time
}

// CommitsWithSubject returns every commit whose message's first line equals subject.
// It searches the history reachable from each local branch and tag.
// A commit reached from several refs is returned once, newest committer time first.
// No match is an empty slice and no error.
func (r *Repo) CommitsWithSubject(subject string) ([]SubjectCommit, error) {
	return readGoGit(r, func(repo *git.Repository) ([]SubjectCommit, error) {
		tips, err := branchAndTagCommits(repo)
		if err != nil {
			return nil, err
		}

		seen := map[plumbing.Hash]bool{}
		var found []SubjectCommit
		for _, tip := range tips {
			commitIter, err := repo.Log(&git.LogOptions{From: tip})
			if err != nil {
				return nil, fmt.Errorf("gitrepo: log from %s: %w", tip, err)
			}
			err = commitIter.ForEach(func(commit *object.Commit) error {
				if seen[commit.Hash] {
					return nil
				}
				seen[commit.Hash] = true
				first, _, _ := strings.Cut(commit.Message, "\n")
				if strings.TrimRight(first, "\r") == subject {
					found = append(found, SubjectCommit{SHA: commit.Hash.String(), Committed: commit.Committer.When})
				}
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("gitrepo: iterate log from %s: %w", tip, err)
			}
		}

		sort.Slice(found, func(i, j int) bool {
			if !found[i].Committed.Equal(found[j].Committed) {
				return found[i].Committed.After(found[j].Committed)
			}
			return found[i].SHA < found[j].SHA
		})
		return found, nil
	})
}

// branchAndTagCommits returns the commit each local branch and each tag points at.
// An annotated tag is peeled to the commit it names.
func branchAndTagCommits(repo *git.Repository) ([]plumbing.Hash, error) {
	var tips []plumbing.Hash
	collect := func(refs storer.ReferenceIter, peel bool) error {
		return refs.ForEach(func(ref *plumbing.Reference) error {
			hash := ref.Hash()
			if peel {
				if tag, err := repo.TagObject(hash); err == nil {
					commit, err := tag.Commit()
					if err != nil {
						// A tag naming a non-commit object reaches no commit history.
						return nil
					}
					hash = commit.Hash
				}
			}
			tips = append(tips, hash)
			return nil
		})
	}

	branches, err := repo.Branches()
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list branches: %w", err)
	}
	if err := collect(branches, false); err != nil {
		return nil, err
	}
	tags, err := repo.Tags()
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list tags: %w", err)
	}
	if err := collect(tags, true); err != nil {
		return nil, err
	}
	return tips, nil
}

// ErrNoUpstream reports that the current branch has no configured upstream, or that HEAD is detached.
var ErrNoUpstream = errors.New("gitrepo: no upstream configured")

// UpstreamSHA returns the SHA of the remote-tracking ref that the current branch's upstream names.
// The upstream comes from the branch.<name>.remote and branch.<name>.merge settings.
// A detached HEAD or a branch with no upstream returns ErrNoUpstream bare.
// A set upstream whose tracking ref is absent returns an error that also wraps ErrRefNotFound.
// It reads the ref as last fetched and never contacts the remote.
func (r *Repo) UpstreamSHA() (string, error) {
	return readGoGit(r, func(repo *git.Repository) (string, error) {
		head, err := repo.Head()
		if err != nil {
			if errors.Is(err, plumbing.ErrReferenceNotFound) {
				return "", ErrNoUpstream
			}
			return "", fmt.Errorf("gitrepo: read HEAD: %w", err)
		}
		if !head.Name().IsBranch() {
			return "", ErrNoUpstream
		}

		cfg, err := repo.Config()
		if err != nil {
			return "", fmt.Errorf("gitrepo: read config: %w", err)
		}
		branch, ok := cfg.Branches[head.Name().Short()]
		if !ok || branch.Remote == "" || branch.Merge == "" {
			return "", ErrNoUpstream
		}
		trackingRef, mapped := remoteTrackingRef(cfg, branch.Remote, branch.Merge)
		if !mapped {
			return "", ErrNoUpstream
		}

		tracking, err := repo.Reference(trackingRef, true)
		if err != nil {
			resolveErr := fmt.Errorf("gitrepo: resolve upstream %s: %w", trackingRef, err)
			if errors.Is(err, plumbing.ErrReferenceNotFound) {
				return "", absentUpstreamRefError{resolveErr}
			}
			return "", resolveErr
		}
		return tracking.Hash().String(), nil
	})
}

// absentUpstreamRefError is the error of an upstream whose remote-tracking ref is absent, as after a fetch pruned it.
// Its text is the wrapped error's, and it also satisfies errors.Is(err, ErrRefNotFound).
type absentUpstreamRefError struct {
	error
}

// Unwrap returns the underlying error and ErrRefNotFound.
func (e absentUpstreamRefError) Unwrap() []error {
	return []error{e.error, ErrRefNotFound}
}

// CommitDetail is one commit's full message and the repo-relative, slash-separated paths its tree changes.
type CommitDetail struct {
	Message string
	Paths   []string
}

// CommitDetail returns sha's full message and the sorted paths its tree changes against its first parent.
// For a root commit it returns every path in the tree.
// An invalid sha is ErrInvalidSHA.
func (r *Repo) CommitDetail(sha string) (CommitDetail, error) {
	if !validSHA(sha) {
		return CommitDetail{}, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) (CommitDetail, error) {
		commit, err := commitByHash(repo, sha)
		if err != nil {
			return CommitDetail{}, fmt.Errorf("gitrepo: resolve commit %s: %w", sha, err)
		}
		paths, err := changedPaths(repo, commit)
		if err != nil {
			return CommitDetail{}, err
		}
		return CommitDetail{Message: commit.Message, Paths: paths}, nil
	})
}

// changedPaths returns the sorted paths that commit's tree changes against its first parent.
// A deleted path counts as changed.
// For a root commit it returns every path in its tree.
func changedPaths(repo *git.Repository, commit *object.Commit) ([]string, error) {
	sha := commit.Hash.String()
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read tree of %s: %w", sha, err)
	}

	var paths []string
	if commit.NumParents() == 0 {
		err = walkTreeEntries(repo, tree, "", func(entryPath string, entry object.TreeEntry) error {
			if entry.Mode != filemode.Submodule {
				paths = append(paths, entryPath)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("gitrepo: list files of %s: %w", sha, err)
		}
	} else {
		parent, err := commit.Parent(0)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read first parent of %s: %w", sha, err)
		}
		parentTree, err := parent.Tree()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read tree of first parent of %s: %w", sha, err)
		}
		changes, err := parentTree.Diff(tree)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: diff %s against its first parent: %w", sha, err)
		}
		for _, change := range changes {
			name := change.To.Name
			if name == "" {
				name = change.From.Name
			}
			paths = append(paths, name)
		}
	}

	sort.Strings(paths)
	return paths, nil
}

// maxWalkedTreeDepth is how many directories deep a walk of a tree goes.
const maxWalkedTreeDepth = 1024

// walkTreeEntries calls visit with every non-directory entry in tree's whole subtree and its slash path under prefix.
// A directory that fails to load or lies too deep, an unsafe entry name or an error from visit ends the walk.
func walkTreeEntries(repo *git.Repository, tree *object.Tree, prefix string, visit func(entryPath string, entry object.TreeEntry) error) error {
	// A corrupt object store can hold a tree that contains itself.
	if strings.Count(prefix, "/") >= maxWalkedTreeDepth {
		return object.ErrMaxTreeDepth
	}
	for _, entry := range tree.Entries {
		// The lookup refuses a name unsafe as a path, such as "..".
		// It runs on a tree of this entry alone, since it can miss a name in a tree whose entries are out of order.
		alone := &object.Tree{Entries: []object.TreeEntry{entry}}
		if _, err := alone.FindEntry(entry.Name); err != nil {
			return err
		}
		entryPath := path.Join(prefix, entry.Name)
		if entry.Mode != filemode.Dir {
			if err := visit(entryPath, entry); err != nil {
				return err
			}
			continue
		}
		below, err := repo.TreeObject(entry.Hash)
		if err != nil {
			return fmt.Errorf("read directory %s: %w", entryPath, err)
		}
		if err := walkTreeEntries(repo, below, entryPath, visit); err != nil {
			return err
		}
	}
	return nil
}

// dirTreeAtRevision returns the tree of dir in rev's tree;
// "" or "." names the root.
// An absent directory is a nil tree and no error.
func dirTreeAtRevision(repo *git.Repository, rev, dir string) (*object.Tree, error) {
	tree, err := treeForRev(repo, rev)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: resolve tree for %s: %w", rev, err)
	}
	if dir == "" || dir == "." {
		return tree, nil
	}
	entry, err := entryAtPath(repo, tree, dir)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: find directory %s at %s: %w", dir, rev, err)
	}
	if entry == nil || entry.Mode != filemode.Dir {
		return nil, nil
	}
	below, err := repo.TreeObject(entry.Hash)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read directory %s at %s: %w", dir, rev, err)
	}
	return below, nil
}
