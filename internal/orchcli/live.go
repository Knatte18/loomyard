// live.go declares the reads of the hub's pairs and orchs:
// ListHubPairs sorts the hub's pairs into beams and task pairs, and HubOrchs lists the worktrees an orch may run in.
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

// HubPairs is the pairs of one hub on this machine, each in exactly one of its lists.
type HubPairs struct {
	Prime *lymcwd.Location
	// Beams holds each pair whose origin record carries the beam mark.
	Beams []*lymcwd.Location
	// Tasks holds each pair whose origin record lacks the beam mark, or that has no _lym junction to read one through.
	Tasks []*lymcwd.Location
	// Unreadable holds one error for each pair whose junction or origin record does not read, naming the pair.
	Unreadable []error
}

// ListHubPairs lists the pairs of the hub that location belongs to, whoever owns each.
// A prunable worktree and one in its staging directory are left out silently.
// A worktree that does not resolve is left out with a warning, and an unreadable pair is warned about too.
func ListHubPairs(location *lymcwd.Location) (HubPairs, error) {
	prime, err := resolvePrime(location)
	if err != nil {
		return HubPairs{}, err
	}
	worktrees, err := fabricengine.List(prime.WorktreePath())
	if err != nil {
		return HubPairs{}, err
	}
	pairs := HubPairs{Prime: prime}
	for _, worktree := range worktrees {
		// A worktree still being created is skipped before anything reads through it: it has no origin yet,
		// and its wiring refuses a real _lym a read could leave behind.
		if worktree.Main || worktree.Prunable || fabriclayout.InWorktreeStaging(worktree.Path) {
			continue
		}
		pair, err := lymcwd.ResolveWorktree(worktree.Path)
		if err != nil {
			logger.Warn("orch: skipping a worktree that does not resolve while listing the hub's pairs", "worktree", worktree.Path, "error", err)
			continue
		}
		wired, err := fabricengine.LymJunctionWiredHere(pair)
		if err != nil {
			logger.Warn("orch: skipping a pair whose _lym junction cannot be read while listing the hub's pairs", "worktree", pair.WorktreeName, "error", err)
			pairs.Unreadable = append(pairs.Unreadable, fmt.Errorf("read the _lym junction of %s: %w", pair.WorktreeName, err))
			continue
		}
		if !wired {
			pairs.Tasks = append(pairs.Tasks, pair)
			continue
		}
		origin, found, err := fabricengine.ReadOrigin(pair)
		if err != nil {
			logger.Warn("orch: skipping a pair whose origin record cannot be read while listing the hub's pairs", "worktree", pair.WorktreeName, "error", err)
			pairs.Unreadable = append(pairs.Unreadable, fmt.Errorf("read the origin record of %s: %w", pair.WorktreeName, err))
			continue
		}
		if found && origin.Beam {
			pairs.Beams = append(pairs.Beams, pair)
		} else {
			pairs.Tasks = append(pairs.Tasks, pair)
		}
	}
	return pairs, nil
}

// HubOrchs lists the worktrees of the hub that location belongs to in which an orch may run:
// the prime's location first, then each beam's.
// A pair that cannot be read is left out with a warning.
func HubOrchs(location *lymcwd.Location) ([]*lymcwd.Location, error) {
	pairs, err := ListHubPairs(location)
	if err != nil {
		return nil, err
	}
	return append([]*lymcwd.Location{pairs.Prime}, pairs.Beams...), nil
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
