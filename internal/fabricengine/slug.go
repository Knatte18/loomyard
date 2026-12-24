// slug.go holds validateWorktreeSlug, the package's one slug validator.
// Adding a pair must refuse a slug that would create a booby-trapped pair.
// Removing one must refuse names that already are hub geometry, which a teardown would otherwise walk straight into.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// ErrInvalidSlug is the sentinel that every slug refusal in this package matches under errors.Is.
var ErrInvalidSlug = errors.New("invalid slug")

// invalidSlug returns a refusal that matches ErrInvalidSlug, with the text that format and args make.
func invalidSlug(format string, args ...any) error {
	return &sentinelError{sentinel: ErrInvalidSlug, msg: fmt.Sprintf(format, args...)}
}

// ValidatePairSlug checks that slug may name a pair of the hub; a refusal matches ErrInvalidSlug.
// junctionNames is the repo's configured junction name set (Config.Dirs()).
func ValidatePairSlug(slug string, junctionNames []string) error {
	return validateWorktreeSlug(slug, junctionNames)
}

// validateWorktreeSlug returns nil when slug may name a warp↔weft worktree pair, and a specific error when it may not.
// junctionNames is the repo's configured pathspec name set; its names are reserved,
// so a name that wires a junction can never also be a worktree.
// A slug is by contract a single path component, since it is re-derived from a path with filepath.Base.
// A slug with a separator would create a pair the module cannot re-identify.
// Both separators are rejected on every platform, since a slash-free contract must not depend on GOOS.
func validateWorktreeSlug(slug string, junctionNames []string) error {
	if strings.TrimSpace(slug) == "" {
		return invalidSlug("invalid slug %q: a slug must not be empty", slug)
	}

	if strings.ContainsAny(slug, `/\`) {
		return invalidSlug("invalid slug %q: a slug must be a single path component (no '/' or '\\')", slug)
	}

	// "." and ".." carry no separator and name no reserved directory, yet filepath.Join resolves them:
	// a slug of "." turns <hub>/<slug> into the hub itself, so a teardown's os.RemoveAll would delete the whole hub.
	// filepath.Clean must therefore leave a slug untouched.
	if slug != filepath.Clean(slug) || slug == "." || slug == ".." {
		return invalidSlug("invalid slug %q: a slug must name a directory, not a relative path element like \".\" or \"..\"", slug)
	}

	if strings.HasSuffix(slug, weftname.Suffix) {
		return invalidSlug("invalid slug %q: a slug must not end in %q (that suffix is reserved for weft worktrees)", slug, weftname.Suffix)
	}

	if fabriclayout.IsReservedHubName(slug, junctionNames) {
		return invalidSlug("invalid slug %q: that name is reserved for lym hub geometry", slug)
	}

	return nil
}
