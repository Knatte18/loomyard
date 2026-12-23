// watcher_reload.go is the reload sequence that ends a clear, a compaction and an auto-compaction.
// It reloads the plugins, loads the skills, retries the skills left missing and types the role pointer, one step at a time.

package orchengine

import (
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// startAutoReload reloads the plugins, the skills and the role after an auto-compaction read at a turn end.
// It starts once the creel hold is taken.
// The baseline moves to the boundary when the phase is entered, so no boundary reloads twice.
// A role-file render failure returns to idle with the reason.
// It also forgets the boundary, so the failure is reported once and the next turn end retries it.
// A refused hold keeps the boundary and tries again on the next tick.
func (w *Watcher) startAutoReload(st State, now time.Time) error {
	held, err := w.renewHold(&st)
	if err != nil || !held {
		return err
	}
	oweRoleReread(&st)
	if err := w.renderRoleFile(); err != nil {
		w.compactedAt = time.Time{}
		return w.toIdle(st, err.Error())
	}
	pointer, err := RenderReloadPrompt(w.stencilsDir, w.paths.RolePath)
	if err != nil {
		return err
	}
	st.PointerMarkSince = st.CompactionBaseline
	st.CompactionBaseline = w.compactedAt
	st.PendingResume = pointer
	w.compactedAt = time.Time{}
	return w.startReload(st, now)
}

// startReload enters the resuming phase at its plugins step and queues it.
// The caller must have set st.PendingResume to the pointer line.
func (w *Watcher) startReload(st State, now time.Time) error {
	st.ReloadStep, st.ReloadTypedAt, st.ReloadRetry = ReloadStepPlugins, time.Time{}, nil
	st, err := w.enter(st, PhaseResuming, now)
	if err != nil {
		return err
	}
	w.newest = nil
	return w.typeReloadStep(st, now)
}

// reloadStep returns the step st is in, normalised.
// An empty skill list has no skills step.
// A retry step with nothing to retry has no retry, and any value that is none of these is the pointer step.
func (w *Watcher) reloadStep(st State) int {
	switch {
	case st.ReloadStep == ReloadStepPlugins:
		return ReloadStepPlugins
	case st.ReloadStep == ReloadStepSkills && len(w.skills) > 0:
		return ReloadStepSkills
	case st.ReloadStep == ReloadStepRetry && len(st.ReloadRetry) > 0:
		return ReloadStepRetry
	}
	return ReloadStepPointer
}

// reloadStepName returns the name of a reload step as the logs spell it.
func reloadStepName(step int) string {
	switch step {
	case ReloadStepPlugins:
		return "plugins"
	case ReloadStepSkills:
		return "skills"
	case ReloadStepRetry:
		return "retry"
	}
	return "pointer"
}

// typeReloadStep queues the current step as one creel inject.
// The step is the plugins reload, the skills load, the retry load or the pointer.
// The first queueing persists the step's time and events offset first,
// so a turn end read before it never confirms the step.
// A requeue after a restart or an expiry keeps both,
// so the step's timeout never restarts.
func (w *Watcher) typeReloadStep(st State, now time.Time) error {
	if st.ReloadTypedAt.IsZero() {
		st.ReloadTypedAt = now
		st.PhaseEventsOffset = w.cursor
		st.PhaseInjected = false
		w.seen = phaseEvents{}
		if err := w.save(st); err != nil {
			return err
		}
	}
	switch step := w.reloadStep(st); step {
	case ReloadStepPlugins:
		return w.sendStep(&st, false, CreelStep{Command: commandReloadPlugins}, "", now)
	case ReloadStepSkills:
		return w.sendStep(&st, false, CreelStep{Command: commandLoadSkills, Argument: strings.Join(w.skills, " ")}, "", now)
	case ReloadStepRetry:
		return w.sendStep(&st, false, CreelStep{Command: commandLoadSkills, Argument: strings.Join(st.ReloadRetry, " ")}, "", now)
	}
	if mark, delivered := w.hookDelivered(st); delivered {
		logger.Info("orch: pointer delivered by the session-start hook", "strandGUID", st.Strand, "markAt", mark.At)
		settleRoleReread(&st)
		return w.toIdle(st, "")
	}
	return w.sendStep(&st, false, CreelStep{Text: WithPresence(w.paths, st.PendingResume)}, "", now)
}

// resentText returns the text a pending step is sent again with.
// The role pointer states the away state of the time it is sent, and every other step keeps its text.
func (w *Watcher) resentText(st State) string {
	// The one typed line of the resuming phase that is no command is the role pointer.
	if st.Phase == PhaseResuming && !st.Pending.Mail && st.Pending.Command == "" {
		return WithPresence(w.paths, st.PendingResume)
	}
	return st.Pending.Text
}

// hookDelivered reports the delivery mark and whether the session-start hook already delivered the pending pointer.
// A mark counts when it is dated at or after State.PointerMarkSince and its text is the pending pointer.
// An unreadable mark counts as no delivery, so the pointer is typed.
func (w *Watcher) hookDelivered(st State) (ResumeMark, bool) {
	mark, found, err := ReadResumeMark(w.paths)
	if err != nil {
		logger.Warn("orch: resume mark unreadable; the pointer is typed", "strandGUID", st.Strand, "cause", err)
		return ResumeMark{}, false
	}
	return mark, found && !mark.At.Before(st.PointerMarkSince) && mark.Text == st.PendingResume
}

// advanceReload persists the move to step, with retry as the skills its retry step loads.
// It takes the events offset at the cursor and goes on to queue the step.
// The move ends the stall reason of the step it leaves.
func (w *Watcher) advanceReload(st State, now time.Time, step int, retry []string) error {
	st.ReloadStep, st.ReloadRetry = step, retry
	st.ReloadTypedAt = time.Time{}
	st.PhaseEventsOffset = w.cursor
	st.PhaseInjected = false
	st.Pending = nil
	if !st.StuckByCreel {
		st.Stuck = ""
	}
	w.seen = phaseEvents{}
	if err := w.save(st); err != nil {
		return err
	}
	return w.tickResuming(st, now)
}

func (w *Watcher) skipSkill(st State, skill, cause string) {
	logger.Warn("orch: skill skipped", "skill", skill, "cause", cause, "strandGUID", st.Strand)
}

// settleSkillTurn classifies the load turn of skills that turnEnd ended and logs what is skipped.
// It moves to the retry step when the skills step left skills missing, and to the pointer otherwise.
// An unreadable turn is confirmed unverified, with no retry.
func (w *Watcher) settleSkillTurn(st State, now time.Time, step int, skills []string, turnEnd shuttleengine.Event) error {
	report, err := w.session.ClassifySkillLoad(st.Strand, turnEnd, skills)
	if err != nil {
		return err
	}
	if !report.Verified {
		logger.Warn("orch: skill load unverified", "skills", skills, "strandGUID", st.Strand)
		return w.advanceReload(st, now, ReloadStepPointer, nil)
	}
	for _, skill := range report.Unknown {
		w.skipSkill(st, skill, "unknown")
	}
	if step == ReloadStepSkills && len(report.Missing) > 0 {
		return w.advanceReload(st, now, ReloadStepRetry, report.Missing)
	}
	for _, skill := range report.Missing {
		w.skipSkill(st, skill, "not loaded")
	}
	return w.advanceReload(st, now, ReloadStepPointer, nil)
}

// tickResuming walks the reload sequence one step at a time.
// The sequence runs the plugins step and the skills step.
// Then come the retry step, when skills were left missing, and the pointer step.
// The plugins step moves on once creel typed its inject, injected or unconfirmed.
// A skills or retry step is confirmed by a turn end read after its inject's newest sending record.
// It is then settled from that turn.
// The pointer step ends the phase at such a turn end.
// Every step times out from its first queueing.
// A timed-out plugins step is logged as skipped.
// A timed-out skills or retry step skips every skill it loads, and the pointer ends the phase as `resume timed out`.
// A withdrawn inject returns to idle.
func (w *Watcher) tickResuming(st State, now time.Time) error {
	step := w.reloadStep(st)
	skills := w.skills
	if step == ReloadStepRetry {
		skills = st.ReloadRetry
	}
	outcome, typed, err := w.stepOutcome(&st)
	if err != nil {
		return err
	}
	if outcome.State == CreelWithdrawnState {
		return w.toIdle(st, "a reload step was withdrawn")
	}
	if typed {
		switch step {
		case ReloadStepPlugins:
			w.logTyped(st, reloadStepName(step))
			return w.advanceReload(st, now, ReloadStepSkills, nil)
		case ReloadStepPointer:
			if turnEnd, ok := w.turnEndAfterSending(outcome.SendingAt); ok {
				reading, err := w.session.ContextTokens(st.Strand, turnEnd)
				if err != nil {
					return err
				}
				storeReading(&st, reading, turnEnd)
				settleRoleReread(&st)
				return w.toIdle(st, "")
			}
		default:
			if turnEnd, ok := w.turnEndAfterSending(outcome.SendingAt); ok {
				return w.settleSkillTurn(st, now, step, skills, turnEnd)
			}
		}
	}
	if !st.ReloadTypedAt.IsZero() && now.Sub(st.ReloadTypedAt) >= w.cfg.HandoffTimeout() {
		switch step {
		case ReloadStepPlugins:
			logger.Warn("orch: reload step skipped", "step", reloadStepName(step), "cause", "timeout", "strandGUID", st.Strand)
			return w.advanceReload(st, now, ReloadStepSkills, nil)
		case ReloadStepPointer:
			// The persisted reading predates the reload and says nothing about the new context.
			st.LastContextTokens, st.LastContextKnown = 0, false
			return w.toIdle(st, "resume timed out")
		}
		for _, skill := range skills {
			w.skipSkill(st, skill, "timeout")
		}
		return w.advanceReload(st, now, ReloadStepPointer, nil)
	}
	if st.Pending == nil {
		return w.typeReloadStep(st, now)
	}
	return nil
}
