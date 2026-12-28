// worktree.go holds the read-only scans of the working tree and the index.
// They report the files with uncommitted changes, the untracked, non-ignored files
// and the top-level names the index tracks.

package gitrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5"
)

// WorktreeChangedFiles returns the repo-relative paths of every file with an uncommitted change, sorted:
// tracked-and-modified, staged, or untracked.
// A rename gives both of its paths.
// The files of an untracked nested repository are listed one by one.
// It leaves out what git ignores.
func (r *Repo) WorktreeChangedFiles() ([]string, error) {
	entries, err := r.Status(StatusQuery{Untracked: UntrackedAll})
	if err != nil {
		return nil, err
	}

	var files, untracked []string
	for _, entry := range entries {
		if entry.Untracked() {
			untracked = append(untracked, entry.Path)
			continue
		}
		files = append(files, entry.Path)
		// A copy leaves its source unchanged.
		if entry.Index == 'R' || entry.Worktree == 'R' {
			files = append(files, entry.From)
		}
	}
	untracked, err = r.expandNestedRepos(untracked)
	if err != nil {
		return nil, err
	}
	files = append(files, untracked...)
	slices.Sort(files)
	return slices.Compact(files), nil
}

// expandNestedRepos returns paths with each nested repository, a path ending in a slash, replaced by its files.
// It leaves out the files of a nested repository that the checkout's ignore rules ignore.
func (r *Repo) expandNestedRepos(paths []string) ([]string, error) {
	files := []string{}
	var nested []string
	for _, path := range paths {
		if !strings.HasSuffix(path, "/") {
			files = append(files, path)
			continue
		}
		inside, err := r.nestedRepoFiles(path)
		if err != nil {
			return nil, err
		}
		nested = append(nested, inside...)
	}
	// The nested repository's own listing applies none of this checkout's ignore rules.
	ignored, err := r.IgnoredPaths(nested, IgnoreQuery{})
	if err != nil {
		return nil, err
	}
	for _, path := range nested {
		if !slices.Contains(ignored, path) {
			files = append(files, path)
		}
	}
	return files, nil
}

// nestedRepoFiles returns the checkout-relative path of each file under dir that dir's own repository does not ignore.
// dir is checkout-relative and ends in a slash.
func (r *Repo) nestedRepoFiles(dir string) ([]string, error) {
	listed, err := New(filepath.Join(r.path, filepath.FromSlash(dir))).Files(FileQuery{Tracked: true, Untracked: true})
	if err != nil {
		return nil, err
	}
	var files []string
	for _, name := range listed {
		path := dir + strings.TrimSuffix(name, "/")
		// The index may still hold a file whose directory a symlink has replaced, which git refuses to judge.
		if r.liesBeyondSymlink(path) {
			continue
		}
		info, err := os.Lstat(filepath.Join(r.path, filepath.FromSlash(path)))
		// The index may still hold a deleted file, or one whose directory a file has replaced.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("gitrepo: inspect %s of %s: %w", path, r.path, err)
		}
		if !info.IsDir() {
			files = append(files, path)
			continue
		}
		// Only a directory with its own .git is a further repository;
		// git run inside an empty submodule directory lists that directory itself, without end.
		_, err = os.Lstat(filepath.Join(r.path, filepath.FromSlash(path), ".git"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("gitrepo: inspect %s of %s: %w", path, r.path, err)
		}
		inside, err := r.nestedRepoFiles(path + "/")
		if err != nil {
			return nil, err
		}
		files = append(files, inside...)
	}
	return files, nil
}

// liesBeyondSymlink reports whether a directory on the way to path, a checkout-relative path, is a symlink.
func (r *Repo) liesBeyondSymlink(path string) bool {
	for i, char := range path {
		if char != '/' {
			continue
		}
		info, err := os.Lstat(filepath.Join(r.path, filepath.FromSlash(path[:i])))
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// UntrackedFiles returns the repo-relative paths of every untracked, non-ignored file, sorted.
// The files of an untracked nested repository are listed one by one.
// A junctioned `_lym` or `.lym` listed in .git/info/exclude never appears.
// It returns an empty, never nil, slice when there are none.
func (r *Repo) UntrackedFiles() ([]string, error) {
	entries, err := r.Status(StatusQuery{Untracked: UntrackedAll})
	if err != nil {
		return nil, err
	}

	var untracked []string
	for _, entry := range entries {
		if entry.Untracked() {
			untracked = append(untracked, entry.Path)
		}
	}
	files, err := r.expandNestedRepos(untracked)
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// TrackedRootEntries returns, sorted and deduplicated, the first path segment of every entry of the repository's index.
// A root entry staged and never committed counts as tracked, and an untracked one does not.
// An absent index yields an empty, never nil, result.
func (r *Repo) TrackedRootEntries() ([]string, error) {
	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		idx, err := repo.Storer.Index()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read index: %w", err)
		}
		seen := map[string]bool{}
		entries := []string{}
		for _, entry := range idx.Entries {
			root, _, _ := strings.Cut(entry.Name, "/")
			if !seen[root] {
				seen[root] = true
				entries = append(entries, root)
			}
		}
		sort.Strings(entries)
		return entries, nil
	})
}
