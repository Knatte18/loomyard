// interruptsend.go holds the interrupts and sends a caller makes into a live session, through a run or by strand guid.

package shuttleengine

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Interrupt stops run's in-progress turn without killing its pane or session.
// The interrupt goes only into a pane showing a running turn: a pane with none gets no key and ErrNoRunningTurn.
// A pane that shows none while the session's state says a turn runs gets no key and ErrTurnNotShown.
// An open rewind picker is closed with one key and the call fails with ErrRewindPickerOpen.
// It is safe to call while another goroutine is blocked waiting on the run.
// Text sent right after the interrupt is still delivered,
// but a wait already in progress may return from the interrupted turn's Stop event first and not observe it.
func (run *Run) Interrupt() error {
	record := run.record()
	return guardedInterrupt(run.runner.reed, run.engine, run.clock, record.StrandGUID, run.runner.turnReading(record, run.engine))
}

// turnReading returns a function that reports whether the files of record's run say that a turn runs.
// The function reads the files at each call.
// It reports false for a record that is not of a running run.
func (r *Runner) turnReading(record RunState, engine Engine) func() bool {
	return func() bool {
		return record.Outcome == runOutcomeRunning &&
			readRecordedRunSessionState(record, engine, r.clock.Now(), relaunchBound(r.cfg)).State.RunningTurn()
	}
}

// Send types text as run's next turn.
// Text must be a single, non-empty line.
// Verifies delivery.
// Waits for an idle session first and fails with ErrSessionBusy if it stays busy.
// It is safe to call concurrently with a wait on the run and with other calls to it, which type one after the other.
func (run *Run) Send(text string) error {
	if err := validateSendText(text); err != nil {
		return err
	}
	run.sendMu.Lock()
	defer run.sendMu.Unlock()
	return sendVerified(run.newSendContext(), text)
}

// Interrupt stops the in-progress turn of the run identified by guid.
// It needs no handle on the run from this process, so it can reach a run another process started.
// The interrupt goes only into a pane showing a running turn: a pane with none gets no key and ErrNoRunningTurn.
// A pane that shows none while the session's state says a turn runs gets no key and ErrTurnNotShown.
// An open rewind picker is closed with one key and the call fails with ErrRewindPickerOpen.
func (r *Runner) Interrupt(guid string) error {
	engine, record, err := r.interruptTarget(guid)
	if err != nil {
		return err
	}
	return guardedInterrupt(r.reed, engine, r.clock, guid, r.turnReading(record, engine))
}

// InterruptRestoring interrupts the run identified by guid and leaves its input box empty.
// The provider restores a prompt into the box after the interrupt key, and this call clears it.
// The key is guarded as for Interrupt, and a refused key clears nothing.
// The clear runs only when the box read empty before the key.
// It runs at most once per call, and only for an engine that can clear a restored prompt.
// It never runs without a passing guard reading.
// A box that held a draft before the key gets the key alone and nil.
// So does a restored prompt that the guard reading finds unsafe to clear.
// Its keys are the provider's restored-prompt clear, never an Escape, C-c or Enter.
// It sends at most two per line the read showed.
// The cleared text is the stopped turn's own prompt, already in the transcript.
// A failure after the key wraps ErrInterruptClearFailed, and a caller then treats the interrupt as sent.
func (r *Runner) InterruptRestoring(guid string) error {
	engine, record, err := r.interruptTarget(guid)
	if err != nil {
		return err
	}
	beforeCapture, err := boxCapture(r.reed, engine, guid)
	if err != nil {
		return fmt.Errorf("shuttle: capture strand %q's pane before the interrupt: %w", guid, err)
	}
	before := readBox(engine, beforeCapture)
	if err := guardedInterrupt(r.reed, engine, r.clock, guid, r.turnReading(record, engine)); err != nil {
		return err
	}
	if !before.read || strings.TrimSpace(before.text) != "" {
		return nil
	}
	return clearRestoredPrompt(r.reed, engine, r.clock, guid)
}

// interruptTarget resolves the engine of the strand guid names, and its run record:
// the engine is the record's, or for a strand with no run record, the live strand's provider.
// Such a strand's record names that provider alone.
func (r *Runner) interruptTarget(guid string) (Engine, RunState, error) {
	if r.toldErr != nil {
		return nil, RunState{}, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if errors.Is(err, ErrNoRunRecord) {
		strand, liveErr := liveStrand(r.reed, guid)
		if liveErr != nil {
			return nil, RunState{}, notShuttleOrLiveStrandError(guid, liveErr)
		}
		state = RunState{Engine: strand.Provider}
	} else if err != nil {
		return nil, RunState{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	return engine, state, err
}

// InterruptSettle returns how long the pane of the run identified by guid needs after an interrupt key.
// It returns 0 for an engine that does not say.
// A caller that retries an interrupt waits at least this long after its first key.
func (r *Runner) InterruptSettle(guid string) (time.Duration, error) {
	if r.toldErr != nil {
		return 0, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return 0, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return 0, err
	}
	if guard, ok := engine.(InterruptGuard); ok {
		return guard.InterruptSettle(), nil
	}
	return 0, nil
}

// PaneRunningTurn reports whether the pane of the run identified by guid shows a running turn, from one fresh capture.
func (r *Runner) PaneRunningTurn(guid string) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return false, err
	}
	if err := requireLiveStrand(r.reed, guid); err != nil {
		return false, err
	}
	guard, ok := engine.(InterruptGuard)
	if !ok {
		return false, fmt.Errorf("shuttle: the engine has no running-turn reading for strand %q", guid)
	}
	capture, err := r.reed.CapturePane(guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: capture strand %q's pane: %w", guid, err)
	}
	return guard.RunningTurn(capture), nil
}

// Send types text as the next turn of the run identified by guid.
// It needs no handle on the run from this process, so it can reach a run another process started.
func (r *Runner) Send(guid, text string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	if err := validateSendText(text); err != nil {
		return err
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if errors.Is(err, ErrNoRunRecord) {
		strand, liveErr := liveStrand(r.reed, guid)
		if liveErr != nil {
			return notShuttleOrLiveStrandError(guid, liveErr)
		}
		sc, err := r.recordlessSendContext(guid, strand.Name, strand.Provider)
		if err != nil {
			return err
		}
		return sendVerified(sc, text)
	}
	if err != nil {
		return fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	if err := gateHoldRefusal(guid, runDir); err != nil {
		return err
	}
	sc, err := r.newSendContext(state, runDir)
	if err != nil {
		return err
	}
	return sendVerified(sc, text)
}

// notShuttleOrLiveStrandError is the refusal of a guid that no run record names and reed does not track as a live strand.
func notShuttleOrLiveStrandError(guid string, liveErr error) error {
	return fmt.Errorf("shuttle: %q is not a shuttle strand and not a live reed strand: %w", guid, liveErr)
}

// sendVerified waits for an idle session, then pastes text and confirms it was submitted.
// Two errors each mean nothing was typed:
// ErrSessionBusy, for a busy session or a gate hold in the run's directory;
// and *PausedError, for a target a pause covers.
// A gate entry or pause that began during the idle wait counts too.
// A retry of a text whose pending-send record shows it went out types nothing;
// a strand with no run record keeps no such record.
func sendVerified(sc sendContext, text string) error {
	if err := awaitIdleSession(sc); err != nil {
		return err
	}
	if err := gateHoldRefusal(sc.guid, sc.runDir); err != nil {
		return err
	}
	if err := sc.pausedRefusal(); err != nil {
		return err
	}
	if !sc.recordless && retryLanded(sc, text) {
		return nil
	}
	return pasteVerified(sc, text)
}
