// pausehold.go refuses the operator's restart verbs of a run while a pause covers its slug,
// and gives the status keys that show the pause.

package loomcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// pausedExtras returns the status keys a live pause entry covering this worktree's slug adds.
// paused_since is the entry's time in RFC 3339, and paused_by is its scope.
// An uncovered run and a receiver without a location add nothing.
// An unreadable geometry or record also adds nothing and is only logged, as one Warn.
func (c *loomCLI) pausedExtras() map[string]any {
	if c.location == nil {
		return nil
	}
	geometry, err := hubgeom.PauseGeometry(c.location)
	if err != nil {
		logger.Warn("loomcli: pause geometry unreadable, status omits paused_since", "cause", err)
		return nil
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, geometry.Slug, time.Now())
	if err != nil {
		logger.Warn("loomcli: pause record unreadable, status omits paused_since", "cause", err)
		return nil
	}
	if !coverage.Covered {
		return nil
	}
	return map[string]any{
		"paused_since": coverage.Entry.PausedAt.Format(time.RFC3339),
		"paused_by":    coverage.Entry.Scope,
	}
}

// refuseCovered returns the refusal when a live pause entry covers this worktree's slug, and nil otherwise.
// The refusal names "lym tender resume" and the retry.
// A geometry or record that cannot be read refuses nothing and logs one Warn, so a corrupt file never blocks a restart.
func (c *loomCLI) refuseCovered(retry string) error {
	geometry, err := hubgeom.PauseGeometry(c.location)
	if err != nil {
		logger.Warn("loomcli: pause geometry unreadable, starting despite a possible pause", "cause", err)
		return nil
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, geometry.Slug, time.Now())
	if err != nil {
		logger.Warn("loomcli: pause record unreadable, starting despite a possible pause", "cause", err)
		return nil
	}
	if !coverage.Covered {
		return nil
	}
	return pauserecord.CoveredError(coverage.Entry, geometry.Slug, retry)
}
