// firstprompt.go gives a started session its skills and then its deferred prompt line.

package shuttleengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// loadSkillsThenPrompt loads the launch spec's skills for a launch that deferred its prompt, once the provider is ready.
// It then delivers promptLine through the verified send path.
// The launch line carries the first load turn, so nothing is typed for it.
// Skills the model did not load are retried once, with a typed load message.
// A spec with no skills types the prompt alone.
//
// A skill the provider does not know is skipped with a logged warning.
// So is one still missing after the retry, one with no turn start read in time, or one whose open turn was interrupted.
// An unreadable turn is confirmed unverified.
// None of these fails or hangs the launch.
// A turn still open or a load still refused at the run's deadline ends the start as OutcomeTimeout with no prompt.
// A load turn whose provider API fails skips nothing: it is held, and the prompt waits until a load turn ends.
// A load turn a usage limit ended may move the worktree to another account through the engine's switch.
// The hold then ends uncounted and repeats the launch under the new account.
// The first load turn of a copied resume ends the hold the same way when it ends on an API error no usage limit caused.
// That is a refused resume, and the session starts fresh in the same run.
// A relaunch that ends the run returns as a failed load does;
// one whose pane starts returns the run to be handed back.
//
// The prompt offset is the events file's size just before the prompt is sent.
// That offset lies past every load turn end, the retry's included, and past any line appended after them.
// So none is read as a held turn end of the run's own.
// A pane that dies meanwhile is a died startup.
// Every other failure tears the run down.
// A failed skill-load send, prompt-offset persist, or prompt delivery returns ErrNotStarted wrapped beside the cause.
// A prompt send whose idle wait held the session busy typed nothing,
// so it is sent again while the retries and the run's deadline allow.
// A prompt delivery that still fails keeps the pane at the failure as the capture the teardown saves.
// A prompt delivery reporting ErrSubmissionNotLanded counts as landed late if a turn start follows the pre-send offset.
// The run is then returned.
// That turn start may be the operator's, so Wait checks the prompt's own turn at each held turn end.
// It types the line again when that turn never started.
// Residual: a prompt consumed between that turn-start read and the strand removal is killed with its agent;
// if it wrote an output file, the re-step refuses on that file.
func (run *Run) loadSkillsThenPrompt(promptLine string) (Result, error) {
	if spec := run.launchSpec(); len(spec.Skills) > 0 {
		loader, err := run.runner.skillLoader(run.engine)
		if err != nil {
			return run.abandonStartup(OutcomeDied, err)
		}
		timeout := spec.SkillLoadTimeout
		if timeout <= 0 {
			timeout = loader.DefaultSkillLoadTimeout()
		}
		missing, died, err := run.settleLoadTurn(loader, spec.Skills, timeout, false)
		if err == nil && !died && len(missing) > 0 {
			_, died, err = run.settleLoadTurn(loader, missing, timeout, true)
		}
		var switched *loadAccountSwitchedError
		var refused *loadRefusedResumeError
		switch {
		case errors.As(err, &switched):
			return run.relaunchAfterLoadHold(relaunchRepeat)
		case errors.As(err, &refused):
			return run.relaunchAfterLoadHold(relaunchFresh)
		}
		if err != nil {
			return run.abandonLoad(err)
		}
		if died {
			return run.abandonStartup(OutcomeDied, nil)
		}
	}
	sentAt := eventsSize(run.record().EventsPath)
	if sentAt > 0 {
		// Persisted before the prompt is sent, so a reader of the events file starts past the load turns too.
		// This holds for a reader that never Waits on this Run.
		run.offset = sentAt
		run.recordMu.Lock()
		err := run.updateState(func(rs *RunState) { rs.PromptOffset = sentAt })
		run.recordMu.Unlock()
		if err != nil {
			return run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: persist the prompt offset after loading skills: %w", err))
		}
	}
	promptSendOffset := sentAt
	if err := run.sendStartPrompt(promptLine, &promptSendOffset); err != nil {
		if errors.Is(err, ErrSubmissionNotLanded) && turnStartedSince(run.engine, run.record().EventsPath, sentAt) {
			return Result{}, nil
		}
		run.keepFailureCapture()
		return run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: deliver the prompt after loading skills: %w", err))
	}
	run.sendMu.Lock()
	run.promptSentAt = run.clock.Now()
	run.promptSendOffset = promptSendOffset
	run.sendMu.Unlock()
	return Result{}, nil
}

// keepFailureCapture takes the pane as a failed prompt delivery left it, for the teardown to save over the boot screen.
// An engine whose box reading judges a styled capture keeps the styled one, escapes and all.
// A capture that fails keeps the last startup capture.
func (run *Run) keepFailureCapture() {
	capture := run.runner.reed.CapturePane
	if _, styled := run.engine.(StyledBoxReader); styled {
		capture = run.runner.reed.CapturePaneStyled
	}
	if screen, err := capture(run.record().StrandGUID); err == nil {
		run.lastStartupCapture = screen
	}
}

// sendThroughPause sends text over sc through the verified send path.
// When a pause refuses the send with ErrPaused, it waits out the pause and sends again.
// The wait judges the slug the refusal judged.
// Each resend keeps sc's sent-offset target.
// It also keeps sc's deadline, moved later by the wait, since a pause is not run time.
// A second pause landing before the resend holds it again.
// Any other result returns as the send gave it.
func (run *Run) sendThroughPause(sc sendContext, text string) error {
	deadline, sentOffset := sc.deadline, sc.sentOffset
	for {
		err := sendVerified(sc, text)
		var paused *PausedError
		if !errors.As(err, &paused) {
			return err
		}
		waitStart := run.clock.Now()
		if waitErr := run.runner.waitWhileCovered(paused.Slug); waitErr != nil {
			return fmt.Errorf("shuttle: wait for the pause to lift: %w", waitErr)
		}
		if !deadline.IsZero() {
			deadline = deadline.Add(run.clock.Now().Sub(waitStart))
		}
		sc = run.newSendContext()
		sc.deadline = deadline
		sc.sentOffset = sentOffset
	}
}

// DeliverPendingPrompt types the deferred prompt line when the prompt's turn never started, and reports whether it did.
// When the run record has no prompt line, it reports false and sends nothing.
// It also reports false and sends nothing when a turn start past the prompt offset has that line as its instruction.
// A turn start with any other instruction, such as an operator's typed line, leaves the prompt pending.
// So does the skill-load turn before a zero prompt offset.
// Before typing, it persists the events file's current size as the prompt offset when none was recorded.
// It also clears a pending-send record left by an earlier failed send.
// Otherwise the send would read an operator's turn start as the line having gone out.
// A handle types the line at most once: every call after a delivery through it reports false.
func (run *Run) DeliverPendingPrompt() (bool, error) {
	run.sendMu.Lock()
	defer run.sendMu.Unlock()
	if run.promptDelivered {
		return false, nil
	}
	sent, err := run.typePendingPrompt(time.Time{})
	if sent {
		run.promptDelivered = true
	}
	return sent, err
}

// typePendingPrompt types the run record's deferred prompt line when no turn start past the prompt offset carries it.
// It reports whether it did.
// It persists the events file's size as the prompt offset when none was recorded, and clears any pending-send record.
// It keeps the typing's time as promptSentAt, and the events file's size just before it as promptSendOffset.
// A non-zero deadline cuts the send's idle wait and submit window.
// The caller holds sendMu.
func (run *Run) typePendingPrompt(deadline time.Time) (bool, error) {
	record, found, err := loadRunState(run.runDir)
	if err != nil {
		return false, fmt.Errorf("shuttle: read the run record in %s to deliver a pending prompt: %w", run.runDir, err)
	}
	if !found || record.PromptLine == "" || promptTurnStartedSince(run.engine, record.EventsPath, record.PromptOffset, record.PromptLine) {
		return false, nil
	}
	if record.PromptOffset == 0 {
		offset := eventsSize(record.EventsPath)
		run.recordMu.Lock()
		err := run.updateState(func(rs *RunState) { rs.PromptOffset = offset })
		run.recordMu.Unlock()
		if err != nil {
			return false, fmt.Errorf("shuttle: persist the prompt offset in %s before delivering the pending prompt: %w", run.runDir, err)
		}
	}
	if err := clearPendingSend(run.runDir); err != nil {
		logger.Warn("shuttle: pending send not cleared before delivering the pending prompt", "strandGUID", run.record().StrandGUID, "error", err)
	}
	sendOffset := eventsSize(record.EventsPath)
	sc := run.newSendContext()
	sc.deadline = deadline
	sc.sentOffset = &sendOffset
	if err := run.sendThroughPause(sc, record.PromptLine); err != nil {
		return false, fmt.Errorf("shuttle: deliver the pending prompt: %w", err)
	}
	run.promptSentAt = run.clock.Now()
	run.promptSendOffset = sendOffset
	return true, nil
}

// settleLoadTurn runs one load turn for skills and logs a skipped warning for every skill it leaves unloaded.
// It returns the skills a first turn found missing, to be retried once.
// The first turn is the one the launch line carried, so it is only awaited;
// the retry (final) is the only typed turn.
// After the retry, still-missing skills are skipped with cause "not loaded" and none is returned.
// died reports whether the strand's pane is no longer live.
func (run *Run) settleLoadTurn(loader SkillLoader, skills []string, timeout time.Duration, final bool) (missing []string, died bool, err error) {
	guid := run.record().StrandGUID
	turnEnd, ended, died, err := run.loadSkillTurn(loader, skills, timeout, final)
	if err != nil || died {
		return nil, died, err
	}
	if !ended {
		for _, skill := range skills {
			logger.Warn("shuttle: skill skipped", "skill", skill, "cause", "timeout", "strandGUID", guid)
		}
		return nil, false, nil
	}
	report := loader.ClassifySkillLoad(turnEnd, skills)
	if !report.Verified {
		logger.Warn("shuttle: skill load unverified", "skills", skills, "strandGUID", guid)
		return nil, false, nil
	}
	for _, skill := range report.Unknown {
		logger.Warn("shuttle: skill skipped", "skill", skill, "cause", "unknown", "strandGUID", guid)
	}
	if !final {
		return report.Missing, false, nil
	}
	for _, skill := range report.Missing {
		logger.Warn("shuttle: skill skipped", "skill", skill, "cause", "not loaded", "strandGUID", guid)
	}
	return nil, false, nil
}
