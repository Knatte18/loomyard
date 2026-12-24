// anchor.go reads the recorded lym-anchor subpath marker: a single-line file naming the subpath lym anchors at.
// The marker is read here and never written: only fabricengine writes it or reads it from git.
// This file imports the standard library and internal/weftname only, so lymcwd never gains a YAML dependency.

package lymcwd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// BoltDirName is the name of the Bolt checkout inside a hub.
// Use this constant rather than declaring another copy of the name.
const BoltDirName = lymdirs.BoltDirName

// AnchorFileName is the filename of the recorded lym-anchor subpath marker.
// The marker anchors the whole repo, not the fabric module.
// A worktree's own anchor sits at the root of its records sibling.
// The marker holds only the subpath string, such as "backend" or ".".
// It is a structural geometry artifact recorded when the worktree is created or moved.
// It is never a config or env override.
// Per the Cwd Resolution Invariant, only lymcwd constructs and reads this path.
const AnchorFileName = ".lym-anchor"

// StaleAnchorFileName is the pre-rename spelling of the recorded lym-anchor marker.
// Its value is never read as an anchor.
const StaleAnchorFileName = ".fabric-anchor"

// ErrInvalidAnchor is returned for an anchor subpath that is not a relative path inside the worktree.
var ErrInvalidAnchor = errors.New("invalid lym anchor subpath")

// ValidateAnchorRel returns the anchor subpath raw in its normalized form, relative to the worktree root.
// An empty or whitespace-only raw normalizes to ".", the repo-root anchor.
//
// Validate the value both before recording it and when reading it back,
// since a value that could never be recorded must also never be honoured:
// filepath.Join silently drops a leading separator, so an absolute anchor looks like it resolves,
// but every anchor-scoped git pathspec built on it becomes an absolute path that git refuses,
// and every commit routed through the anchored subtree fails permanently.
func ValidateAnchorRel(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ".", nil
	}

	if filepath.VolumeName(trimmed) != "" {
		return "", fmt.Errorf("%w %q: must be relative to the worktree root, not volume-rooted", ErrInvalidAnchor, raw)
	}

	cleaned := filepath.Clean(filepath.FromSlash(trimmed))
	if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, string(filepath.Separator)) {
		return "", fmt.Errorf("%w %q: must be relative to the worktree root, not absolute", ErrInvalidAnchor, raw)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w %q: must stay inside the worktree, not escape it", ErrInvalidAnchor, raw)
	}

	return cleaned, nil
}

// ErrCwdOutsideAnchor is returned when cwd is not where the recorded anchor admits a lym invocation:
// exactly the anchored directory for the strict gate, that directory or below it for the subtree check.
var ErrCwdOutsideAnchor = errors.New("cwd is not at the recorded fabric anchor")

// samePath reports whether a and b name the same filesystem location.
// Symlinks are resolved where they can be; a path that does not exist yet, as during clone, is still compared.
// Comparison is byte-exact on Linux and macOS, and case is ignored on Windows.
//
// Never compare such paths as raw strings:
// what `git rev-parse --show-toplevel` and os.Getwd report for one directory disagrees routinely.
// macOS's /tmp is a symlink to /private/tmp, and test fixtures live under symlinked temp dirs.
// Windows and macOS filesystems are case-insensitive, while Go string comparison is not.
func samePath(a, b string) bool {
	na := normalizePath(a)
	nb := normalizePath(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

// normalizePath resolves symlinks in p and cleans the result.
// When EvalSymlinks fails, as it does for a path that does not exist yet, it cleans p alone.
func normalizePath(p string) string {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return filepath.Clean(resolved)
}

// AnchorGateError is the refusal of a cwd that is not exactly the anchored directory.
// Its text is Refusal followed by the likely cause, a cd in an earlier shell call that the shell kept,
// and the way forward.
// For a cwd that no shell chose, Refusal alone is the text that fits.
type AnchorGateError struct {
	// Refusal wraps ErrCwdOutsideAnchor and names both paths and the marker file.
	Refusal error
	// AnchorDir is the anchored directory the way forward names.
	AnchorDir string
}

// Error implements error.
func (e *AnchorGateError) Error() string {
	return fmt.Sprintf("%v; "+
		"a shell keeps the directory a cd moved it to for every later command, so an earlier cd likely moved it; "+
		"way forward: cd \"%s\" and run the command again, "+
		"and reach other directories through absolute paths or git -C instead of cd",
		e.Refusal, e.AnchorDir)
}

// Unwrap returns Refusal.
func (e *AnchorGateError) Unwrap() error { return e.Refusal }

// checkCwdAnchorGate returns nil when cwd is exactly the anchored directory, worktreePath joined with anchorRel.
// Otherwise it returns an *AnchorGateError.
func checkCwdAnchorGate(cwd, anchorRel, worktreePath string) error {
	anchorAbs := filepath.Join(worktreePath, anchorRel)
	if samePath(cwd, anchorAbs) {
		return nil
	}
	return &AnchorGateError{
		Refusal: fmt.Errorf("%w: cwd %s does not equal the anchored directory %s (recorded by %s)",
			ErrCwdOutsideAnchor, cwd, anchorAbs, AnchorFileName),
		AnchorDir: anchorAbs,
	}
}

// checkCwdWithinAnchor returns nil when cwd lies at or below the anchored directory.
// The anchored directory is worktreePath joined with anchorRel.
// Otherwise it wraps ErrCwdOutsideAnchor in an error that names both paths and the marker file.
func checkCwdWithinAnchor(cwd, anchorRel, worktreePath string) error {
	anchorAbs := filepath.Join(worktreePath, anchorRel)
	if pathWithin(cwd, anchorAbs) {
		return nil
	}
	return fmt.Errorf("%w: cwd %s lies outside the anchored directory %s (recorded by %s); run it from that directory or below it",
		ErrCwdOutsideAnchor, cwd, anchorAbs, AnchorFileName)
}

// pathWithin reports whether child names parent or a location below it.
// Symlinks are resolved where they can be, and case is ignored on Windows.
func pathWithin(child, parent string) bool {
	normalizedChild := normalizePath(child)
	normalizedParent := normalizePath(parent)
	if runtime.GOOS == "windows" {
		normalizedChild = strings.ToLower(normalizedChild)
		normalizedParent = strings.ToLower(normalizedParent)
	}
	rel, err := filepath.Rel(normalizedParent, normalizedChild)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// readRecordedAnchor returns the recorded lym-anchor subpath of the worktree named worktreeName in hub,
// read from the worktree's own marker at the root of its records sibling.
// found reports whether a usable anchor was found.
// It is false, with a nil error, when no anchor is recorded:
// the directory or the marker is absent, or the marker is empty after trimming.
// That covers a hub mid-clone, a worktree being made, a test fixture repo standing in for a hub,
// and a git repo that is not a fabric hub.
// An anchor must never resolve to an empty subpath.
// It spawns no git.
func readRecordedAnchor(hub, worktreeName string) (anchor string, found bool, err error) {
	ownMarker := filepath.Join(weftname.SiblingPath(hub, worktreeName), AnchorFileName)
	data, readErr := os.ReadFile(ownMarker)
	switch {
	case readErr == nil:
		if trimmed := strings.TrimSpace(string(data)); trimmed != "" {
			validated, validateErr := ValidateAnchorRel(trimmed)
			if validateErr != nil {
				return "", false, fmt.Errorf("recorded anchor at %s is unusable: %w", ownMarker, validateErr)
			}
			return validated, true, nil
		}
	case !errors.Is(readErr, fs.ErrNotExist):
		return "", false, fmt.Errorf("recorded anchor at %s cannot be read: %w", ownMarker, readErr)
	}
	return "", false, nil
}
