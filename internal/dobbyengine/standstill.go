// standstill.go keeps a goal project from standing still unseen.
// While the goal is not reached and nothing runs, it wakes the orch, then starts it anew, then tells the operator.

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
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// The awake times and the count that pace what a standstill calls for.
const (
	// standstillWakeAfter is how long a project stands still before its orch is woken.
	standstillWakeAfter = 5 * time.Minute
	// standstillPatience is how long each step gets to set the project going before the next one is taken.
	standstillPatience = 10 * time.Minute
	// standstillMaxWakes is how many times an orch that reads its mail is woken before it is started anew.
	standstillMaxWakes = 3
	// standstillTurnBound is how long after the first wake a turn in progress holds off a new start of the orch.
	standstillTurnBound = time.Hour
)

// StandstillState is the memory of one standstill of a goal project, kept so a restarted dobby goes on where it was.
type StandstillState struct {
	// Since is when the project was first seen standing still, and SteppedAt when the last step was taken.
	Since     time.Time `json:"since"`
	SteppedAt time.Time `json:"stepped_at,omitzero"`
	// Wakes counts the wakes of the orch, WokenAt is when the first was, and Restarted reports that it was started anew.
	Wakes     int       `json:"wakes,omitempty"`
	WokenAt   time.Time `json:"woken_at,omitzero"`
	Restarted bool      `json:"restarted,omitempty"`
	// Told reports that the orch started anew has been sent the line of the standstill.
	Told bool `json:"told,omitempty"`
	// Note is the slug of the operator's user note, empty before one is filed.
	Note string `json:"note,omitempty"`
	// Noted and Posted report that the note was filed and the Slack post went out.
	Noted  bool `json:"noted,omitempty"`
	Posted bool `json:"posted,omitempty"`
}

// standstillStep is the next thing a standstill calls for.
type standstillStep int

const (
	standstillWaits standstillStep = iota
	standstillWakes
	standstillRestarts
	standstillTells
)

// nextStandstillStep returns what the standstill memory calls for.
// awakeSince gives the awake time since an instant.
// orchLive is whether the orch runs, and orchReads whether it has read all its mail too.
// orchBusy is whether it is in the middle of a turn.
func nextStandstillStep(memory StandstillState, awakeSince func(time.Time) time.Duration, orchLive, orchReads, orchBusy bool) standstillStep {
	switch {
	case memory.Noted && memory.Posted:
		return standstillWaits
	case memory.Note != "":
		return standstillTells
	case memory.SteppedAt.IsZero() && awakeSince(memory.Since) < standstillWakeAfter,
		!memory.SteppedAt.IsZero() && awakeSince(memory.SteppedAt) < standstillPatience:
		return standstillWaits
	case memory.Restarted:
		return standstillTells
	case orchLive && (memory.Wakes == 0 || (orchReads && memory.Wakes < standstillMaxWakes)):
		return standstillWakes
	case orchLive && orchBusy && !memory.WokenAt.IsZero() && awakeSince(memory.WokenAt) < standstillTurnBound:
		return standstillWaits
	}
	return standstillRestarts
}

// watchStandstills takes the step each standstill of a goal project of this dobby calls for, where auto is on.
// A project that moves again has its standstill forgotten and its note closed.
// startsHeldBy gives the key under which this dobby starts no task, empty when it starts them.
// A wake that does not go out counts as sent, so the next step follows it.
// What else fails is tried again on the next tick, and each failure is logged once per episode.
func (d *daemon) watchStandstills(ctx context.Context, now time.Time, tasks []TaskView, startsHeldBy func() string) {
	const readKey = "standstill|state"
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.waitFailures.Fail(readKey, "dobbyengine: the state record is unreadable, so no standstill is judged", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.waitFailures.Recover(readKey, "dobbyengine: the state record reads again for the standstills", "worktree", d.geom.WorktreeName)

	standing := map[string]bool{}
	if projects := d.evaluatedHere(tasks); d.moduleRuns() && len(projects) > 0 {
		heldBy := startsHeldBy()
		for _, project := range projects {
			still, err := d.standsStill(project, tasks, current, heldBy)
			if err == nil && still {
				err = d.settleStandstill(ctx, now, project.Slug, tasks, current, heldBy)
			}
			// A project that could not be judged keeps its memory.
			standing[project.Slug] = still || err != nil
			d.reportStandstill(project.Slug, err)
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(current.Standstills)) {
		if !standing[slug] {
			d.reportStandstill(slug, d.endStandstill(ctx, slug, current.Standstills[slug]))
		}
	}
}

// standsStill reports whether nothing moves in project though its goal is not reached and nothing holds it on purpose.
// A run at work, a start in flight, a task that only waits for its turn and a wait for a usage limit all move it.
// A beam's run at work that holds no slot, as one does while it waits on its members, moves nothing.
// A task released to that beam that its board entry leaves ready counts as waiting for its turn.
// startsHeldBy is the key under which this dobby starts no task, empty when it starts them.
// No task it would start then waits for its turn, and under the hub's key no task at all does.
func (d *daemon) standsStill(project TaskView, tasks []TaskView, current State, startsHeldBy string) (bool, error) {
	if heldByGoal(project) || project.Round.Reached || project.Parked != "" || d.waitsForUsage(project.Slug, tasks, current) {
		return false, nil
	}
	covered, err := d.deps.PauseCovers(project.Slug)
	if err != nil || covered {
		return false, err
	}
	projectOf := memberProjects(tasks)
	waiting := d.beamsWaitingOnMembers(tasks, current)
	for slug, f := range d.flights {
		if (f.first || !waiting[slug]) && standsUnder(projectOf, slug, project.Slug) {
			return false, nil
		}
	}
	listed := map[string]bool{}
	for _, run := range d.knownRuns() {
		// A run whose status does not read has no state, so its board status judges it below.
		listed[run.Slug] = run.State != ""
		if !waiting[run.Slug] && standsUnder(projectOf, run.Slug, project.Slug) && atWork(run, current) {
			return false, nil
		}
	}
	for _, task := range tasks {
		if !standsUnder(projectOf, task.Slug, project.Slug) {
			continue
		}
		// A project entry's status reads as running while it only waits on its members, so a task's alone counts.
		state, _ := boardengine.RunStatusState(task.Status)
		runsElsewhere := task.Kind == boardengine.KindTask && state == runStateRunning && !listed[task.Slug]
		if runsElsewhere || (released(task, d.geom.WorktreeName) && task.HeldBy != "") {
			return false, nil
		}
		// A task released to a waiting beam waits for its turn under that beam's dobby.
		startsFrom := d.geom.WorktreeName
		if waiting[task.Parent] {
			startsFrom = task.Parent
		}
		start := current.Starts[task.Slug]
		held := startsHeldBy == keyName(HubMaxRunsKey) || startsHeldBy != "" && startsFrom == d.geom.WorktreeName
		if held || start.Refusal != "" || !start.NextTry.IsZero() || !readyToStart(task, startsFrom, false) {
			continue
		}
		paused, err := d.deps.PauseCovers(task.Slug)
		if err != nil {
			return false, err
		}
		if readyToStart(task, startsFrom, paused) {
			return false, nil
		}
	}
	return true, nil
}

// beamsWaitingOnMembers returns the slugs of the beam projects whose own run does not move their tasks:
// each whose run this dobby drives, at work but waiting on other entries, and each running one under those.
func (d *daemon) beamsWaitingOnMembers(tasks []TaskView, current State) map[string]bool {
	projects := map[string]bool{}
	for _, task := range tasks {
		if task.Kind == boardengine.KindProject {
			projects[task.Slug] = true
		}
	}
	var driven []string
	for _, run := range d.knownRuns() {
		if run.WaitsOnOthers && projects[run.Slug] && atWork(run, current) {
			driven = append(driven, run.Slug)
		}
	}
	projectOf := memberProjects(tasks)
	waiting := map[string]bool{}
	for _, task := range tasks {
		state, _ := boardengine.RunStatusState(task.Status)
		under := func(beam string) bool { return standsUnder(projectOf, task.Slug, beam) }
		if slices.Contains(driven, task.Slug) || projects[task.Slug] && state == runStateRunning && slices.ContainsFunc(driven, under) {
			waiting[task.Slug] = true
		}
	}
	return waiting
}

// settleStandstill takes the step the standstill of the project slug calls for at now, and records it.
func (d *daemon) settleStandstill(ctx context.Context, now time.Time, slug string, tasks []TaskView, current State, startsHeldBy string) error {
	memory, known := current.Standstills[slug]
	if !known {
		return d.keepStandstill(slug, &StandstillState{Since: now})
	}
	awakeSince := func(at time.Time) time.Duration { return pauserecord.AwakeSince(at, now, current.Sleeps) }
	live, reads, busy := d.ownOrchAnswers(ctx)
	line := d.standstillLine(slug, tasks, current, startsHeldBy)
	switch nextStandstillStep(memory, awakeSince, live, reads, busy) {
	case standstillWaits:
		if memory.Restarted && !memory.Told && memory.Note == "" {
			return d.tellNewOrch(ctx, slug, memory, line)
		}
	case standstillWakes:
		err := d.deps.Notice(ctx, line)
		if err != nil {
			err = fmt.Errorf("wake the orch: %w", err)
		}
		if memory.WokenAt.IsZero() {
			memory.WokenAt = now
		}
		memory.Wakes, memory.SteppedAt = memory.Wakes+1, now
		return errors.Join(err, d.keepStandstill(slug, &memory))
	case standstillRestarts:
		// The step is recorded first, so an orch that cannot be started is tried once and then told of.
		memory.Restarted, memory.SteppedAt = true, now
		if err := d.keepStandstill(slug, &memory); err != nil {
			return err
		}
		if err := d.restartOrch(now); err != nil {
			return errors.Join(err, d.tellStandstill(ctx, now, slug, memory))
		}
		return d.tellNewOrch(ctx, slug, memory, line)
	case standstillTells:
		return d.tellStandstill(ctx, now, slug, memory)
	}
	return nil
}

// tellNewOrch sends line to the orch started anew over the standstill of the project slug.
// It records on memory that the line went out.
func (d *daemon) tellNewOrch(ctx context.Context, slug string, memory StandstillState, line string) error {
	if err := d.deps.Notice(ctx, line); err != nil {
		return fmt.Errorf("tell the orch started anew: %w", err)
	}
	memory.Told = true
	return d.keepStandstill(slug, &memory)
}

// ownOrchAnswers reports whether the orch of the dobby's own worktree runs and whether it has read its mail too.
// It also reports whether that orch is in the middle of a turn.
// A reading that fails counts as a live orch that has read its mail and is in a turn.
func (d *daemon) ownOrchAnswers(ctx context.Context) (live, reads, busy bool) {
	if d.deps.KnockOff.OrchReading == nil {
		return true, true, false
	}
	reading, err := d.deps.KnockOff.OrchReading(ctx)
	if err != nil {
		return true, true, true
	}
	live = reading.Live && reading.Worktree == d.geom.WorktreeName
	return live, live && reading.UnreadSince.IsZero(), live && reading.TurnRunning
}

// restartOrch starts the orch of the dobby's own worktree anew.
func (d *daemon) restartOrch(now time.Time) error {
	if d.deps.Goals.RestartOrch == nil {
		return errors.New("start the orch anew: no restart is wired")
	}
	if err := d.deps.Goals.RestartOrch(); err != nil {
		return fmt.Errorf("start the orch anew: %w", err)
	}
	d.logLine(now, "orch started anew: a goal project stood still")
	return nil
}

// standstillLine renders the line that wakes the orch over the standstill of the project slug.
// It names the project's runs that have stopped, and startsHeldBy, the key that holds every start, when not empty.
func (d *daemon) standstillLine(slug string, tasks []TaskView, current State, startsHeldBy string) string {
	projectOf := memberProjects(tasks)
	waiting := d.beamsWaitingOnMembers(tasks, current)
	var stopped []string
	for _, run := range d.knownRuns() {
		if !waiting[run.Slug] && standsUnder(projectOf, run.Slug, slug) && !drivenNoFurther(run) && !run.EntryEnded {
			stopped = append(stopped, run.Slug)
		}
	}
	what := "no run of it is at work"
	if len(stopped) > 0 {
		what = "these runs of it have stopped: " + strings.Join(stopped, ", ")
	}
	if startsHeldBy != "" {
		what += fmt.Sprintf("; the dobby starts no task while %s is 0", startsHeldBy)
	}
	return fmt.Sprintf("project %s stands still: its goal is not reached, nothing runs, and %s; way forward: set it going now, "+
		"by settling what stopped, taking its open setup steps, releasing or filing the next task, or judging the open notes in it; "+
		"for a step only the operator can take, file a user note in the project, which puts it on hold; `lym board goal %s` shows where the goal stands",
		slug, what, slug)
}

// tellStandstill tells the operator that the project slug stands still though its orch was started anew.
// They get a user note outside the project, since one inside would put it on hold, and one Slack post.
func (d *daemon) tellStandstill(ctx context.Context, now time.Time, slug string, memory StandstillState) error {
	if memory.Note == "" {
		memory.Note = OperatorStepNote(slug, fmt.Sprintf("standstill-%d", now.Unix()))
		// The slug is recorded before the note is filed, so a crash between the two leaves a note that is closed.
		if err := d.keepStandstill(slug, &memory); err != nil {
			return err
		}
	}
	what := fmt.Sprintf("project %s has stood still since %s, and neither a wake nor a new start of its orch set it going",
		slug, memory.Since.UTC().Format(time.RFC3339))
	wayForward := fmt.Sprintf("see what holds the orch of the worktree %s with `lym reed attach` there, and where the goal stands with `lym board goal %s`",
		d.geom.WorktreeName, slug)
	var noteErr, postErr error
	if !memory.Noted && d.deps.WaitReminders.FileNote != nil {
		noteErr = d.deps.WaitReminders.FileNote(ctx, UserNote{
			Slug:  memory.Note,
			Title: fmt.Sprintf("Project %s stands still", slug),
			Body: fmt.Sprintf("%s.\n\nThe way forward: %s.\n\nlym closes this note once the project moves again.\n",
				strings.ToUpper(what[:1])+what[1:], wayForward),
			Why: what,
		})
	}
	memory.Noted = noteErr == nil
	if !memory.Posted && d.deps.KnockOff.Slack != nil {
		line := fmt.Sprintf("%s %s standstill: %s; way forward: %s", knockOffPrefix, slug, what, wayForward)
		if postErr = d.deps.KnockOff.Slack(ctx, line); postErr == nil {
			d.recordEvent(hubevents.KindKnockOff, slug, eventText(line))
		}
	}
	memory.Posted = postErr == nil
	return errors.Join(noteErr, postErr, d.keepStandstill(slug, &memory))
}

// endStandstill closes the note memory names, if any, and forgets the standstill of the project slug.
func (d *daemon) endStandstill(ctx context.Context, slug string, memory StandstillState) error {
	if memory.Note != "" && d.deps.WaitReminders.CloseNote != nil {
		if err := d.deps.WaitReminders.CloseNote(ctx, memory.Note); err != nil {
			return err
		}
	}
	return d.keepStandstill(slug, nil)
}

// keepStandstill records memory as the standstill of the project slug; a nil memory forgets it.
func (d *daemon) keepStandstill(slug string, memory *StandstillState) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if memory == nil {
			delete(s.Standstills, slug)
			return nil
		}
		if s.Standstills == nil {
			s.Standstills = map[string]StandstillState{}
		}
		s.Standstills[slug] = *memory
		return nil
	})
}

// reportStandstill opens the failure episode of the project slug's standstill on an error, and ends it on nil.
func (d *daemon) reportStandstill(slug string, err error) {
	key := slug + "|standstill"
	if err != nil {
		d.waitFailures.Fail(key, "dobbyengine: a standstill of a goal project was not settled", "project", slug, "error", err)
		return
	}
	d.waitFailures.Recover(key, "dobbyengine: the goal project's standstill is settled again", "project", slug)
}

// hubKeyHoldingEveryStart returns the key under which the hub lets this dobby start no task.
// It returns "" when the hub allows a start or does not read.
// A nil read makes it read the hub's slots itself.
func (d *daemon) hubKeyHoldingEveryStart(read *HubSlots) string {
	if read == nil {
		if d.deps.HubSlots == nil {
			return ""
		}
		slots, err := d.deps.HubSlots()
		if err != nil {
			return ""
		}
		read = &slots
	}
	if read.MaxRuns == 0 {
		return keyName(HubMaxRunsKey)
	}
	return ""
}
