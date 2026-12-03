// codebinding.go owns the .lym-warp warp-URL binding, a single-line record kept at the board root.
// The record is written to disk here and committed onto weft:main by the CLI layer through Bolt.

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

// readWarpBinding reads the recorded warp URL from <boardDir>/.lym-warp.
// Any read error and an empty result both report ("", false), so a corrupt record reads as an unbound weft.
func readWarpBinding(boardDir string) (warpURL string, found bool) {
	data, err := os.ReadFile(filepath.Join(boardDir, fabriclayout.WarpBindingFileName))
	if err != nil {
		return "", false
	}

	return fabriccore.TrimmedWarpBinding(string(data))
}

// HubRepoURL returns the URL of the repository the hub at l works on:
// the warp binding recorded at the hub's board dir, else the origin remote of l's warp worktree.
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
// A prime with no origin remote, or an origin with no configured URL, is an error.
func HubOriginURL(hubPath string) (string, error) {
	prime := filepath.Join(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
	return newSnapshotReader(hubPath, nil).repo(prime).RemoteURL("origin")
}

// writeWarpBinding writes warpURL to <boardDir>/.lym-warp, replacing any existing content, and commits nothing.
func writeWarpBinding(boardDir, warpURL string) error {
	path := filepath.Join(boardDir, fabriclayout.WarpBindingFileName)
	if err := os.WriteFile(path, []byte(warpURL+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// resolveEffectiveWarpURL returns the effective warp URL, and the core's refusal as the matching sentinel error.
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
