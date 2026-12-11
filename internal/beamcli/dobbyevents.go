// dobbyevents.go holds the seams of the dobby's wiring that carry its run events out of the process:
// the lines to the orch, the batched report and the hub event recorder that names the dobby as actor.
// It also holds the reader of a run's autonomy reading, which the autonomy module and the held-round check ask.

package beamcli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// scopedOrchNotice returns the post of one line from the dobby of the beam slug, in worktree, to the nearest live orch.
// It fails when no orch strand is recorded to take the line.
func scopedOrchNotice(worktree *lymcwd.Location, slug string) func(line string) error {
	return func(line string) error {
		return requirePosted(orchcli.NotifyFromScoped(worktree, slug, dobbyProgram, line))
	}
}

// runNoticePost returns the post of one run notice to the nearest live orch.
// The dobby of the beam beamSlug, in worktree, signs it.
// The notice is stamped with its run's autonomy and tagged with the run's slug.
func runNoticePost(worktree *lymcwd.Location, beamSlug string, autonomy *runAutonomyStamps) func(ctx context.Context, slug, line string) error {
	return func(_ context.Context, slug, line string) error {
		stamped := autonomy.stamp(slug, line)
		return requirePosted(orchcli.NotifyRunFrom(worktree, beamSlug, dobbyProgram, runNoticeTags(slug), stamped))
	}
}

// dobbyReportDeps returns the seams of the dobby's batched report.
// autonomy reads each run's level, and notifyOrch posts the report mail to the nearest live orch.
func dobbyReportDeps(notifyOrch func(line string) error, autonomy *runAutonomyStamps) dobbyengine.ReportDeps {
	return dobbyengine.ReportDeps{
		Level: autonomy.readLevelOrError,
		Post:  func(_ context.Context, mail string) error { return notifyOrch(mail) },
	}
}

// reading reads the autonomy reading of the run slug, telling the orch of a refused value first.
// A failed read answers the level that asks the operator, which is not the run's own.
func (s *runAutonomyStamps) reading(slug string) stopclass.Reading {
	reading, refusal := hubgeom.AutonomyWithRefusal(s.worktree, slug)
	s.tellRefusal(slug, refusal, reading.Read)
	return reading
}

// readLevelOrError reads the autonomy level of the run slug from the tick's board reading, and a failed read as an error.
func (s *runAutonomyStamps) readLevelOrError(slug string) (dobbyengine.AutonomyLevel, error) {
	level, read := s.readLevelInTick(slug)
	if !read {
		return level, fmt.Errorf("the %s of run %s does not read", autonomyName(), slug)
	}
	return level, nil
}

// dobbyEventRecorder returns the recorder that appends the dobby's events to the event record of the Bolt at boardDir.
// The hub at hubRoot names the dobby of the beam slug, empty for the prime's, as the actor of each draft with none.
func dobbyEventRecorder(hubRoot, boardDir, slug string) dobbyengine.EventRecorder {
	return func(drafts ...hubevents.Draft) error {
		actor := dobbyActor(hubRoot, slug)
		for i := range drafts {
			if drafts[i].Actor == "" {
				drafts[i].Actor = actor
			}
		}
		return boardengine.RecordEvents(boardDir, drafts...)
	}
}
