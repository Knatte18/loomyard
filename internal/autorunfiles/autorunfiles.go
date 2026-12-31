// autorunfiles.go holds the list of autorun files and the match of a repository path against it.

package autorunfiles

import "strings"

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

// Touched returns the paths among paths that are autorun files, in their order.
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
			if containsRun(segments, strings.Split(dir, "/")) {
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

// containsRun reports whether want appears as consecutive segments of segments.
func containsRun(segments, want []string) bool {
	for start := 0; start+len(want) <= len(segments); start++ {
		if equalFold(segments[start:start+len(want)], want) {
			return true
		}
	}
	return false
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
