// stopped.go runs a revive and mails each session it leaves stopped to the orch above the session's run.

package tendercli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

const (
	// stoppedNoticePrefix opens every notice of a stopped session, so an orch can tell it from other mail.
	stoppedNoticePrefix = "[tender notice]"
	// stoppedTopicPrefix opens the creel topic of such a notice, followed by the strand's name.
	// A later revive's notice of the same strand so replaces an unread earlier one.
	stoppedTopicPrefix = "tender-stopped/"
)

// reviveAndTell revives the sessions slug covers, the whole hub for an empty slug.
// It then tells the parent of each session left stopped, also when the revive failed part way.
func reviveAndTell(location *lymcwd.Location, deps tenderengine.Deps, slug string) (tenderengine.ReviveReport, error) {
	report, err := tenderengine.Revive(deps, tenderengine.ReviveRequest{Slug: slug})
	tellParents(location, report.Stopped)
	return report, err
}

// tellParents mails each session of stopped to its run's parent and records in the session what became of the mail.
// A failed mail is logged and fails no revive.
func tellParents(location *lymcwd.Location, stopped []tenderengine.StoppedSession) {
	for i := range stopped {
		stop := &stopped[i]
		posted, err := tellParent(location, *stop)
		stop.ParentTold = posted
		switch {
		case err != nil:
			stop.NotTold = err.Error()
			logger.Warn("tendercli: the parent was not told of a stopped session", "strand", stop.Strand, "slug", stop.Slug, "error", err)
		case !posted:
			stop.NotTold = "no orch above the run records a strand"
		}
	}
}

// tellParent mails stop to the orch the agents of its pair reach as their parent, and reports whether it was posted.
// The walk up the beam chain starts at the pair's recorded parent, and at the worktree itself for a beam.
// The mail carries the reason's first line only, since what follows it can be text of the session's pane.
func tellParent(location *lymcwd.Location, stop tenderengine.StoppedSession) (bool, error) {
	pair, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(location, stop.Slug))
	if err != nil {
		return false, err
	}
	reason, _, _ := strings.Cut(stop.Reason, "\n")
	reason = strings.TrimSuffix(reason, shuttleengine.PaneTailLabel)
	line := fmt.Sprintf("%s %s: a revive left %s stopped: %s; way out: %s", stoppedNoticePrefix, stop.Slug, stop.Strand, reason, stop.WayOut)
	tags := creelengine.PostTags{Topic: stoppedTopicPrefix + stop.Strand, Run: stop.Slug}
	return orchcli.NotifyAskerHalt(pair, tenderProgram, tags, line)
}
