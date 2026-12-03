// ancestors.go holds the symlink-resolving containment check that the destructive callers share.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"strings"
)

// containmentFailure returns the reason target does not resolve strictly below container, or nil when it does.
// Symlinks are resolved in both paths.
// A link at an intermediate segment of target would otherwise let a gated removal act outside container.
// A lexical check would pass it.
// The final component of target stays unresolved: a link being removed is judged where it lives, not where it points.
// The reason carries no message prefix.
func containmentFailure(container, target string) error {
	resolvedContainer := resolveAncestorSymlinks(container)
	resolvedTarget := containmentPath(target)

	rel, err := filepath.Rel(resolvedContainer, resolvedTarget)
	if err != nil {
		return fmt.Errorf("cannot relate %s to %s: %w", target, container, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is not inside %s", target, container)
	}
	return nil
}

// containmentPath resolves every symlink in path's parent directories and keeps the final component as written,
// so a link being removed, which lives inside the container and points elsewhere, is not refused.
func containmentPath(path string) string {
	cleaned := filepath.Clean(path)
	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		return cleaned
	}
	return filepath.Join(resolveAncestorSymlinks(parent), filepath.Base(cleaned))
}

// resolveAncestorSymlinks returns dir with every symlink in it resolved.
// A gate target may be absent, which makes filepath.EvalSymlinks fail,
// so the deepest existing ancestor is resolved and the missing tail joined back on.
// An unresolvable path falls back to its cleaned lexical form, never stricter than a lexical comparison.
func resolveAncestorSymlinks(dir string) string {
	cleaned := filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		return cleaned
	}
	return filepath.Join(resolveAncestorSymlinks(parent), filepath.Base(cleaned))
}
