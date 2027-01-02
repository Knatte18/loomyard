// packages.go finds the packages that hold a changed Go file, and the module each belongs to.

package golint

import (
	"context"
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// changedPackages maps each module to its package directories that hold a Go file changed since base.
// A module is its worktree-relative directory, and its packages are relative to it, sorted.
// A file that is deleted, that the go command ignores or that lies in no module counts for nothing.
func changedPackages(ctx context.Context, worktree, base string) (map[string][]string, error) {
	changed, err := impactset.ChangedPaths(ctx, worktree, base)
	if err != nil {
		return nil, err
	}
	packages := map[string][]string{}
	for _, rel := range changed {
		if path.Ext(rel) != ".go" || inIgnoredDir(rel) {
			continue
		}
		dir := path.Dir(rel)
		built, err := build.Default.MatchFile(filepath.Join(worktree, filepath.FromSlash(dir)), path.Base(rel))
		// ENOTDIR is a deleted file whose directory's name a file has taken.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("golint: read the build constraint of %s: %w", rel, err)
		}
		module, found := moduleOf(worktree, dir)
		if !built || !found {
			continue
		}
		below := dir
		if module != "." {
			below = strings.TrimPrefix(strings.TrimPrefix(dir, module), "/")
		}
		packages[module] = append(packages[module], below)
	}
	for module, dirs := range packages {
		slices.Sort(dirs)
		packages[module] = slices.Compact(dirs)
	}
	return packages, nil
}

// inIgnoredDir reports whether a directory of the slash-separated path rel is one that the go command skips.
func inIgnoredDir(rel string) bool {
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool {
		return dir == "testdata" || strings.HasPrefix(dir, "_") || len(dir) > 1 && dir[0] == '.'
	})
}

// moduleOf returns the nearest directory at or above dir that holds a go.mod, both worktree-relative.
// It reports false when no directory up to the worktree's root holds one.
func moduleOf(worktree, dir string) (string, bool) {
	for {
		if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(dir), "go.mod")); err == nil {
			return dir, true
		}
		if dir == "." {
			return "", false
		}
		dir = path.Dir(dir)
	}
}
