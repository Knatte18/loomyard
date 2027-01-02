// holdreminder.go lifts each hold that waits for a board entry once that entry has landed.
// It reminds the orch of every other hold, and of each stop that waits for the operator's answer.
//
// The hold reminders:
//
//   - At most once a minute the dobby reads the pause over each listed run that is neither ended nor under a cancel,
//     and that this machine owns.
//     While a hub-wide pause stands it reads none.
//   - A hold that names a board entry is lifted through Deps.LiftLandedHold once the board reads the entry as done.
//     The orch gets one line, since a run that stands stopped is its to resume.
//     An entry that is abandoned or gone from the board gets a reminder at once, and then one every four hours.
//     A lift that keeps failing is tried at each check, and the orch hears of it every four hours.
//   - A hold that names a step of the operator gets a reminder every four hours.
//     One that names a time gets its first when the time has come, and then one every four hours.
//     One that names nothing gets a reminder once a day.
//   - A halt whose knock-off post the state record holds open, with no pause over its run, gets one every four hours.
//   - Each reminder goes through Deps.Notice, whether the operator is present or away, and nothing goes to Slack.
//   - The run's entry of the state record remembers the hold or halt and its last reminder, so a restart repeats none.
//     A hold set anew with another reason or lift counts as a new one.

package dobbyengine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// holdReminderInterval is the gap between two reminders of a hold that names what lifts it, or of a stop.
	holdReminderInterval = 4 * time.Hour
	// unnamedHoldReminderInterval is the gap between two reminders of a hold that names nothing.
	unnamedHoldReminderInterval = 24 * time.Hour
)

// HoldReminderState is the dobby's memory of the hold or stop of a run it reminds the orch of.
// The zero value means the run stands in neither.
type HoldReminderState struct {
	// Key names the hold or the halt.
	Key string `json:"key,omitempty"`
	// Since is when the dobby first saw it.
	Since time.Time `json:"since,omitzero"`
	// RemindedAt is when the last reminder of it went out, zero before the first.
	RemindedAt time.Time `json:"reminded_at,omitzero"`
	// LiftLine is the line about a lifted hold that the orch has not got yet.
	LiftLine string `json:"lift_line,omitempty"`
}

// standingWait is a hold or a stop the orch is reminded of.
// The zero value is none.
type standingWait struct {
	// key names the hold or the halt.
	key string
	// first is when its first reminder is due; zero means every after the dobby first saw it.
	first time.Time
	// every is the gap between two reminders.
	every time.Duration
	// line is the reminder.
	line string
}

// due reports whether a reminder of w is due at now, given memory, which is of w.
func (w standingWait) due(now time.Time, memory HoldReminderState) bool {
	next := memory.Since.Add(w.every)
	if !w.first.IsZero() {
		next = w.first
	}
	if !memory.RemindedAt.IsZero() {
		next = memory.RemindedAt.Add(w.every)
	}
	return !now.Before(next)
}

// holdReminders checks the holds and the stops of the listed runs, at most once per waitCheckInterval.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) holdReminders(ctx context.Context, now time.Time) {
	if d.deps.LiftLandedHold == nil || d.deps.RunNotices.Pause == nil || !waitCheckDue(now, d.lastHoldCheck) {
		return
	}
	d.lastHoldCheck = now
	paused, err := d.deps.PauseCovers("")
	if !d.holdStepDone("|pause", "read the hub's pause", err) || paused {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if !d.holdStepDone("|state", "read the state record", err) {
		return
	}
	statuses := sync.OnceValues(d.entryStatuses)
	for _, run := range d.runs {
		recorded := current.Runs[run.Slug]
		if run.CancelMarker || drivenNoFurther(run) || recorded.OwnedElsewhere {
			continue
		}
		next := d.remindOfHold(ctx, now, run.Slug, recorded, statuses)
		if next == recorded.HoldReminder {
			continue
		}
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			if s.Runs == nil {
				s.Runs = map[string]RunState{}
			}
			state := s.Runs[run.Slug]
			state.HoldReminder = next
			s.Runs[run.Slug] = state
			return nil
		})
		d.holdStepDone(run.Slug+"|memory", "record the reminder of a hold", err)
	}
}

// holdStepDone reports whether err is nil.
// It logs the start and the end of each episode of failures of the step what, by key.
func (d *daemon) holdStepDone(key, what string, err error) bool {
	if err != nil {
		d.holdFailures.Fail(key, "dobbyengine: a step of the hold reminders failed; the next check tries again", "step", what, "key", key, "error", err)
		return false
	}
	d.holdFailures.Recover(key, "dobbyengine: a step of the hold reminders succeeds again", "step", what, "key", key)
	return true
}

// entryStatuses returns the status of every entry of the board by slug, empty for an entry with none.
func (d *daemon) entryStatuses() (map[string]string, error) {
	entries, err := d.deps.Tasks()
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]string, len(entries))
	for _, entry := range entries {
		statuses[entry.Slug] = ""
		if entry.Status != nil {
			statuses[entry.Slug] = *entry.Status
		}
	}
	return statuses, nil
}

// remindOfHold lifts the hold of the run slug when its entry has landed, or sends the reminder that is due.
// It returns the run's memory after that, given recorded.
// statuses reads the status of each board entry by slug.
// A pause or board that does not read, and an adopt's hold, leave the memory as it is.
func (d *daemon) remindOfHold(ctx context.Context, now time.Time, slug string, recorded RunState, statuses func() (map[string]string, error)) HoldReminderState {
	memory := recorded.HoldReminder
	if memory.LiftLine != "" {
		if !d.post(ctx, memory.LiftLine) {
			return memory
		}
		memory.LiftLine = ""
	}
	pause, err := d.deps.RunNotices.Pause(slug)
	if !d.holdStepDone(slug+"|pause", "read the run's pause", err) || pause.Held {
		return memory
	}
	var wait standingWait
	switch landed := pause.HoldLift.Landed; {
	case pause.HoldReason != "" && landed != "":
		byEntry, err := statuses()
		if !d.holdStepDone("|board", "read the board", err) {
			return memory
		}
		status, onBoard := byEntry[landed]
		if onBoard && status == boardengine.StatusDone {
			lifted, err := d.deps.LiftLandedHold(slug, landed)
			if lifted {
				return d.tellLifted(ctx, now, slug, landed)
			}
			if !d.holdStepDone(slug+"|lift", "lift the hold of a landed entry", err) {
				wait = unliftedHold(slug, pause, err)
			}
		} else if !onBoard || status == boardengine.StatusAbandoned {
			wait = hopelessHold(now, slug, pause)
		}
	case pause.HoldReason != "":
		wait = heldRun(slug, pause)
	case !pause.Covered:
		wait = stoppedRun(slug, recorded.KnockOff.Posts)
	}
	if wait.key == "" {
		return HoldReminderState{}
	}
	if memory.Key != wait.key {
		memory = HoldReminderState{Key: wait.key, Since: now}
	}
	if wait.due(now, memory) && d.post(ctx, wait.line) {
		memory.RemindedAt = now
		d.logLine(now, "hold reminder: "+wait.line)
	}
	return memory
}

// tellLifted records that the hold of slug was lifted since the entry landed has landed, and tells the orch.
// It returns the run's memory, which keeps the line while it has not gone out.
func (d *daemon) tellLifted(ctx context.Context, now time.Time, slug, landed string) HoldReminderState {
	d.holdFailures.Recover(slug+"|lift", "dobbyengine: the hold of a landed entry is lifted", "slug", slug)
	d.recordEvent(hubevents.KindSettle, slug, "hold lifted: "+landed+" has landed")
	line := fmt.Sprintf("%s %s: %s has landed, so lym lifted the hold that waited for it; "+
		"a run still running goes on by itself, and you resume one that stands stopped",
		runNoticePrefix, slug, landed)
	d.logLine(now, "hold lifted: "+line)
	if !d.post(ctx, line) {
		return HoldReminderState{LiftLine: line}
	}
	return HoldReminderState{}
}

// holdKey returns the key of the hold pause describes.
func holdKey(pause pauserecord.Coverage) string {
	lift := pause.HoldLift
	return fmt.Sprintf("hold|%d|%s|%s|%s|%d", pause.Entry.PausedAt.Unix(), pause.HoldReason, lift.Landed, lift.Step, lift.At.Unix())
}

// holdOpening returns the start of each line about the hold of slug that pause describes:
// since when the run is held, and for what reason.
func holdOpening(slug string, pause pauserecord.Coverage) string {
	return fmt.Sprintf("%s %s has been held since %s (%s)",
		runNoticePrefix, slug, pause.Entry.PausedAt.UTC().Format(time.RFC3339), oneLineCut(pause.HoldReason, runNoticeErrorMax))
}

// heldRun returns the wait of a hold of slug that names no board entry.
func heldRun(slug string, pause pauserecord.Coverage) standingWait {
	wait := standingWait{key: holdKey(pause), every: holdReminderInterval}
	opening := holdOpening(slug, pause)
	resume := fmt.Sprintf("lift it with `lym tender resume %s`", slug)
	switch lift := pause.HoldLift; {
	case lift.Step != "":
		wait.line = fmt.Sprintf("%s, and the hold waits for a step of the operator: %s; way forward: find out whether the step is taken, and if it is, %s",
			opening, oneLineCut(lift.Step, runNoticeErrorMax), resume)
	case !lift.At.IsZero():
		wait.first = lift.At
		wait.line = fmt.Sprintf("%s, and the time the hold waits for, %s, has come; way forward: %s, or set the hold again with a later --until",
			opening, lift.At.UTC().Format(time.RFC3339), resume)
	default:
		wait.every = unnamedHoldReminderInterval
		wait.line = fmt.Sprintf("%s, and the hold names nothing that lifts it; way forward: %s, or set it again with --until-landed, --until-step or --until",
			opening, resume)
	}
	return wait
}

// hopelessHold returns the wait, due at now, of a hold of slug whose board entry is abandoned or gone.
func hopelessHold(now time.Time, slug string, pause pauserecord.Coverage) standingWait {
	return standingWait{
		key: holdKey(pause) + "|gone", first: now, every: holdReminderInterval,
		line: fmt.Sprintf("%s, and the hold waits for %s to land, which is abandoned or no longer on the board; "+
			"way forward: find out whether it landed, then lift the hold with `lym tender resume %s`, or set it again for what it waits for now",
			holdOpening(slug, pause), pause.HoldLift.Landed, slug),
	}
}

// unliftedHold returns the wait of a hold of slug whose board entry has landed while its lift fails with err.
func unliftedHold(slug string, pause pauserecord.Coverage, err error) standingWait {
	return standingWait{
		key: holdKey(pause) + "|unlifted", every: holdReminderInterval,
		line: fmt.Sprintf("%s, and %s, which the hold waited for, has landed, but lym cannot lift the hold: %s; way forward: fix the cause, or lift it with `lym tender resume %s`",
			holdOpening(slug, pause), pause.HoldLift.Landed, oneLineCut(err.Error(), runNoticeErrorMax), slug),
	}
}

// stoppedRun returns the wait of the halt of slug whose knock-off post is open in posts, and none when none is.
func stoppedRun(slug string, posts []KnockOffPost) standingWait {
	if len(posts) == 0 {
		return standingWait{}
	}
	halt := posts[len(posts)-1]
	return standingWait{
		key: "stop|" + halt.Key, first: halt.At.Add(holdReminderInterval), every: holdReminderInterval,
		line: fmt.Sprintf("%s %s has stood at the halt %s since %s, and it waits for the operator's answer; "+
			"way forward: find out whether the answer is given or no longer needed, and if so settle the stop",
			runNoticePrefix, slug, halt.Key, halt.At.UTC().Format(time.RFC3339)),
	}
}
