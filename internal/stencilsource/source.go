// source.go builds the Source the stencil seed pass orders board copies and detects drift with.

package stencilsource

import (
	"sync"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// StencilSource builds the stencil seed pass's Source for worktreePath, given the running binary's identity.
// A running identity with a revision sets Writer to its revision and commit time.
// Older orders by ancestry when the worktree holds both commits; it answers RecordedOlder only for a strict ancestor.
// It orders by commit time when the worktree lacks either commit.
// It answers RecordedOlder only when the recorded time is strictly before the running time and both are set.
// Otherwise, or on a failed read (logged once), it answers OrderingUnknown.
// An empty sourceDir returns a Source with no Dir and no Build, which keeps the drift warning silent,
// and an empty revision returns a Source with no Build.
// Build reads whether HEAD holds the revision at most once per Source,
// so a pass with several drifted stencils reads ancestry once and a pass with none runs no git.
// A failed Build read is logged and reported as unknown ancestry.
func StencilSource(worktreePath, sourceDir string, running buildvcs.Identity) stencilstore.Source {
	source := stencilstore.Source{Dir: sourceDir}
	if running.Revision == "" {
		return source
	}

	source.Writer = stencilstore.Writer{Revision: running.Revision, Time: running.Time}

	var orderLogOnce sync.Once
	source.Older = func(recorded stencilstore.Writer) stencilstore.Ordering {
		if fabricengine.CommitExistsAt(worktreePath, recorded.Revision) && fabricengine.CommitExistsAt(worktreePath, running.Revision) {
			ancestor, err := fabricengine.IsAncestorAt(worktreePath, recorded.Revision, running.Revision)
			if err != nil {
				orderLogOnce.Do(func() {
					logger.Warn("stencilsource: reading whether the recorded build precedes the running build failed", "worktree", worktreePath, "recorded", recorded.Revision, "running", running.Revision, "error", err)
				})
				return stencilstore.OrderingUnknown
			}
			if ancestor && recorded.Revision != running.Revision {
				return stencilstore.RecordedOlder
			}
			return stencilstore.RecordedNotOlder
		}
		if recorded.Time.IsZero() || running.Time.IsZero() {
			return stencilstore.OrderingUnknown
		}
		if recorded.Time.Before(running.Time) {
			return stencilstore.RecordedOlder
		}
		return stencilstore.RecordedNotOlder
	}

	if sourceDir == "" {
		return source
	}

	var buildOnce sync.Once
	ancestry := stencilstore.BuildAncestryUnknown
	source.Build = func() stencilstore.BuildAncestry {
		buildOnce.Do(func() {
			held, err := fabricengine.HeadContains(worktreePath, running.Revision)
			switch {
			case err != nil:
				logger.Warn("stencilsource: reading whether the worktree holds the build commit failed", "worktree", worktreePath, "revision", running.Revision, "error", err)
			case held:
				ancestry = stencilstore.BuildInHead
			default:
				ancestry = stencilstore.BuildNotInHead
			}
		})
		return ancestry
	}
	return source
}
