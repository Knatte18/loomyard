// lockfiles.go finds the lock files that hold for a run by the directories its commands run in.
// It also reads what those files name together, and tells a path in one that leaves the worktree.

package farmcaller

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/lymnet/farmwire"
)

// runLockFiles returns the paths of the files called name that hold for commands in the worktree at root, each once.
// The file that holds for a command is the nearest in its directory or one above it, up to root.
// No commands, and a command outside the worktree, count as one that runs at root.
// A command with no such file adds none.
// When no command has one, the only path returned is where the first command's directory would hold it.
func runLockFiles(root string, commands []RunCommand, name string) []string {
	root = filepath.Clean(root)
	dirs := []string{root}
	if len(commands) > 0 {
		dirs = make([]string, len(commands))
		for i, command := range commands {
			dirs[i] = filepath.Clean(command.Dir)
			if relative, err := filepath.Rel(root, dirs[i]); err != nil || !filepath.IsLocal(relative) {
				dirs[i] = root
			}
		}
	}
	var files []string
	for _, dir := range dirs {
		if file, found := nearestFileWithin(root, dir, name); found && !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return []string{filepath.Join(dirs[0], name)}
	}
	return files
}

// nearestFileWithin returns the path of the file name in the directory dir or the nearest one above it, up to root.
// Both paths are clean, and dir is root or lies below it.
func nearestFileWithin(root, dir, name string) (string, bool) {
	for {
		if file := filepath.Join(dir, name); isRegularFile(file) {
			return file, true
		}
		if dir == root {
			return "", false
		}
		dir = filepath.Dir(dir)
	}
}

// lockPathInWorktree returns the slash path of file relative to the worktree root root, by which a cause names it.
func lockPathInWorktree(root, file string) string {
	relative, err := filepath.Rel(root, file)
	if err != nil {
		return file
	}
	return filepath.ToSlash(relative)
}

// leavesWorktree reports whether source leads out of the worktree or is an absolute path.
// The farm holds a worktree at another path, so an absolute path leads nowhere there.
// source is a path as the file at the slash path file of the worktree writes it, relative to that file's directory.
func leavesWorktree(file, source string) bool {
	source = filepath.ToSlash(source)
	return path.IsAbs(source) || filepath.IsAbs(source) || !filepath.IsLocal(path.Join(path.Dir(file), source))
}

// outsideWorktreeError returns the error of a run that needs name from source, a path that leaves the worktree.
// file is the slash path in the worktree of the file that says so.
func outsideWorktreeError(file, name, source string) error {
	return fmt.Errorf("the worktree's %s takes %s from %q, which is no path inside the worktree, and a farm is sent the worktree alone", file, name, source)
}

// readEachLock returns what read returns of each of files, in their order.
// Of the entries with one key it keeps the first.
func readEachLock[T any](files []string, read func(file string) ([]T, error), key func(T) farmwire.Dependency) ([]T, error) {
	seen := map[farmwire.Dependency]bool{}
	var entries []T
	for _, file := range files {
		found, err := read(file)
		if err != nil {
			return nil, err
		}
		for _, entry := range found {
			if dep := key(entry); !seen[dep] {
				seen[dep] = true
				entries = append(entries, entry)
			}
		}
	}
	return entries, nil
}
