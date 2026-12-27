// live.go declares the reads of the hub's orchs:
// HubOrchs lists the worktrees an orch may run in.
// OrchLive and OrchTurnRunning report whether one worktree's orch is live and whether it is in a turn.

package orchcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
)

// HubOrchs lists the worktrees of the hub that location belongs to in which an orch may run:
// the prime's location first, then each local pair whose origin record carries the beam mark.
// A pair whose origin record cannot be read is skipped with a warning.
// A pair still being created, in its staging directory or without its _lym junction yet, is skipped silently.
func HubOrchs(location *lymcwd.Location) ([]*lymcwd.Location, error) {
	prime, err := resolvePrime(location)
	if err != nil {
		return nil, err
	}
	worktrees, err := fabricengine.List(prime.WorktreePath())
	if err != nil {
		return nil, err
	}
	orchs := []*lymcwd.Location{prime}
	for _, worktree := range worktrees {
		// A worktree still being created is skipped before anything reads through it: it has no origin yet,
		// and its wiring refuses a real _lym a read could leave behind.
		if worktree.Main || worktree.Prunable || fabriclayout.InWorktreeStaging(worktree.Path) {
			continue
		}
		pair, err := lymcwd.ResolveWorktree(worktree.Path)
		if err != nil {
			logger.Warn("orch: skipping a worktree that does not resolve while listing the hub's orchs", "worktree", worktree.Path, "error", err)
			continue
		}
		wired, err := fabricengine.LymJunctionWiredHere(pair)
		if err != nil {
			logger.Warn("orch: skipping a pair whose _lym junction cannot be read while listing the hub's orchs", "worktree", pair.WorktreeName, "error", err)
			continue
		}
		if !wired {
			continue
		}
		origin, found, err := fabricengine.ReadOrigin(pair)
		if err != nil {
			logger.Warn("orch: skipping a pair whose origin record cannot be read while listing the hub's orchs", "worktree", pair.WorktreeName, "error", err)
			continue
		}
		if found && origin.Beam {
			orchs = append(orchs, pair)
		}
	}
	return orchs, nil
}

// OrchLive reports whether the orch of worktree is live:
// its orch state records a strand that is tracked and live.
// A worktree whose orch never started, or whose session is gone, is not live.
// Nor is one whose recorded strand is no longer tracked.
// Every down reading is logged with its cause.
func OrchLive(worktree *lymcwd.Location) (bool, error) {
	return orchroute.Live(worktree)
}

// OrchTurnRunning reports whether the orch of worktree is in the middle of a turn.
// The orch state of worktree must record a strand, as that of a live orch does.
func OrchTurnRunning(worktree *lymcwd.Location) (bool, error) {
	c := &orchCLI{}
	if err := wireCLI(c, worktree); err != nil {
		return false, err
	}
	state, err := orchengine.LoadState(c.paths)
	if err != nil {
		return false, fmt.Errorf("orch: read the orch state of %s: %w", worktree.WorktreeName, err)
	}
	session, err := c.runner.SessionState(state.Strand)
	if err != nil {
		return false, err
	}
	return session.State.RunningTurn(), nil
}
