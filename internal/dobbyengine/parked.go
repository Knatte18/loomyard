// parked.go handles the runs the dobby drives that are parked at a dependency wait row.
// It closes a parked run's processes, session and window while a dependency is pending,
// and it resumes the run, ahead of any new start, once none is.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// ParkState is the dobby's memory of one parked run, kept in the run's entry of the state record.
// A run that no longer reads parked drops it, bar the removed-project notice while it holds its park mark.
type ParkState struct {
	// Closed reports whether the run's processes, session and window were ended in its current park.
	Closed bool `json:"closed,omitempty"`
	// Resumes counts the resume passes spawned since the run last read unparked or with a dependency pending.
	Resumes int `json:"resumes,omitempty"`
	// CapNoticed reports whether the notice of Resumes reaching the cap went out or was left to the batched report.
	CapNoticed bool `json:"cap_noticed,omitempty"`
	// RemovedNoticed is the last notice of a wait on a removed project that went out or was left to the batched report.
	// It is empty while the run waits on no removed project.
	RemovedNoticed string `json:"removed_noticed,omitempty"`
}

// parked reports whether run is judged parked: its committed plan-ahead record holds a park mark.
func parked(run RunView) bool {
	return run.Run == runfsm.Parked
}

// resuming reports whether a run is between a resume and the committed clear of its park mark:
// a pass this dobby spawned is in flight, or the run's batten or child driver lock is held.
func resuming(run RunView, inFlight bool) bool {
	return inFlight || run.DriverLockHeld || run.ChildDriverLockHeld
}

// awaitingResume reports whether run is parked with no dependency pending and nothing resuming it.
func awaitingResume(run RunView, inFlight bool) bool {
	return parked(run) && !run.DependencyPending && !resuming(run, inFlight)
}

// settleParkedRuns keeps the park memory of each listed run and closes the parked runs that wait on a dependency.
// A run that no longer reads parked drops its memory, so its next park is closed and counted afresh.
// One that still holds its park mark keeps the memory of its removed-project notice.
// A parked run with a dependency pending has its resume count reset.
// Its processes, session and window are also ended once per park.
// None is closed while a pass of it is in flight, its batten or child driver lock is held or a cancel is under way.
// A failed close is logged once per episode and tried again on the next tick.
// A nil CloseParked closes nothing.
// A parked run that waits on a project removed without landing gets one notice per such wait.
func (d *daemon) settleParkedRuns(ctx context.Context, now time.Time) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	for _, run := range d.runs {
		park := current.Runs[run.Slug].Park
		next := park
		// A pause of a parked run leaves its park mark, so the wait it noticed still stands.
		marked := run.Verdict.ParkedAt != ""
		switch {
		case !parked(run):
			next = ParkState{}
			if marked {
				next.RemovedNoticed = park.RemovedNoticed
			}
		case run.DependencyPending:
			next.Resumes, next.CapNoticed = 0, false
			_, inFlight := d.flights[run.Slug]
			if !park.Closed && d.deps.CloseParked != nil && !resuming(run, inFlight) && !run.CancelMarker {
				next.Closed = d.closeParked(ctx, now, run.Slug)
			}
		}
		if parked(run) || !marked {
			next.RemovedNoticed = d.noticeRemovedWait(ctx, run, park.RemovedNoticed)
		}
		if next.Resumes == 0 {
			// No cap notice is owed, so a later failure to post one is a new episode.
			d.parkCapNotices.Recover(run.Slug, "dobbyengine: the parked run's resume-cap notice is no longer owed", "slug", run.Slug)
		}
		if next == park {
			continue
		}
		if err := d.updatePark(run.Slug, func(p *ParkState) { *p = next }); err != nil {
			return err
		}
	}
	return nil
}

// noticeRemovedWait sends the notice of a parked run that waits on a project removed without landing.
// noticed is the notice the run's park memory holds, and the notice to remember in its place is returned.
// A notice already remembered is not sent again, and one that did not go out is not remembered.
// None goes for a run another machine owns or one a cancel is under way for.
func (d *daemon) noticeRemovedWait(ctx context.Context, run RunView, noticed string) string {
	notice := run.Verdict.ParkedForGood(run.Slug)
	if notice == "" {
		d.parkRemovedNotices.Recover(run.Slug, "dobbyengine: the parked run's removed-project notice is no longer owed", "slug", run.Slug)
		return ""
	}
	if notice == noticed || run.OwnedElsewhere || run.CancelMarker {
		return noticed
	}
	told, err := d.tellParked(ctx, run.Slug, fmt.Sprintf("%s %s: %s", runNoticePrefix, run.Slug, notice))
	if err != nil {
		d.parkRemovedNotices.Fail(run.Slug, "dobbyengine: the parked run's removed-project notice did not go out; the next tick tries again", "slug", run.Slug, "error", err)
	}
	if !told {
		return noticed
	}
	d.parkRemovedNotices.Recover(run.Slug, "dobbyengine: the parked run's removed-project notice is sent", "slug", run.Slug)
	return notice
}

// closeParked ends the processes, session and window of the parked run slug.
// It reports whether the close succeeded.
func (d *daemon) closeParked(ctx context.Context, now time.Time, slug string) bool {
	if err := d.deps.CloseParked(ctx, slug); err != nil {
		d.parkCloses.Fail(slug, "dobbyengine: a parked run's session could not be closed; the next tick tries again", "slug", slug, "error", err)
		return false
	}
	d.parkCloses.Recover(slug, "dobbyengine: a parked run's session closes again", "slug", slug)
	d.logLine(now, "close parked "+slug)
	return true
}

// resumeParkedRuns resumes each listed parked run that nothing holds, ahead of any new start.
// A resume needs no pending dependency over the run's current depends_on and nothing resuming the run already.
// It also needs a verdict that waits on the park alone, no cancel under way and no pause or hold covering the run.
// Each resume spawns the run's pass.
// A spawned pass counts toward the resume cap and takes a slot under beam.max_runs before the next run is weighed.
// It takes one under beam.hub_max_runs too.
// So with more runs ready than free slots under either cap, only as many as are free resume.
// The rest stay first in line.
// A hub read that fails resumes nothing and is logged once per episode.
// A spawn that fails neither counts nor takes a slot, and is a failing pass of the run.
// A run resumed Deps.ParkResumeCap times with its park mark still committed is resumed no more.
// One dead-driver notice then names the cap and the way forward.
// A nil ResumePass resumes nothing, and so does a step while the catch-up from origin is owed or the passes are held.
// A run a panicked or given-up pass halts is not resumed.
func (d *daemon) resumeParkedRuns(ctx context.Context, now time.Time) error {
	if d.catchUpOwed || d.passesHeld || d.deps.ResumePass == nil {
		return nil
	}
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml: %w", err)
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	running := d.runsInFlight(current)
	var hub *HubSlots
	for _, run := range d.runs {
		_, inFlight := d.flights[run.Slug]
		rs := current.Runs[run.Slug]
		if !awaitingResume(run, inFlight) || run.CancelMarker || run.Verdict.Reason != runfsm.ReasonParked || rs.OwnedElsewhere || d.panicHalted[run.Slug] {
			continue
		}
		covered, err := d.deps.PauseCovers(run.Slug)
		if err != nil {
			return fmt.Errorf("read the pause record: %w", err)
		}
		if covered {
			continue
		}
		if rs.Park.Resumes >= d.deps.ParkResumeCap {
			if !rs.Park.CapNoticed {
				d.noticeParkResumeCap(ctx, run, rs.Park.Resumes)
			}
			continue
		}
		if running >= cfg.MaxRuns {
			break
		}
		if d.deps.HubSlots != nil {
			if hub == nil {
				read, err := d.deps.HubSlots()
				if err != nil {
					d.hubRead.Fail("dobbyengine: the runs in flight across the hub are unreadable; the dobby resumes no parked run", "worktree", d.geom.WorktreeName, "error", err)
					break
				}
				d.hubRead.Recover("dobbyengine: the runs in flight across the hub read again", "worktree", d.geom.WorktreeName)
				hub = &read
			}
			if d.hubCapHolds(*hub, running, now) {
				break
			}
		}
		exit, err := d.deps.ResumePass(run.Slug)
		if err != nil {
			d.passExited(run.Slug, true, 1, err.Error(), now)
			continue
		}
		running++
		d.busy = true
		d.logLine(now, "resume parked "+run.Slug)
		d.flights[run.Slug] = flight{exit: exit, full: true, historyLen: run.HistoryLen, producer: run.Producer}
		if err := d.updatePark(run.Slug, func(p *ParkState) { p.Resumes, p.Closed = p.Resumes+1, false }); err != nil {
			return err
		}
	}
	return nil
}

// noticeParkResumeCap sends the dead-driver notice of a run still parked after the given number of resumes.
// Once the notice is batched or sent, the cap is remembered as noticed.
func (d *daemon) noticeParkResumeCap(ctx context.Context, run RunView, resumes int) {
	row := run.Verdict.ParkedAt
	line := fmt.Sprintf("%s %s: parked at %s; driver dead: resumed %d times, the cap of %d, with the park mark still committed; "+
		"way forward: run `lym loom goto --to %s` in the task worktree, which clears the park mark and leaves the run paused, then `lym loom resume`",
		runNoticePrefix, run.Slug, row, resumes, d.deps.ParkResumeCap, row)
	told, err := d.tellParked(ctx, run.Slug, line)
	if err != nil {
		d.parkCapNotices.Fail(run.Slug, "dobbyengine: the parked run's resume-cap notice did not go out; the next tick tries again", "slug", run.Slug, "error", err)
	}
	if !told {
		return
	}
	if err := d.updatePark(run.Slug, func(p *ParkState) { p.CapNoticed = true }); err != nil {
		d.parkCapNotices.Fail(run.Slug, "dobbyengine: the parked run's noticed resume cap could not be recorded; the next tick sends it again", "slug", run.Slug, "error", err)
		return
	}
	d.parkCapNotices.Recover(run.Slug, "dobbyengine: the parked run's resume-cap notice is sent and recorded", "slug", run.Slug)
}

// tellParked sends line, a notice of the parked run slug, and reports whether it was batched or sent.
// Under the batched report it is recorded as a batched run-notice event in place of a post.
// Otherwise it goes through the run notices' Post seam, else through Deps.Notice, and is recorded as a wake.
// With neither seam it goes nowhere.
func (d *daemon) tellParked(ctx context.Context, slug, line string) (told bool, err error) {
	if d.batchEvent(hubevents.KindRunNotice, slug, eventText(line), hubevents.ClassRunNotice) {
		return true, nil
	}
	switch {
	case d.deps.RunNotices.Post != nil:
		err = d.deps.RunNotices.Post(ctx, slug, line)
	case d.deps.Notice != nil:
		err = d.deps.Notice(ctx, line)
	default:
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_ = d.recordRunEvent(hubevents.KindRunNotice, slug, eventText(line), hubevents.ClassRunNotice, hubevents.DeliveryWake)
	return true, nil
}

// updatePark applies mutate to the park memory of slug's run entry in the state record.
func (d *daemon) updatePark(slug string, mutate func(*ParkState)) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		rs := s.Runs[slug]
		mutate(&rs.Park)
		s.Runs[slug] = rs
		return nil
	})
}
