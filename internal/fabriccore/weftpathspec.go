// weftpathspec.go holds the rule of which pathspec entries a records commit stages.

package fabriccore

import "strings"

// PlainPathspecEntries returns the entries of pathspec that are not magic, in order.
// A magic entry starts with ":".
// A plain entry is staged only when it matches a path of the records worktree, so its match is read.
func PlainPathspecEntries(pathspec []string) []string {
	var plain []string
	for _, entry := range pathspec {
		if !strings.HasPrefix(entry, ":") {
			plain = append(plain, entry)
		}
	}
	return plain
}

// FilterWeftPathspec keeps the pathspec entries `git add` can stage in a records worktree.
// A magic entry passes through unchanged.
// A plain entry is kept only when matched holds it:
// it matches a tracked path or an untracked one git does not ignore, the matching `git add` uses.
// Dropping the others matters because `git add` fails its whole run on one entry that matches nothing.
// positive reports whether at least one plain entry is kept.
func FilterWeftPathspec(pathspec []string, matched map[string]bool) (filtered []string, positive bool) {
	for _, entry := range pathspec {
		switch {
		case strings.HasPrefix(entry, ":"):
			filtered = append(filtered, entry)
		case matched[entry]:
			filtered = append(filtered, entry)
			positive = true
		}
	}
	return filtered, positive
}
