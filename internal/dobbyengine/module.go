// module.go holds the dobby's side of the autonomy module:
// whether it runs, the lines the dobby hands it in place of a post, and the call that runs its timers.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// ModuleDeps are the seams of the autonomy module.
// A nil Runs reads the module as never running, so every line goes to the orch through the dobby's posts.
type ModuleDeps struct {
	// Runs reports whether the module runs at the reading of the dobby's own worktree.
	Runs func() bool
	// Hand hands the module one line in place of its post to the orch, and returns how the module settled it.
	Hand func(ctx context.Context, line autonomyengine.Line) autonomyengine.Outcome
	// Tick runs the module's timers once.
	Tick func(ctx context.Context, in autonomyengine.TickInput) (autonomyengine.TickOutcome, error)
	// TriageSettled tells the module which draft tasks a triage agent had made when it settled its line at at.
	// It returns those of them the module offers.
	// A nil TriageSettled tells it of none, so those drafts wait like any other.
	TriageSettled func(ctx context.Context, slugs []string, at time.Time) (offered []string, err error)
}

// moduleRuns reports whether the autonomy module runs.
func (d *daemon) moduleRuns() bool {
	return d.deps.Module.Runs != nil && d.deps.Module.Runs()
}

// handOrPost hands the autonomy module line while it runs, and calls post otherwise.
// It returns an error unless the line reached the orch.
func (d *daemon) handOrPost(ctx context.Context, line autonomyengine.Line, post func(context.Context) error) error {
	if !d.moduleRuns() {
		return post(ctx)
	}
	return d.handToModule(ctx, line)
}

// handToModule hands the autonomy module line, and returns an error unless the module mailed it.
func (d *daemon) handToModule(ctx context.Context, line autonomyengine.Line) error {
	return unmailed(line, d.deps.Module.Hand(ctx, line))
}

// unmailed returns the error of a line the module settled as outcome, nil for a mailed one.
func unmailed(line autonomyengine.Line, outcome autonomyengine.Outcome) error {
	switch {
	case outcome.Kind == autonomyengine.OutcomeMailed:
		return nil
	case outcome.Err != nil:
		return fmt.Errorf("hand the autonomy module the %s line: %w", line.Kind, outcome.Err)
	}
	return fmt.Errorf("the autonomy module settled the %s line as %s, not mailed", line.Kind, outcome.Kind)
}

// moduleTick runs the autonomy module's timers on a probe tick.
// The intake timer runs only on a tick of the prime's dobby that schedules, at the interval beam.yaml names.
// It runs only while no intake record stands too:
// a standing record is an agent at work or a conclusion still owed, and a new start would replace it.
// A listing that started no agent owes triage its line.
// A failed read or write is only logged, once per episode, and the other timers still run.
func (d *daemon) moduleTick(ctx context.Context, now time.Time, scheduling bool) {
	if d.deps.Module.Tick == nil || !d.probeDue {
		return
	}
	in := autonomyengine.TickInput{Now: now}
	var readErr error
	if scheduling && d.deps.Intake.Level != nil {
		_, standing, recordErr := intakeagent.ReadRecord(d.geom.IntakeRecord)
		readErr = recordErr
		if readErr == nil && !standing {
			var cfg Config
			if cfg, readErr = d.deps.LoadConfig(); readErr == nil {
				in.IntakeInterval = time.Duration(cfg.IntakeIntervalMin) * time.Minute
			}
		}
	}
	outcome, _ := d.deps.Module.Tick(ctx, in)
	var writeErr error
	if outcome.OwesTriageLine {
		writeErr = UpdateState(d.geom.StatePath, func(s *State) error { s.Triage.LineOwed = true; return nil })
	}
	stepFailed(&d.moduleFailures, d.geom.WorktreeName,
		"read the intake record or beam.yaml for the intake interval, or record the owed triage line", errors.Join(readErr, writeErr))
}

// openNoteReadings reads the reading of each open note whose chain read: its level under its cell overrides.
// A dobby with no triage seams reads none.
func (d *daemon) openNoteReadings() (map[string]stopclass.Reading, error) {
	if d.deps.Triage.Notes == nil {
		return nil, nil
	}
	notes, err := d.deps.Triage.Notes()
	if err != nil {
		return nil, fmt.Errorf("read the board's notes: %w", err)
	}
	readings := make(map[string]stopclass.Reading, len(notes))
	for _, note := range notes {
		if !note.ChainUnread {
			readings[note.Slug] = note.Cells.Reading(note.Level, true)
		}
	}
	return readings, nil
}
