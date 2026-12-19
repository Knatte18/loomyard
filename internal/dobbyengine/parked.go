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
// A run that no longer reads parked drops it.
type ParkState struct {
	// Closed reports whether the run's processes, session and window were ended in its current park.
	Closed bool `json:"closed,omitempty"`
	// Resumes counts the resume passes spawned since the run last read unparked or with a dependency pending.
	Resumes int `json:"resumes,omitempty"`
	// CapNoticed reports whether the notice of Resumes reaching the cap went out or was left to the batched report.
	CapNoticed bool `json:"cap_noticed,omitempty"`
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
// Such a run takes no slot under beam.max_runs until a resume gives it one.
func awaitingResume(run RunView, inFlight bool) bool {
	return parked(run) && !run.DependencyPending && !resuming(run, inFlight)
}

// ParkedHoldsNoSlot reports whether run, as a reader outside its dobby sees it, is parked and holds no slot.
// It holds none while a dependency of its entry is pending.
// Once none is pending, it holds none while neither its batten nor its child driver lock is held.
// Then nothing resumes it.
// It is the slot rule beam.hub_max_runs counts the runs of the hub's other dobbies by.
func ParkedHoldsNoSlot(run RunView) bool {
	return parked(run) && (run.DependencyPending || !resuming(run, false))
}

// settleParkedRuns keeps the park memory of each listed run and closes the parked runs that wait on a dependency.
// A run that no longer reads parked drops its memory, so its next park is closed and counted afresh.
// A parked run with a dependency pending has its resume count reset.
// Its processes, session and window are also ended once per park through Deps.CloseParked.
// None is closed while a pass of it is in flight, its batten or child driver lock is held or a cancel is under way.
// A failed close is logged once per episode and tried again on the next tick.
// A nil CloseParked closes nothing.
func (d *daemon) settleParkedRuns(ctx context.Context, now time.Time) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	for _, run := range d.runs {
		park := current.Runs[run.Slug].Park
		next := park
		switch {
		case !parked(run):
			next = ParkState{}
		case run.DependencyPending:
			next.Resumes, next.CapNoticed = 0, false
			_, inFlight := d.flights[run.Slug]
			if !park.Closed && d.deps.CloseParked != nil && !resuming(run, inFlight) && !run.CancelMarker {
				next.Closed = d.closeParked(ctx, now, run.Slug)
			}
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

// closeParked ends the processes, session and window of the parked run slug through Deps.CloseParked.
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

// resumeParkedRuns resumes each listed parked run that nothing holds, before the start step starts any task.
// A resume needs no pending dependency over the run's current depends_on and nothing resuming the run already.
// It also needs a verdict that waits on the park alone, no cancel under way and no pause or hold covering the run.
// Each resume spawns the run's pass through Deps.ResumePass.
// A spawned pass counts toward the resume cap and takes a slot under beam.max_runs before the next run is weighed.
// It takes one under beam.hub_max_runs too, which Deps.HubSlots reads once, only when a resume is about to go ahead.
// So with more runs ready than free slots under either cap, only as many as are free resume.
// The rest stay first in line.
// A hub read that fails resumes nothing and is logged once per episode.
// A spawn that fails neither counts nor takes a slot, and is a failing pass of the run.
// A run resumed Deps.ParkResumeCap times with its park mark still committed is resumed no more.
// One dead-driver notice then names the cap and the way forward.
// A nil ResumePass resumes nothing, and so does a step while the catch-up from origin is owed or the passes are held.
// A run a panicked pass halts is not resumed.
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
// Under the batched report it is recorded as a batched run-notice event in place of a post.
// Otherwise it goes through the run notices' Post seam, else through Deps.Notice, and is recorded as a wake.
// Either way the cap is then remembered as noticed.
func (d *daemon) noticeParkResumeCap(ctx context.Context, run RunView, resumes int) {
	row := run.Verdict.ParkedAt
	line := fmt.Sprintf("%s %s: parked at %s; driver dead: resumed %d times, the cap of %d, with the park mark still committed; "+
		"way forward: run `lym loom goto --to %s` in the task worktree, which clears the park mark and leaves the run paused, then `lym loom resume`",
		runNoticePrefix, run.Slug, row, resumes, d.deps.ParkResumeCap, row)
	if !d.batchEvent(hubevents.KindRunNotice, run.Slug, eventText(line), hubevents.ClassRunNotice) {
		var err error
		switch {
		case d.deps.RunNotices.Post != nil:
			err = d.deps.RunNotices.Post(ctx, run.Slug, line)
		case d.deps.Notice != nil:
			err = d.deps.Notice(ctx, line)
		default:
			return
		}
		if err != nil {
			d.parkCapNotices.Fail(run.Slug, "dobbyengine: the parked run's resume-cap notice did not go out; the next tick tries again", "slug", run.Slug, "error", err)
			return
		}
		_ = d.recordRunEvent(hubevents.KindRunNotice, run.Slug, eventText(line), hubevents.ClassRunNotice, hubevents.DeliveryWake)
	}
	if err := d.updatePark(run.Slug, func(p *ParkState) { p.CapNoticed = true }); err != nil {
		d.parkCapNotices.Fail(run.Slug, "dobbyengine: the parked run's noticed resume cap could not be recorded; the next tick sends it again", "slug", run.Slug, "error", err)
		return
	}
	d.parkCapNotices.Recover(run.Slug, "dobbyengine: the parked run's resume-cap notice is sent and recorded", "slug", run.Slug)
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
