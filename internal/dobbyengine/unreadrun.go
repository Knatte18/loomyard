// unreadrun.go keeps a run whose records do not read out of the tick's work, and tells the orch of it once.
// It keeps a run the listing set aside out of that work too, without a notice.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// leftAlone reports whether run is listed only to keep its place: a record of it does not read, or it is set aside.
func leftAlone(run RunView) bool {
	return run.Unread != "" || run.SetAside != ""
}

// setAsideUnread keeps the runs of listed that are left alone as the tick's unread runs, and returns the others.
// While there is one, the next tick lists every run again.
func (d *daemon) setAsideUnread(listed []RunView) []RunView {
	d.unreadRuns = nil
	for _, run := range listed {
		if leftAlone(run) {
			d.unreadRuns = append(d.unreadRuns, run)
		}
	}
	if len(d.unreadRuns) == 0 {
		return listed
	}
	d.listingKept = false
	return slices.DeleteFunc(slices.Clone(listed), leftAlone)
}

// knownRuns returns the runs the tick drives and the unread ones.
// An unread run batten's state ends is left out unless a pass of it is in flight.
// An unread run is driven no further but still takes its slot and stands for its task.
func (d *daemon) knownRuns() []RunView {
	known := slices.Clone(d.runs)
	for _, run := range d.unreadRuns {
		if _, inFlight := d.flights[run.Slug]; inFlight || !drivenNoFurther(run) {
			known = append(known, run)
		}
	}
	return known
}

// noticeUnreadRuns posts one notice for each run that carries an Unread text and whose current episode has none yet.
// The notice names the file.
// The episode ends once the run is among runs, those that read this tick.
// current is the state record as read this tick.
// A notice that does not go out is tried again on the next tick.
func (d *daemon) noticeUnreadRuns(ctx context.Context, now time.Time, runs []RunView, current State) {
	noticed := map[string]bool{}
	for _, run := range d.unreadRuns {
		if run.Unread == "" || current.Runs[run.Slug].UnreadNoticed {
			continue
		}
		line := fmt.Sprintf("%s: the run does not read: %s; the dobby leaves this run alone and goes on with the others; "+
			"way forward: mend the file the text names, and the dobby takes the run up again at its next probe", run.Slug, oneLine(run.Unread))
		if d.post(ctx, line) {
			noticed[run.Slug] = true
			d.logLine(now, "run "+run.Slug+" does not read: "+oneLine(run.Unread))
		}
	}
	for _, run := range runs {
		if current.Runs[run.Slug].UnreadNoticed {
			noticed[run.Slug] = false
			d.logLine(now, "run "+run.Slug+" reads again")
		}
	}
	if len(noticed) == 0 {
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		for slug, told := range noticed {
			rs := s.Runs[slug]
			rs.UnreadNoticed = told
			s.Runs[slug] = rs
		}
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the notice of a run that does not read could not be recorded; the next tick posts it again", "worktree", d.geom.WorktreeName, "error", err)
	}
}
