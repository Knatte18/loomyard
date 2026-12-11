// reportflush.go holds the dobby's batched report.
// It decides whether a run event of a batchable class wakes the orch or waits as a batched event.
// It also flushes every batched event of the dobby's runs to the orch in one mail per beam.report_batch_min.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// reportPrefix is the literal the report mail begins with, so the orch can tell the mail from operator input.
const reportPrefix = "[dobby report]"

// ReportDeps are the seams of the batched report, which the hub wiring gives to every dobby.
type ReportDeps struct {
	// Level reads the beam.autonomy level of the run slug, at which the settlement table's orch-wake row is asked.
	// A failed read is an error, never a level; a nil Level reads no level, so every event wakes the orch.
	Level func(slug string) (AutonomyLevel, error)
	// Post carries one report mail for the nearest live orch; a nil Post sends no report.
	// The hub wiring hands the mail to the dobby's autonomy module, which sends it on to that orch.
	Post func(ctx context.Context, mail string) error
}

// ReportMark is the batched report's memory, a never-tracked cache at Geometry.ReportMarkPath.
type ReportMark struct {
	// Since is when the mark was made, the dobby's start; the flush lists no event stamped before it.
	Since time.Time `json:"since"`
	// Flushed is when the last flush ended with nothing left to send.
	Flushed time.Time `json:"flushed"`
	// Reported holds the ids of the events a sent report listed that the event record still holds.
	Reported []string `json:"reported,omitempty"`
}

// batchEvent records the event of kind and class about the run slug as batched when its delivery reads batched.
// It reports whether it did, so the caller sends no line for it.
// An append that fails reports false, and the caller sends the line at once.
func (d *daemon) batchEvent(kind, slug, what, class string) bool {
	if !d.deliversBatched(slug, class) {
		return false
	}
	return d.recordRunEvent(kind, slug, what, class, hubevents.DeliveryBatched) == nil
}

// deliversBatched reports whether an event of class about the run slug goes to the batched report at the run's level.
// A nil Report.Level reads no level.
func (d *daemon) deliversBatched(slug, class string) bool {
	var readLevel func() (AutonomyLevel, error)
	if d.deps.Report.Level != nil {
		readLevel = func() (AutonomyLevel, error) { return d.deps.Report.Level(slug) }
	}
	return d.deliversBatchedAt(class, readLevel)
}

// deliversBatchedAt reports whether an event of class goes to the batched report.
// Only a batchable class that the dobby's own beam.orch_wake_batched lists can.
// The settlement table's orch-wake row then answers at the level readLevel reads.
// Its setting verdict batches the event.
// A nil readLevel, or a level that does not read, answers the row's unread verdict,
// and a beam.yaml that does not load batches nothing.
func (d *daemon) deliversBatchedAt(class string, readLevel func() (AutonomyLevel, error)) bool {
	if !slices.Contains(hubevents.BatchableClasses(), class) {
		return false
	}
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		d.reportFailures.Fail("config", "dobbyengine: beam.yaml does not load, so every run event wakes the orch", "worktree", d.geom.WorktreeName, "error", err)
		return false
	}
	d.reportFailures.Recover("config", "dobbyengine: beam.yaml loads again for the run events' delivery", "worktree", d.geom.WorktreeName)
	if !slices.Contains(splitCommaList(cfg.OrchWakeBatched), class) {
		return false
	}
	var level AutonomyLevel
	read := false
	if readLevel != nil {
		var err error
		level, err = readLevel()
		read = err == nil
	}
	return stopclass.Decide(stopclass.ActionOrchWake, stopclass.Reading{Level: level, Read: read}) == stopclass.VerdictSetting
}

// reportFlush sends the orch one report mail listing every batched event of the dobby's scope not yet reported.
// It runs at most once per beam.report_batch_min, whatever the dobby's own level, and sends nothing while there is none.
// The scope is the events of the runs whose board parent is the dobby's worktree;
// an event with no slug, or whose slug the board no longer holds, is in scope when its beam names the worktree.
// So is an event whose beam is a project the board holds as done.
// Only that beam's own mark knows which of its events were mailed.
// A sent mail records a flush event whose what names the ids of the events the mail listed.
// The mark advances only once the mail went out, so a failed post is tried again on the next tick.
// A failure is logged once per episode.
func (d *daemon) reportFlush(ctx context.Context, now time.Time) {
	path := d.geom.ReportMarkPath
	if d.deps.Report.Post == nil || path == "" {
		return
	}
	mark, err := d.readReportMark(now)
	if err != nil {
		d.reportFailures.Fail("mark", "dobbyengine: the report mark does not read or write; no report this tick", "path", path, "error", err)
		return
	}
	d.reportFailures.Recover("mark", "dobbyengine: the report mark reads again", "path", path)
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		d.reportFailures.Fail("config", "dobbyengine: beam.yaml does not load, so no report this tick", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.reportFailures.Recover("config", "dobbyengine: beam.yaml loads again for the report", "worktree", d.geom.WorktreeName)
	if now.Sub(mark.Flushed) < time.Duration(cfg.ReportBatchMin)*time.Minute {
		return
	}
	listed, held, err := d.unreportedEvents(mark)
	if err != nil {
		d.reportFailures.Fail("read", "dobbyengine: the event record or the board does not read; no report this tick", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.reportFailures.Recover("read", "dobbyengine: the event record and the board read again for the report", "worktree", d.geom.WorktreeName)
	if len(listed) > 0 {
		if err := d.deps.Report.Post(ctx, reportMail(listed)); err != nil {
			d.reportFailures.Fail("post", "dobbyengine: the report mail did not go out; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
			return
		}
		d.reportFailures.Recover("post", "dobbyengine: the report mail goes out again", "worktree", d.geom.WorktreeName)
		ids := make([]string, len(listed))
		for i, event := range listed {
			ids[i] = event.ID
		}
		d.recordEvent(hubevents.KindReportFlush, "", hubevents.ReportFlushWhat(ids))
		d.logLine(now, fmt.Sprintf("reported %d batched events to the orch", len(listed)))
	}
	mark.Reported = slices.DeleteFunc(mark.Reported, func(id string) bool { return !held[id] })
	for _, event := range listed {
		mark.Reported = append(mark.Reported, event.ID)
	}
	mark.Flushed = now
	if err := state.WriteJSON(path, lockPath(path), mark); err != nil {
		logger.Warn("dobbyengine: the report mark was not written; the next flush may list its events again", "path", path, "error", err)
	}
}

// readReportMark reads the report mark, making it when it is absent or does not decode.
// A mark made fresh lists the events stamped from the dobby's start, or from now when the start is unknown.
func (d *daemon) readReportMark(now time.Time) (ReportMark, error) {
	path := d.geom.ReportMarkPath
	mark, found, err := state.ReadJSON[ReportMark](path, lockPath(path))
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the report mark does not decode and is made fresh", "path", path, "error", err)
		found, err = false, nil
	}
	if err != nil || found {
		return mark, err
	}
	start := d.started
	if start.IsZero() {
		start = now
	}
	mark = ReportMark{Since: start, Flushed: start}
	return mark, state.WriteJSON(path, lockPath(path), mark)
}

// unreportedEvents returns the batched events of the dobby's scope that the mark does not hold, in time order.
// It reads the events stamped from the mark's start, and also returns the ids of every event it read.
func (d *daemon) unreportedEvents(mark ReportMark) ([]hubevents.Event, map[string]bool, error) {
	span, err := hubevents.ReadSpan(d.geom.BoardDir, mark.Since)
	if err != nil {
		return nil, nil, err
	}
	parents := map[string]string{}
	doneProjects := map[string]bool{}
	if d.deps.Tasks != nil {
		tasks, err := d.deps.Tasks()
		if err != nil {
			return nil, nil, err
		}
		for _, task := range tasks {
			parents[task.Slug] = task.BoardParent
			if task.Kind == boardengine.KindProject && boardengine.IsDoneStatus(task.Status) {
				doneProjects[task.Slug] = true
			}
		}
	}
	held := make(map[string]bool, len(span.Events))
	var listed []hubevents.Event
	for _, event := range span.Events {
		held[event.ID] = true
		if event.Delivery == hubevents.DeliveryBatched && !slices.Contains(mark.Reported, event.ID) && reportScoped(event, parents, doneProjects, d.geom.WorktreeName) {
			listed = append(listed, event)
		}
	}
	return listed, held, nil
}

// reportScoped reports whether event belongs to the report of the dobby of worktree.
// parents maps each board entry's slug to its board parent's worktree.
// An event whose slug parents holds with a parent belongs to that parent, unless doneProjects holds its beam.
// Any other event belongs to its beam.
func reportScoped(event hubevents.Event, parents map[string]string, doneProjects map[string]bool, worktree string) bool {
	if parent := parents[event.Entry.Slug]; event.Entry.Slug != "" && parent != "" && !doneProjects[event.Beam] {
		return parent == worktree
	}
	return event.Beam == worktree
}

// reportMail is the report mail: a head line counting the events, then one line per event, oldest first.
// Each line names the event's run, or its beam for an event about no run.
// It also names the event's class, its actor and its why, which is the event's what when it records no why.
func reportMail(events []hubevents.Event) string {
	lines := []string{fmt.Sprintf("%s %d batched events since the last report:", reportPrefix, len(events))}
	for _, event := range events {
		subject := event.Entry.Slug
		if subject == "" {
			subject = event.Beam
		}
		why := event.Why
		if why == "" {
			why = event.What
		}
		lines = append(lines, fmt.Sprintf("- %s %s (%s): %s", subject, event.Class, event.Actor, why))
	}
	return strings.Join(lines, "\n")
}
