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
