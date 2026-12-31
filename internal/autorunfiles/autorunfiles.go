// autorunfiles.go holds the list of autorun files, the match of a repository path against it,
// and the pick of the autorun files a worktree holds.

package autorunfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// patterns are the autorun files, each a slash-separated path that matches at any depth of a repository.
// A pattern ending in a slash names a directory and everything beneath it.
var patterns = []string{
	// VS Code runs a task marked `runOn: folderOpen` when the folder opens.
	".vscode/tasks.json",
	// VS Code's workspace settings name executables it starts, such as the interpreter, terminal profiles and tool paths.
	".vscode/settings.json",
	// direnv runs it on entering the directory.
	".envrc",
	// JetBrains IDEs keep run configurations and tool paths here.
	".idea/",
	// Claude Code's project settings hold hooks, a status line and login helpers, all commands a session runs by itself.
	".claude/settings.json",
	// Claude Code reads the local settings the same way, also when git tracks them.
	".claude/settings.local.json",
	// Hook scripts lie here by convention, so a changed script runs under a hook that landed earlier.
	".claude/hooks/",
	// Claude Code starts the MCP servers it names.
	".mcp.json",
	// Codex takes hooks and MCP servers to start from its project config.
	".codex/config.toml",
	// Codex runs the hooks it names.
	".codex/hooks.json",
	// Codex hook scripts lie here by convention.
	".codex/hooks/",
	// An allow rule here lets Codex run the command it names outside the sandbox without asking.
	".codex/rules/",
}

// Present returns the paths among paths that the worktree at root holds as autorun files, in their order.
// A skill, agent or command file is one when its content, or that of its skill's folder, can start something by itself.
// Each path is slash-separated and relative to root, and root is absolute.
func Present(root string, paths []string) ([]string, error) {
	var present []string
	for _, path := range paths {
		listed := isAutorun(path)
		if !listed && !isDefinition(path) {
			continue
		}
		info, held, err := lstatInWorktree(root, path)
		if err != nil {
			return nil, fmt.Errorf("read whether %s is in the worktree: %w", path, err)
		}
		if !held {
			continue
		}
		if !listed {
			starts, err := definitionStarts(root, path, info.Mode(), paths)
			if err != nil {
				return nil, fmt.Errorf("read whether %s starts something by itself: %w", path, err)
			}
			if !starts {
				continue
			}
		}
		present = append(present, path)
	}
	return present, nil
}

// lstatInWorktree returns the info of the repository-relative path in the worktree at root, with no link followed.
// It reports false, and no error, for a path the worktree does not hold.
// Such a path may lie beneath what is now a file.
func lstatInWorktree(root, path string) (fs.FileInfo, bool, error) {
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return info, true, nil
}

// isDefinition reports whether the repository-relative path is a definition directory or lies beneath one.
func isDefinition(path string) bool {
	segments := strings.Split(path, "/")
	return slices.ContainsFunc(definitionDirs, func(dir string) bool {
		return indexRun(segments, strings.Split(dir, "/")) >= 0
	})
}

// Touched returns the paths among paths that are autorun files by their path alone, in their order.
// Each path is slash-separated and relative to a repository's root.
// Names compare without regard to case, since a case-insensitive filesystem opens `.VSCode/tasks.json` as the file.
func Touched(paths []string) []string {
	var touched []string
	for _, path := range paths {
		if isAutorun(path) {
			touched = append(touched, path)
		}
	}
	return touched
}

// isAutorun reports whether the repository-relative path matches a pattern at any depth.
// A path that ends at a file pattern's directory matches too:
// git lists a symlinked directory or a nested repository by its own path alone.
func isAutorun(path string) bool {
	segments := strings.Split(path, "/")
	for _, pattern := range patterns {
		dir, isDir := strings.CutSuffix(pattern, "/")
		if isDir {
			if indexRun(segments, strings.Split(dir, "/")) >= 0 {
				return true
			}
			continue
		}
		want := strings.Split(pattern, "/")
		if endsWith(segments, want) || len(want) > 1 && endsWith(segments, want[:len(want)-1]) {
			return true
		}
	}
	return false
}

// endsWith reports whether the last segments of segments are want.
func endsWith(segments, want []string) bool {
	return len(segments) >= len(want) && equalFold(segments[len(segments)-len(want):], want)
}

// indexRun returns where want first appears as consecutive segments of segments, or -1.
func indexRun(segments, want []string) int {
	for start := 0; start+len(want) <= len(segments); start++ {
		if equalFold(segments[start:start+len(want)], want) {
			return start
		}
	}
	return -1
}

// equalFold reports whether the two segment lists are equal without regard to case.
func equalFold(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}
