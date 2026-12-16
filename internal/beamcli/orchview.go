// orchview.go reads one worktree's orch.
// `lym beam status` shows whether its strand and its watcher are live, and the session its state records.
// `lym beam create` reads whether the orch of a beam brought up before is down.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// orchView is the orch of one worktree as `beam status` shows it.
// SessionID is empty when the orch never recorded one.
type orchView struct {
	Live        bool   `json:"live"`
	WatcherLive bool   `json:"watcher_live"`
	SessionID   string `json:"session_id,omitempty"`
}

// readOrchView reads the orch of the worktree named worktree, the prime's name or a beam's slug.
// It takes no part in any start, and it reads the strand's liveness and probes the watcher's lock.
func readOrchView(prime *lymcwd.Location, worktree string) (orchView, error) {
	location, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, worktree))
	if err != nil {
		return orchView{}, fmt.Errorf("resolve the worktree: %w", err)
	}
	live, err := orchcli.OrchLive(location)
	if err != nil {
		return orchView{}, fmt.Errorf("read whether the orch strand is live: %w", err)
	}
	paths := orchcli.PrimePaths(location)
	watcherLive, err := orchengine.WatcherLive(paths)
	if err != nil {
		return orchView{}, fmt.Errorf("read whether the orch watcher is live: %w", err)
	}
	recorded, _, err := orchengine.PeekState(paths)
	if err != nil {
		return orchView{}, fmt.Errorf("read the orch state: %w", err)
	}
	return orchView{Live: live, WatcherLive: watcherLive, SessionID: recorded.SessionID}, nil
}

// beamOrchDown reports whether the pair slug carries the beam mark and its orch is not live.
// A pair without the mark is not brought up as a beam yet, so it has no orch to be down.
func beamOrchDown(prime *lymcwd.Location, slug string) (bool, error) {
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return false, fmt.Errorf("read the origin record: %w", err)
	}
	if !found || !origin.Beam {
		return false, nil
	}
	pair, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, slug))
	if err != nil {
		return false, fmt.Errorf("resolve the worktree: %w", err)
	}
	live, err := orchcli.OrchLive(pair)
	if err != nil {
		return false, fmt.Errorf("read whether the orch strand is live: %w", err)
	}
	return !live, nil
}
