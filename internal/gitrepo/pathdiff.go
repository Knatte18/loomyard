// pathdiff.go reads, through go-git, a file's object id at a revision and the paths a commit changes under a prefix.
// Both compare object ids, so they load only the trees that lead to the path and those that differ.

package gitrepo

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// FileIDAtRevision returns the hex object name of relPath's blob in rev's tree, without reading the blob.
// Two revisions with one id hold the same contents.
// relPath is slash-separated and relative to the repository root.
// It returns ErrPathNotAtRevision when relPath names no file in that revision's tree.
// It returns ErrInvalidSHA when rev is not a valid hex object name.
func (r *Repo) FileIDAtRevision(rev, relPath string) (string, error) {
	if !validSHA(rev) {
		return "", ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) (string, error) {
		tree, err := treeForRev(repo, rev)
		if err != nil {
			return "", fmt.Errorf("gitrepo: resolve tree for %s: %w", rev, err)
		}
		entry, err := entryAtPath(repo, tree, relPath)
		if err != nil {
			return "", fmt.Errorf("gitrepo: find %s at %s: %w", relPath, rev, err)
		}
		if entry == nil || entry.Mode == filemode.Dir {
			return "", ErrPathNotAtRevision
		}
		return entry.Hash.String(), nil
	})
}

// entryAtPath returns the entry at the slash-separated relPath below tree, or nil when there is none.
func entryAtPath(repo *git.Repository, tree *object.Tree, relPath string) (*object.TreeEntry, error) {
	first, rest, nested := strings.Cut(relPath, "/")
	index := slices.IndexFunc(tree.Entries, func(entry object.TreeEntry) bool { return entry.Name == first })
	if index < 0 {
		return nil, nil
	}
	entry := &tree.Entries[index]
	if !nested {
		return entry, nil
	}
	if entry.Mode != filemode.Dir {
		return nil, nil
	}
	below, err := repo.TreeObject(entry.Hash)
	if err != nil {
		return nil, err
	}
	return entryAtPath(repo, below, rest)
}

// changedPathsUnder returns the sorted paths equal to or under prefix that commit changes against its first parent.
// A deleted path counts as changed, and for a root commit every path does.
func changedPathsUnder(repo *git.Repository, commit *object.Commit, prefix string) ([]string, error) {
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read tree of %s: %w", commit.Hash, err)
	}
	after, err := entryAtPath(repo, tree, prefix)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: find %s at %s: %w", prefix, commit.Hash, err)
	}
	var before *object.TreeEntry
	if commit.NumParents() > 0 {
		parent, err := commit.Parent(0)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read first parent of %s: %w", commit.Hash, err)
		}
		parentTree, err := parent.Tree()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read tree of first parent of %s: %w", commit.Hash, err)
		}
		if before, err = entryAtPath(repo, parentTree, prefix); err != nil {
			return nil, fmt.Errorf("gitrepo: find %s at the first parent of %s: %w", prefix, commit.Hash, err)
		}
	}

	paths, err := appendChanged(repo, nil, prefix, before, after)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: diff %s of %s against its first parent: %w", prefix, commit.Hash, err)
	}
	sort.Strings(paths)
	return paths, nil
}

// appendChanged appends to paths each file at or under at that differs between the entries before and after.
// A nil entry stands for a path that side lacks.
func appendChanged(repo *git.Repository, paths []string, at string, before, after *object.TreeEntry) ([]string, error) {
	if before != nil && after != nil && before.Hash == after.Hash && comparableMode(before.Mode) == comparableMode(after.Mode) {
		return paths, nil
	}
	if holdsFile(before) || holdsFile(after) {
		paths = append(paths, at)
	}
	old, err := childrenOf(repo, before)
	if err != nil {
		return nil, err
	}
	current, err := childrenOf(repo, after)
	if err != nil {
		return nil, err
	}
	for name, child := range current {
		if paths, err = appendChanged(repo, paths, path.Join(at, name), old[name], child); err != nil {
			return nil, err
		}
	}
	for name, child := range old {
		if current[name] != nil {
			continue
		}
		if paths, err = appendChanged(repo, paths, path.Join(at, name), child, nil); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// comparableMode returns mode with the retired group-writable file mode read as a regular file's.
func comparableMode(mode filemode.FileMode) filemode.FileMode {
	if mode == filemode.Deprecated {
		return filemode.Regular
	}
	return mode
}

// holdsFile reports whether entry is there and is no directory.
func holdsFile(entry *object.TreeEntry) bool {
	return entry != nil && entry.Mode != filemode.Dir
}

// childrenOf returns the entries directly in the directory entry by name, none when entry is absent or no directory.
func childrenOf(repo *git.Repository, entry *object.TreeEntry) (map[string]*object.TreeEntry, error) {
	if entry == nil || entry.Mode != filemode.Dir {
		return nil, nil
	}
	tree, err := repo.TreeObject(entry.Hash)
	if err != nil {
		return nil, err
	}
	children := make(map[string]*object.TreeEntry, len(tree.Entries))
	for i := range tree.Entries {
		children[tree.Entries[i].Name] = &tree.Entries[i]
	}
	return children, nil
}
