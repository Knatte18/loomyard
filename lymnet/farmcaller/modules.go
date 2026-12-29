// modules.go finds the modules of a Go worktree, each with a go.sum of its own, and the nested ones a go.mod builds with.
// It also finds a module that a run takes from outside the worktree.

package farmcaller

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

const (
	// goModName is the base name of the file that declares a Go module.
	goModName = "go.mod"
	// goWorkName is the base name of the file that joins Go modules into a workspace.
	goWorkName = "go.work"
)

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

// moduleDirectory is a directory that a go.mod or go.work takes a module from.
type moduleDirectory struct {
	// module is the path of the module the directory replaces, empty for a directory a go.work uses.
	module string
	dir    string
}

// checkModuleDirectories returns an error naming a module that commands build from outside the worktree at root.
// The go.mod and the go.work that hold for a command, and the go.mod of each module that go.work uses, name them.
// A module replaced with such a directory is named also when a vendor directory holds it.
func checkModuleDirectories(root string, commands []RunCommand) error {
	files := slices.Concat(runLockFiles(root, commands, goModName), runLockFiles(root, commands, goWorkName))
	for len(files) > 0 {
		file := files[0]
		files = files[1:]
		name := lockPathInWorktree(root, file)
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("the worktree holds no readable %s (%v), so where its modules come from is unknown", name, err)
		}
		directories, err := moduleDirectories(file, data)
		if err != nil {
			return fmt.Errorf("the worktree's %s does not parse: %v", name, err)
		}
		for _, taken := range directories {
			if leavesWorktree(name, taken.dir) {
				return outsideWorktreeError(name, cmp.Or(taken.module, "a module"), taken.dir)
			}
			if taken.module == "" {
				files = append(files, filepath.Join(filepath.Dir(file), filepath.FromSlash(taken.dir), goModName))
			}
		}
	}
	return nil
}

// moduleDirectories returns the directories that data, the content of the go.mod or go.work at the path file, names.
func moduleDirectories(file string, data []byte) ([]moduleDirectory, error) {
	var directories []moduleDirectory
	var replaces []*modfile.Replace
	if filepath.Base(file) == goWorkName {
		work, err := modfile.ParseWork(file, data, nil)
		if err != nil {
			return nil, err
		}
		for _, use := range work.Use {
			directories = append(directories, moduleDirectory{dir: use.Path})
		}
		replaces = work.Replace
	} else {
		mod, err := modfile.Parse(file, data, nil)
		if err != nil {
			return nil, err
		}
		replaces = mod.Replace
	}
	for _, replace := range replaces {
		if modfile.IsDirectoryPath(replace.New.Path) {
			directories = append(directories, moduleDirectory{module: replace.Old.Path, dir: replace.New.Path})
		}
	}
	return directories, nil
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
