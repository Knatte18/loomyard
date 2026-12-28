// modules.go finds the modules of a Go worktree, whose go.sum files name dependencies of their own,
// and the nested modules a go.mod builds with.

package farmcaller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// goModName is the base name of the file that declares a Go module.
const goModName = "go.mod"

// skippedModuleDirNames are the directories a search for a worktree's modules does not enter.
// They hold fixtures and copies of other code, whose go.sum files no build of the worktree reads.
var skippedModuleDirNames = []string{"node_modules", "testdata", "vendor"}

// worktreeModuleDirs returns the directories of the Go modules of the worktree at root, each once.
// They are slash paths relative to root: root itself, with or without a go.mod, and then the others, sorted.
// A directory it may not read is left out.
func worktreeModuleDirs(root string) ([]string, error) {
	// A module the root's go.mod replaces another with is built wherever it lies.
	nested, err := NestedModules(root)
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadableDir(root, file, entry, err)
		}
		if entry.IsDir() {
			if file != root && (strings.HasPrefix(entry.Name(), ".") || slices.Contains(skippedModuleDirNames, entry.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(file)
		if entry.Name() != goModName || dir == filepath.Clean(root) {
			return nil
		}
		relative, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		nested = append(nested, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(nested)
	return append([]string{"."}, slices.Compact(nested)...), nil
}

// NestedModules returns the directories inside moduleDir that its go.mod replaces a module with and that hold a go.mod.
// They are sorted slash paths relative to moduleDir.
// A moduleDir with no go.mod has none.
func NestedModules(moduleDir string) ([]string, error) {
	goModPath := filepath.Join(moduleDir, goModName)
	data, err := os.ReadFile(goModPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, err := modfile.Parse(goModPath, data, nil)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", goModPath, err)
	}
	absolute, err := filepath.Abs(moduleDir)
	if err != nil {
		return nil, err
	}
	var nested []string
	for _, replace := range file.Replace {
		if !modfile.IsDirectoryPath(replace.New.Path) {
			continue
		}
		target := filepath.FromSlash(replace.New.Path)
		if !filepath.IsAbs(target) {
			target = filepath.Join(absolute, target)
		}
		relative, err := filepath.Rel(absolute, target)
		if err != nil || relative == "." || !filepath.IsLocal(relative) {
			continue
		}
		if _, err := os.Stat(filepath.Join(target, goModName)); err != nil {
			continue
		}
		nested = append(nested, filepath.ToSlash(relative))
	}
	slices.Sort(nested)
	return slices.Compact(nested), nil
}
