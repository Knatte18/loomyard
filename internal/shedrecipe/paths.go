// paths.go holds the join of a relative Config path onto an Env root.

package shedrecipe

import (
	"fmt"
	"path/filepath"
	"strings"
)

// resolveUnderRoot returns value, a relative path from Config, joined onto root.
// The returned path is root or lies under it.
// entry and key name the Config value in errors.
//
// contracts/specs/shed-recipe-spec.md bars absolute paths from Config,
// since a non-portable recipe would work only on its author's machine.
//
// The one exception to the join is the profile.target.paths and profile.fasit.paths keys
// of the BurlerReview and BurlerFix rows.
// They stay relative and unjoined, since their profile validator resolves them against the worktree root itself.
func resolveUnderRoot(entry, key, root, value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("shedrecipe: %s: config key %q must not be empty", entry, key)
	}
	if filepath.IsAbs(value) {
		return "", fmt.Errorf("shedrecipe: %s: config key %q value %q must not be absolute", entry, key, value)
	}

	joined := filepath.Join(root, value)
	if joined != root && !strings.HasPrefix(joined, root+string(filepath.Separator)) {
		return "", fmt.Errorf("shedrecipe: %s: config key %q value %q escapes root %q", entry, key, value, root)
	}
	return joined, nil
}
