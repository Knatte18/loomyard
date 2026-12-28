// walk.go declares the walk over the files of a tier's tree that are not tool output,
// and the listing of the files git tracks that the walk judges them by.

package importimpact

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// skippedDirs are the directory names the walk never enters, beside the row's tool paths.
var skippedDirs = []string{".git", lymdirs.LymDirName, lymdirs.DotLymDirName, ".scratch"}

// TrackedFiles returns the set of a worktree's files that git tracks, by worktree-relative slash path.
type TrackedFiles func() (map[string]bool, error)

// TrackedIn returns the listing of the files the index of the repository at worktree holds, with the paths in also.
// The repository is read at the listing's first call, and once.
func TrackedIn(worktree string, also ...string) TrackedFiles {
	return sync.OnceValues(func() (map[string]bool, error) {
		files, err := gitrepo.New(worktree).Files(gitrepo.FileQuery{Tracked: true})
		if err != nil {
			return nil, err
		}
		tracked := make(map[string]bool, len(files)+len(also))
		for _, file := range slices.Concat(files, also) {
			tracked[file] = true
		}
		return tracked, nil
	})
}

// trackedWith returns the listing of tracked's files with the paths in also.
// tracked is called at the listing's calls alone, and the set it returns is left as it is.
func trackedWith(tracked TrackedFiles, also []string) TrackedFiles {
	return func() (map[string]bool, error) {
		files, err := tracked()
		if err != nil {
			return nil, err
		}
		all := make(map[string]bool, len(files)+len(also))
		maps.Copy(all, files)
		for _, file := range also {
			all[file] = true
		}
		return all, nil
	}
}

// WalkFiles calls visit with the absolute path of each file below dir that is not tool output.
// dir is relative to worktree.
// Below a directory row's tool paths name, only the files of tracked are visited, after every other file.
// tracked is called only when the tree holds such a directory.
// A directory every walk skips, such as `.git`, is passed over, and so is one dropsDir reports true for by absolute path.
func WalkFiles(worktree, dir string, row langtable.Row, tracked TrackedFiles, dropsDir func(dir string) bool, visit func(file string) error) error {
	root := filepath.Join(worktree, filepath.FromSlash(dir))
	holdsToolDir := false
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, walkErr error) error {
		switch {
		case walkErr != nil:
			return walkErr
		case !entry.IsDir():
			return visit(p)
		case p == root:
			return nil
		case slices.Contains(row.Files.ToolPaths, entry.Name()):
			holdsToolDir = true
			return filepath.SkipDir
		case slices.Contains(skippedDirs, entry.Name()) || dropsDir(p):
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil || !holdsToolDir {
		return err
	}
	files, err := tracked()
	if err != nil {
		return err
	}
	cleanDir := path.Clean(filepath.ToSlash(dir))
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		inDir, inside := relativeToDir(cleanDir, rel)
		if !inside || !isSourceInToolDir(root, inDir, row, dropsDir) {
			continue
		}
		file := filepath.Join(root, filepath.FromSlash(inDir))
		info, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.IsDir() {
			continue
		}
		if err := visit(file); err != nil {
			return err
		}
	}
	return nil
}

// isSourceInToolDir reports whether a tracked file lies below a directory row's tool paths name and in no skipped one.
// rel is the file's slash path from the absolute root.
func isSourceInToolDir(root, rel string, row langtable.Row, dropsDir func(dir string) bool) bool {
	dirs := strings.Split(rel, "/")
	dirs = dirs[:len(dirs)-1]
	if !slices.ContainsFunc(dirs, func(name string) bool { return slices.Contains(row.Files.ToolPaths, name) }) {
		return false
	}
	for i, name := range dirs {
		if slices.Contains(skippedDirs, name) || dropsDir(filepath.Join(root, filepath.FromSlash(strings.Join(dirs[:i+1], "/")))) {
			return false
		}
	}
	return true
}
