// codebinding.go owns the .lym-warp warp-URL binding:
// a single-line record kept at the board root and recorded once on weft:main.
// It holds the warp URL only; each worktree's .lym-anchor, at its weft root, owns the subpath.
// The record is written to disk here but committed onto weft:main by the CLI layer through Bolt;
// this file spawns no git and never calls Bolt itself.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrNoWarpBinding matches, under errors.Is, the refusal of a weft with no warp binding and no supplied warp URL.
var ErrNoWarpBinding = errors.New("no recorded warp binding")

// ErrWarpBindingMismatch matches, under errors.Is, the refusal to re-point a recorded binding at a different warp URL.
var ErrWarpBindingMismatch = errors.New("warp binding mismatch")

// readWarpBinding reads the recorded warp-URL binding from <boardDir>/.lym-warp and reports whether a
// usable URL was found.
// Any read error (an absent board directory, an absent binding file, or an unreadable file) reports ("", false).
// So does an empty-after-trim result.
// The caller therefore treats a corrupt or missing record the same as an unbound weft.
func readWarpBinding(boardDir string) (warpURL string, found bool) {
	data, err := os.ReadFile(filepath.Join(boardDir, fabriclayout.WarpBindingFileName))
	if err != nil {
		return "", false
	}

	return fabriccore.TrimmedWarpBinding(string(data))
}

// HubRepoURL returns the URL of the repository the hub at l works on:
// the warp binding recorded at the hub's board dir, else the origin remote of l's warp worktree.
// The binding wins when both exist, since it is the hub's recorded pairing.
// It returns an error naming both sources when neither yields a URL.
func HubRepoURL(l *lymcwd.Location) (string, error) {
	recorded, found := readWarpBinding(fabriclayout.BoltDir(l.HubPath))
	var origin string
	var originErr error
	if !found {
		origin, originErr = newSnapshotReader(l.HubPath, nil).repo(l.WorktreePath()).RemoteURL("origin")
	}
	return fabriccore.ChooseHubRepoURL(recorded, found, origin, originErr)
}

// HubOriginURL returns the URL of the origin remote of the prime worktree of the hub at hubPath.
// The prime is the worktree named after the hub: the hub `<name>-LYMHUB` holds it as `<name>`.
// It reads the repository's local config and spawns no git process.
// A prime with no origin remote, or an origin with no configured URL, is an error.
func HubOriginURL(hubPath string) (string, error) {
	prime := filepath.Join(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
	return newSnapshotReader(hubPath, nil).repo(prime).RemoteURL("origin")
}

// writeWarpBinding writes warpURL plus a trailing newline to <boardDir>/.lym-warp, replacing any
// existing content.
// The caller is responsible for committing the result onto weft:main through Bolt;
// this function only touches the working tree.
func writeWarpBinding(boardDir, warpURL string) error {
	path := filepath.Join(boardDir, fabriclayout.WarpBindingFileName)
	if err := os.WriteFile(path, []byte(warpURL+"\n"), 0o644); err != nil {
		// Wrap with %w so a caller can unwrap to the os error while still seeing the path that failed.
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// resolveEffectiveWarpURL asks the core which warp URL is effective.
// It returns the core's refusal as the matching sentinel error.
// The caller adds the weft URL to the unbound-weft error text; the refusal's own message does not name it.
func resolveEffectiveWarpURL(recorded string, found bool, supplied string) (effective string, writeRecord bool, err error) {
	effective, writeRecord, refusal := fabriccore.ResolveEffectiveWarpURL(recorded, found, supplied)
	if refusal == nil {
		return effective, writeRecord, nil
	}
	sentinel := ErrWarpBindingMismatch
	if refusal.Kind == fabriccore.WarpBindingUnbound {
		sentinel = ErrNoWarpBinding
	}
	return "", false, &sentinelError{sentinel: sentinel, msg: refusal.Message}
}
