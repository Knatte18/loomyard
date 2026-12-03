// treepack.go carries the tree of a checkout's commit to a store of tree objects elsewhere, with no commit or history.
// The checkout packs the objects of the tree that the store lacks, and lists the worktree's files that differ from it.
// The store takes such a pack and checks a tree it holds out into a directory.

package gitrepo

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// HeadTree returns the name of the tree of the checkout's HEAD commit.
func (r *Repo) HeadTree() (string, error) {
	return r.RefTree("HEAD")
}

// PresentTrees returns, in their order, the names of those of trees that the repository holds as tree objects.
// A name that is no full object name, or names another kind of object, is left out.
func (r *Repo) PresentTrees(trees []string) ([]string, error) {
	var present []string
	for _, name := range trees {
		if len(name) != hex.EncodedLen(len(plumbing.ZeroHash)) || !validSHA(name) || slices.Contains(present, name) {
			continue
		}
		_, err := readGoGit(r, func(repo *git.Repository) (*object.Tree, error) {
			return repo.TreeObject(plumbing.NewHash(name))
		})
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read tree %s in %s: %w", name, r.path, err)
		}
		present = append(present, name)
	}
	return present, nil
}

// TreePack returns a pack of the objects of tree that none of held reaches.
// A store holding every object of held lacks only those objects to hold tree.
// Every name in held must name a tree the repository holds.
// It returns nil when held reaches every object of tree.
func (r *Repo) TreePack(tree string, held []string) ([]byte, error) {
	args := []string{"rev-list", "--objects", tree}
	if len(held) > 0 {
		args = append(append(args, "--not"), held...)
	}
	objects, err := r.runChecked(args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git rev-list --objects %s: %w", tree, err)
	}
	if strings.TrimSpace(objects) == "" {
		return nil, nil
	}
	pack, err := r.runCheckedStdin(objects, "pack-objects", "--stdout")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git pack-objects: %w", err)
	}
	return []byte(pack), nil
}

// Modes a tree gives its entries.
const (
	gitlinkMode    = "160000"
	symlinkMode    = "120000"
	executableMode = "100755"
)

// treeEntry is a file of a tree: its mode and the name of its blob.
type treeEntry struct {
	mode, blob string
}

// WorktreeChanges returns the slash paths whose worktree files differ from tree,
// and those tree holds that the worktree lacks.
// A file differs when its raw bytes, its kind (file or symlink) or its executable bit differ from the tree's entry.
// The index flags and the repository's conversions do not matter.
// The executable bit counts only while core.fileMode is on.
// changed holds every such path, and every file the index or git's untracked listing names that tree lacks.
// removed holds every path tree holds that the worktree lacks as a file or symlink.
// A submodule's changes are left out of both.
func (r *Repo) WorktreeChanges(tree string) (changed, removed []string, err error) {
	entries, paths, err := r.treeFiles(tree)
	if err != nil {
		return nil, nil, err
	}
	trustExecutableBit, err := r.trustsExecutableBit()
	if err != nil {
		return nil, nil, err
	}
	var hashed []string
	for _, path := range paths {
		entry := entries[path]
		info, present, err := r.worktreeFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("gitrepo: read %s in %s: %w", path, r.path, err)
		}
		isLink := info != nil && info.Mode()&fs.ModeSymlink != 0
		switch {
		case !present:
			removed = append(removed, path)
		case isLink != (entry.mode == symlinkMode):
			changed = append(changed, path)
		case isLink:
			target, err := os.Readlink(filepath.Join(r.path, filepath.FromSlash(path)))
			if err != nil {
				return nil, nil, fmt.Errorf("gitrepo: read link %s in %s: %w", path, r.path, err)
			}
			blob, err := r.runCheckedStdin(target, "hash-object", "--no-filters", "--stdin")
			if err != nil {
				return nil, nil, fmt.Errorf("gitrepo: git hash-object of link %s: %w", path, err)
			}
			if strings.TrimSpace(blob) != entry.blob {
				changed = append(changed, path)
			}
		case trustExecutableBit && (entry.mode == executableMode) != (info.Mode()&0o111 != 0) || !listableByLine(path):
			changed = append(changed, path)
		default:
			hashed = append(hashed, path)
		}
	}
	if len(hashed) > 0 {
		output, err := r.runCheckedStdin(strings.Join(hashed, "\n")+"\n", "hash-object", "--no-filters", "--stdin-paths")
		if err != nil {
			return nil, nil, fmt.Errorf("gitrepo: git hash-object --stdin-paths: %w", err)
		}
		blobs := strings.Fields(output)
		if len(blobs) != len(hashed) {
			return nil, nil, fmt.Errorf("gitrepo: git hash-object --stdin-paths named %d blobs for %d files", len(blobs), len(hashed))
		}
		for i, path := range hashed {
			if blobs[i] != entries[path].blob {
				changed = append(changed, path)
			}
		}
	}

	listing, err := r.runChecked("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, fmt.Errorf("gitrepo: git ls-files: %w", err)
	}
	for _, path := range strings.Split(listing, "\x00") {
		if _, inTree := entries[path]; inTree || path == "" {
			continue
		}
		_, present, err := r.worktreeFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("gitrepo: read %s in %s: %w", path, r.path, err)
		}
		if present {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return slices.Compact(changed), removed, nil
}

// treeFiles returns the files of tree by slash path, and their paths in tree order.
// A submodule's commit is left out.
func (r *Repo) treeFiles(tree string) (map[string]treeEntry, []string, error) {
	listing, err := r.runChecked("ls-tree", "-r", "-z", tree)
	if err != nil {
		return nil, nil, fmt.Errorf("gitrepo: git ls-tree %s: %w", tree, err)
	}
	entries := map[string]treeEntry{}
	var paths []string
	for _, record := range strings.Split(listing, "\x00") {
		if record == "" {
			continue
		}
		meta, path, found := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 {
			return nil, nil, fmt.Errorf("gitrepo: git ls-tree %s listed the unreadable entry %q", tree, record)
		}
		if fields[0] == gitlinkMode {
			continue
		}
		entries[path] = treeEntry{mode: fields[0], blob: fields[2]}
		paths = append(paths, path)
	}
	return entries, paths, nil
}

// worktreeFile returns the worktree's file or symlink at the slash path, and whether it holds one there.
// A path behind a symlinked directory, a directory and any other kind of file count as absent.
func (r *Repo) worktreeFile(path string) (fs.FileInfo, bool, error) {
	linked, err := behindSymlink(r.path, path)
	if err != nil || linked {
		return nil, false, err
	}
	info, err := os.Lstat(filepath.Join(r.path, filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&fs.ModeSymlink == 0 && !info.Mode().IsRegular() {
		return nil, false, nil
	}
	return info, true, nil
}

// trustsExecutableBit reports whether the worktree's executable bits mean something.
// They do not on a filesystem that gives every file one, where core.fileMode is off.
func (r *Repo) trustsExecutableBit() (bool, error) {
	value, found, err := r.Config("core.fileMode")
	if err != nil {
		return false, err
	}
	return !found || !slices.Contains([]string{"false", "no", "off", "0"}, strings.ToLower(value)), nil
}

// listableByLine reports whether git reads path back unchanged from a line of `hash-object --stdin-paths`.
// That mode reads one path per line and unquotes a line that opens with a double quote.
func listableByLine(path string) bool {
	return !strings.ContainsAny(path, "\n\r") && !strings.HasPrefix(path, `"`)
}

// TakePack keeps the objects of pack in the repository.
func (r *Repo) TakePack(pack []byte) error {
	if _, err := r.runCheckedStdin(string(pack), "index-pack", "--stdin"); err != nil {
		return fmt.Errorf("gitrepo: git index-pack: %w", err)
	}
	return nil
}

// CheckOutTree writes the files of tree, which the repository holds, into dir, an empty directory.
// Each file lands under its path in tree.
// A regular file keeps its executable bit, and a symlink is made a symlink.
// indexFile is where the checkout keeps its index, which is removed before it returns.
func (r *Repo) CheckOutTree(tree, dir, indexFile string) (err error) {
	env := []string{"GIT_WORK_TREE=" + dir, "GIT_INDEX_FILE=" + indexFile}
	defer func() {
		if removeErr := os.Remove(indexFile); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("gitrepo: remove the checkout's index: %w", removeErr))
		}
	}()
	if _, err := r.runCheckedEnv(env, "read-tree", tree); err != nil {
		return fmt.Errorf("gitrepo: git read-tree %s: %w", tree, err)
	}
	if _, err := r.runCheckedEnv(env, "checkout-index", "--all", "--force"); err != nil {
		return fmt.Errorf("gitrepo: git checkout-index: %w", err)
	}
	return nil
}
