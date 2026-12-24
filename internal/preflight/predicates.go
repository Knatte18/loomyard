// predicates.go implements HubPresent and ResolveMode.

package preflight

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// Mode is the mode a cwd resolves to: hub mode or standalone mode.
// The zero Mode value is never a valid mode: it comes back only with a non-nil error,
// and a caller must never treat it as one.
type Mode int

const (
	// ModeHub is the verdict for a cwd whose resolved hub has a board-level lym directory.
	ModeHub Mode = iota + 1
	// ModeStandalone is the verdict for a cwd with no reachable hub geometry:
	// not a git repository, a plain git repo (root or subdirectory), or a hub damaged at the Bolt checkout's _lym.
	ModeStandalone
)

// HubPresent reports whether the hub a write from cwd targets exists, shown by its board-level lym directory,
// and returns the location of cwd when it does, or nil when it does not.
// An error counts as no hub, so it never blocks a command.
//
// HubPresent asks a hub-level question, not a per-worktree one.
// A hub-level directory can exist while this worktree has no fabric wiring, and that case is still hub mode.
func HubPresent(cwd string) (*lymcwd.Location, bool) {
	l, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, false
	}
	if !BoardLymPresent(l) {
		return nil, false
	}
	return l, true
}

// BoardLymPresent reports whether l's hub carries a board-level lym directory (the Bolt checkout's _lym).
// It is the single implementation of that check, so separate copies of it never drift apart.
func BoardLymPresent(l *lymcwd.Location) bool {
	_, err := os.Stat(filepath.Join(fabriclayout.BoltDir(l.HubPath), lymdirs.LymDirName))
	return err == nil
}

// ResolveMode decides hub mode, standalone mode, or refuse for cwd, and is the single mode trigger.
// It returns the location of cwd only in hub mode.
//
// The discriminator is whether lym geometry exists at this location, not the error class alone:
// a cwd outside the anchor can be an ordinary subdirectory of a plain git repo, which gets standalone mode,
// or a subdirectory of a wired hub worktree, which is refused.
//
// A non-nil error means refuse: it is surfaced verbatim and is never degraded to standalone.
// The zero Mode value appears only alongside that non-nil error.
//
// The case this function cannot separate from a plain repo is a hub damaged at the Bolt checkout's _lym:
// nothing distinguishes it there, so it degrades to standalone.
func ResolveMode(cwd string) (*lymcwd.Location, Mode, error) {
	l, err := lymcwd.Resolve(cwd)
	if err == nil {
		if BoardLymPresent(l) {
			return l, ModeHub, nil
		}
		return nil, ModeStandalone, nil
	}

	if errors.Is(err, lymcwd.ErrNotAGitRepo) {
		return nil, ModeStandalone, nil
	}

	if errors.Is(err, lymcwd.ErrCwdOutsideAnchor) {
		if wl, wErr := lymcwd.ResolveWorktree(cwd); wErr == nil && BoardLymPresent(wl) {
			// A wired hub worktree's subdirectory returns the original gated error, never the second probe's,
			// so the operator sees the message that names both the anchored directory and the marker file.
			return nil, 0, err
		}
		return nil, ModeStandalone, nil
	}

	return nil, 0, err
}
