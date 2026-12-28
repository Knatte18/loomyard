// pausegeom.go converts a resolved *lymcwd.Location into the pause record's geometry.
// It also gives the status keys that show a pause.

package hubgeom

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// PauseGeometry builds the pauserecord.Geometry for l: the hub's pause record and l's pair slug, empty for the prime.
func PauseGeometry(l *lymcwd.Location) (pauserecord.Geometry, error) {
	prime, err := isPrimeWorktree(l.WorktreePath())
	if err != nil {
		return pauserecord.Geometry{}, err
	}
	return PauseGeometryAs(l, prime), nil
}

// PauseGeometryAs builds the pauserecord.Geometry for l, given whether l is the prime, and reads nothing.
// The record lives under the board-level .lym every worktree of the hub reaches by path.
func PauseGeometryAs(l *lymcwd.Location, prime bool) pauserecord.Geometry {
	var slug string
	if !prime {
		slug = l.WorktreeName
	}
	return pauserecord.Geometry{
		RecordPath: filepath.Join(fabriclayout.HubScratchDir(l.HubPath), lymdirs.PauseDirName, pauserecord.RecordFileName),
		Slug:       slug,
	}
}

// PausedStatusKeys returns the status keys a live pause entry covering slug adds, in the hub of l.
// An empty slug is l's own pair.
// paused_since is the entry's time in RFC 3339, and paused_by is its scope.
// An uncovered slug and a nil l add nothing.
// An unreadable geometry or record also adds nothing and is only logged, as one Warn.
func PausedStatusKeys(l *lymcwd.Location, slug string) map[string]any {
	if l == nil {
		return nil
	}
	geometry, err := PauseGeometry(l)
	if err != nil {
		logger.Warn("hubgeom: pause geometry unreadable, status omits paused_since", "worktree", l.WorktreeName, "slug", slug, "cause", err)
		return nil
	}
	if slug == "" {
		slug = geometry.Slug
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, slug, time.Now())
	if err != nil {
		logger.Warn("hubgeom: pause record unreadable, status omits paused_since", "worktree", l.WorktreeName, "slug", slug, "cause", err)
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
