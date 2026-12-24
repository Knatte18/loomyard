// ancestors.go holds the symlink-resolving containment check.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"strings"
)

// containmentFailure returns the reason target does not resolve strictly below container, or nil when it does.
// Symlinks are resolved in both paths,
// so a target that a link at an intermediate segment leads outside container is not below it.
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

// containmentPath returns path with every symlink in its parent directories resolved and its final component as written,
// so a link being removed, which lives inside the container and points elsewhere, resolves to where it lives.
func containmentPath(path string) string {
	cleaned := filepath.Clean(path)
	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		return cleaned
	}
	return filepath.Join(resolveAncestorSymlinks(parent), filepath.Base(cleaned))
}

// resolveAncestorSymlinks returns dir with every symlink in it resolved.
// dir may be absent, and then its missing tail follows the resolved form of its deepest existing ancestor.
// An unresolvable path comes back in its cleaned lexical form, never stricter than a lexical comparison.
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
