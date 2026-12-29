// operatorhold.go tells of a goal project that is on hold for a step only the operator can take.
// The operator gets one knock-off post for each such step.
// The orch gets one notice when a step opens and one when all are done.
// It also has the board record the stretches in which nothing can work towards a goal.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// StepTold is who was told that a project waits for one step of the operator's.
// It is kept so a restarted dobby tells no one twice.
type StepTold struct {
	// Orch and Slack report who was told.
	Orch  bool `json:"orch,omitempty"`
	Slack bool `json:"slack,omitempty"`
	// At is when the Slack post went out, zero when none did.
	At time.Time `json:"at,omitzero"`
}

// tellOperatorHolds tells the operator and the orch of each step a goal of this dobby waits for the operator to take.
// Each step is told once.
// Once no step holds a project any longer, the orch is told that its work goes on.
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) tellOperatorHolds(ctx context.Context, now time.Time, tasks []TaskView) {
	const readKey = "hold|state"
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.waitFailures.Fail(readKey, "dobbyengine: the state record is unreadable, so no hold for the operator is told", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.waitFailures.Recover(readKey, "dobbyengine: the state record reads again for the holds for the operator", "worktree", d.geom.WorktreeName)

	forgotten := maps.Clone(current.OperatorHolds)
	for _, project := range d.evaluatedHere(tasks) {
		delete(forgotten, project.Slug)
		told := current.OperatorHolds[project.Slug]
		next, err := d.tellOperatorHold(ctx, now, project, told)
		if !maps.Equal(told, next) {
			err = errors.Join(err, d.keepOperatorHold(project.Slug, next))
		}
		d.settleOperatorHold(project.Slug, err)
	}
	for _, slug := range slices.Sorted(maps.Keys(forgotten)) {
		d.settleOperatorHold(slug, d.keepOperatorHold(slug, nil))
	}
}

// tellOperatorHold tells what told, the memory of project by step, still lacks of the steps project waits for.
// It returns the memory after that.
func (d *daemon) tellOperatorHold(ctx context.Context, now time.Time, project TaskView, told map[string]StepTold) (map[string]StepTold, error) {
	next := map[string]StepTold{}
	var failures []error
	for _, step := range project.OperatorSteps {
		memory := told[step.Slug]
		if !memory.Slack && d.deps.KnockOff.Slack != nil {
			line := operatorHoldPost(project.Slug, step)
			if err := d.deps.KnockOff.Slack(ctx, line); err != nil {
				failures = append(failures, err)
			} else {
				memory.Slack, memory.At = true, now
				d.recordEvent(hubevents.KindKnockOff, project.Slug, eventText(line))
			}
		}
		if !memory.Orch {
			err := d.deps.Notice(ctx, operatorHoldNotice(project.Slug, step))
			memory.Orch = err == nil
			failures = append(failures, err)
		}
		next[step.Slug] = memory
	}
	workEnded := len(project.BudgetReached) > 0 || project.Round.Reached
	if len(next) > 0 || len(told) == 0 || workEnded {
		return next, errors.Join(failures...)
	}
	line := fmt.Sprintf("project %s goes on: the operator has taken %s; lift the hold of each run a step stopped with `lym tender resume <run>`, "+
		"resume it with `lym loom resume` in its worktree, and answer each question that waited for a step",
		project.Slug, strings.Join(slices.Sorted(maps.Keys(told)), ", "))
	if err := d.deps.Notice(ctx, line); err != nil {
		return told, err
	}
	return next, nil
}

// operatorHoldPost renders the knock-off post that tells the operator that project waits for step.
func operatorHoldPost(project string, step boardengine.OperatorStep) string {
	return fmt.Sprintf("%s %s %s: the project is on hold for a step only you can take: %s; "+
		"way forward: take the step the note `lym board get %s` describes, then close it with %s, and the project goes on by itself",
		knockOffPrefix, project, step.Slug, oneLineCut(step.Title, runNoticeErrorMax), step.Slug, CloseOperatorStepNote(step.Slug))
}

// operatorHoldNotice renders the notice that tells the orch that project waits for step.
func operatorHoldNotice(project string, step boardengine.OperatorStep) string {
	return fmt.Sprintf("project %s is on hold for the operator, who has been told of the step %s: %s; its running tasks finish, no new one starts, "+
		"and the project goes on by itself once that note is closed; write no final report; if you may take the step yourself, take it and close the note",
		project, step.Slug, oneLineCut(step.Title, runNoticeErrorMax))
}

// keepOperatorHold records told as the memory of the project slug; an empty told forgets it.
func (d *daemon) keepOperatorHold(slug string, told map[string]StepTold) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if len(told) == 0 {
			delete(s.OperatorHolds, slug)
			return nil
		}
		if s.OperatorHolds == nil {
			s.OperatorHolds = map[string]map[string]StepTold{}
		}
		s.OperatorHolds[slug] = told
		return nil
	})
}

// settleOperatorHold opens the failure episode of the project slug's hold on an error, and ends it on nil.
func (d *daemon) settleOperatorHold(slug string, err error) {
	key := slug + "|hold"
	if err != nil {
		d.waitFailures.Fail(key, "dobbyengine: a hold for the operator was not told to everyone; the next tick tries again", "project", slug, "error", err)
		return
	}
	d.waitFailures.Recover(key, "dobbyengine: the project's hold for the operator is settled again", "project", slug)
}

// recordGoalIdle has the board record whether anything can work towards each goal of this dobby at now.
// Nothing can while the project is on hold for the operator or every agent at work waits for a usage limit.
// Nothing can while the machine sleeps either.
// The board is written only when a stretch begins, ends or is new.
// What fails is tried again on the next tick, and logged once per episode.
// It reports whether it wrote to the board, and whether a reading could not be recorded.
func (d *daemon) recordGoalIdle(now time.Time, tasks []TaskView) (wrote, failed bool) {
	projects := d.evaluatedHere(tasks)
	if d.deps.Goals.RecordIdle == nil || len(projects) == 0 {
		return false, false
	}
	current, _, err := ReadState(d.geom.StatePath)
	d.settleGoalIdle("", err)
	if err != nil {
		return false, true
	}
	for _, project := range projects {
		idle := len(project.OperatorSteps) > 0 || d.waitsForUsage(project.Slug, tasks, current)
		if _, changed := boardengine.NextGoalIdle(project.GoalIdle, project.GoalApproved, now, idle, current.Sleeps); changed {
			err := d.deps.Goals.RecordIdle(project.Slug, now, idle, current.Sleeps)
			d.settleGoalIdle(project.Slug, err)
			wrote, failed = wrote || err == nil, failed || err != nil
		}
	}
	return wrote, failed
}

// settleGoalIdle opens the failure episode of the record of the project slug's idle time on an error, and ends it on nil.
// The empty slug is the read of the state record all of them need.
func (d *daemon) settleGoalIdle(slug string, err error) {
	key := slug + "|goal-idle"
	if err != nil {
		d.waitFailures.Fail(key, "dobbyengine: the time nothing could work towards a goal was not recorded; the next tick tries again", "project", slug, "error", err)
		return
	}
	d.waitFailures.Recover(key, "dobbyengine: the time nothing can work towards the goal is recorded again", "project", slug)
}

// waitsForUsage reports whether every agent at work under project waits for a usage limit to reset.
// With no run at work, it reports whether a task of the project waits for an account with room.
func (d *daemon) waitsForUsage(project string, tasks []TaskView, current State) bool {
	projectOf := memberProjects(tasks)
	for slug, f := range d.flights {
		if f.first && standsUnder(projectOf, slug, project) {
			return false
		}
	}
	limited := false
	for _, run := range d.knownRuns() {
		if !standsUnder(projectOf, run.Slug, project) || !atWork(run, current) {
			continue
		}
		if !d.limitedRuns[run.Slug] {
			return false
		}
		limited = true
	}
	return limited || slices.ContainsFunc(tasks, func(task TaskView) bool {
		return current.Starts[task.Slug].AccountWait != nil && standsUnder(projectOf, task.Slug, project)
	})
}

// atWork reports whether run is driven and its child has not stopped, as current last saw the child.
func atWork(run RunView, current State) bool {
	child := current.Runs[run.Slug].Notice.ChildState
	return run.State == runStateRunning && !run.CancelMarker && !run.EntryEnded && !parked(run) && (child == "" || child == childStateRunning)
}

// standsUnder reports whether the entry slug belongs to project or to a project under it.
// projectOf maps each entry's slug to that of the project it belongs to.
func standsUnder(projectOf map[string]string, slug, project string) bool {
	for range projectOf {
		slug = projectOf[slug]
		if slug == "" || slug == project {
			return slug == project
		}
	}
	return false
}
