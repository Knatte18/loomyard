// lockfiles.go finds the lock files that hold for a run by the directories its commands run in.
// It also reads what those files name together, and tells a path in one that leaves the worktree.

package farmcaller

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
)

// toolLock is a file that a language's tool looks up from the directory it runs in, such as its lock file.
type toolLock struct {
	name string
	// workspaceOf returns the folder of the workspace that the tool, run in folder, takes the file from.
	// Both are slash paths in the worktree at root, and "" stands for no workspace.
	// Nil stands for a tool with no workspaces.
	workspaceOf func(root, folder string) (string, error)
}

// LockFiles returns the lock files that pick the dependencies of language a run of commands needs, each once.
// Each is an existing file of the worktree at root, by its slash path there.
// language is a farm language of languages, and any other has none.
func LockFiles(languages farmlang.Table, language farmwire.Language, root string, commands []RunCommand) ([]string, error) {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return nil, nil
	}
	files, err := row.dependencies.lockFiles(root, commands)
	if err != nil {
		return nil, err
	}
	var held []string
	for _, file := range files {
		if name := lockPathInWorktree(root, file); isRegularFile(file) && filepath.IsLocal(name) && !slices.Contains(held, name) {
			held = append(held, name)
		}
	}
	return held, nil
}

// runLockFiles returns the paths of the files of lock that hold for commands in the worktree at root, each once.
// The file that holds for a command is the one of the workspace its directory belongs to.
// For a directory of no workspace it is the nearest in that directory or one above it, up to root.
// No commands, and a command outside the worktree, count as one that runs at root.
// A command with no such file adds none.
// When no command has one, the only path returned is where the first command's file would lie.
func runLockFiles(root string, commands []RunCommand, lock toolLock) ([]string, error) {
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
	missing := ""
	for i, dir := range dirs {
		file, err := lock.holdingFor(root, dir)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			missing = file
		}
		if isRegularFile(file) && !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return []string{missing}, nil
	}
	return files, nil
}

// holdingFor returns the path of the file that holds for a command run in dir, or where it would lie when there is none.
// Both paths are clean, and dir is root or lies below it.
func (l toolLock) holdingFor(root, dir string) (string, error) {
	if l.workspaceOf != nil {
		workspace, err := l.workspaceOf(root, lockPathInWorktree(root, dir))
		if err != nil {
			return "", err
		}
		if workspace != "" {
			return filepath.Join(root, filepath.FromSlash(workspace), l.name), nil
		}
	}
	for above := dir; ; above = filepath.Dir(above) {
		if file := filepath.Join(above, l.name); isRegularFile(file) {
			return file, nil
		}
		if above == root {
			return filepath.Join(dir, l.name), nil
		}
	}
}

// foldersUp returns folder and every folder above it up to the worktree's root ".", the nearest first.
// folder is a clean slash path in the worktree.
func foldersUp(folder string) []string {
	folders := []string{folder}
	for folder != "." {
		folder = path.Dir(folder)
		folders = append(folders, folder)
	}
	return folders
}

// folderBelow returns the slash path of folder relative to above, a folder above it.
// Both are clean slash paths in the worktree.
func folderBelow(above, folder string) string {
	if above == "." {
		return folder
	}
	return strings.TrimPrefix(folder, above+"/")
}

// matchesFolder reports whether pattern, a glob of a workspace's members, matches the slash path folder.
// `*` matches within one segment of the path, and `**` any number of segments.
func matchesFolder(pattern, folder string) bool {
	return matchesSegments(strings.Split(strings.TrimPrefix(path.Clean(pattern), "/"), "/"), strings.Split(folder, "/"))
}

// matchesSegments reports whether the segments of a glob match all of folder's.
func matchesSegments(pattern, folder []string) bool {
	switch {
	case len(pattern) == 0:
		return len(folder) == 0
	case pattern[0] == "**":
		return matchesSegments(pattern[1:], folder) || len(folder) > 0 && matchesSegments(pattern, folder[1:])
	case len(folder) == 0:
		return false
	}
	matched, err := path.Match(pattern[0], folder[0])
	return err == nil && matched && matchesSegments(pattern[1:], folder[1:])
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
