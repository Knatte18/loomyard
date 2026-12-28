// conditionedsend.go holds Runner.SendConditioned, which gives a line to a session only while it reads a named state.
// The file also holds the reading and the wait around that send.

package shuttleengine

import (
	"errors"
	"fmt"
)

// ErrSendConditionUnmet marks a conditioned send whose session did not read the condition at its one reading:
// nothing was typed.
var ErrSendConditionUnmet = errors.New("shuttle: the session does not read the send's condition")

// SendCondition names the session state and its cause that a conditioned send's ready reading must show.
type SendCondition struct {
	State SessionStateName
	Cause string
}

// SendConditioned types text into the pane of the run identified by guid and submits it.
// It types only when one ready reading shows the session in the state want names, with an empty input box,
// no operator active in the pane, no rewind picker open and no gate entry of the run evaluating.
// It does not wait for the session to get there, and a refused send types nothing.
// turnStarted is true when a turn start past the send reads within one submit window of the landing.
// It is false, with a nil error, for a send that landed with none seen.
// Check a refusal for ErrSendConditionUnmet, ErrRewindPickerOpen or *SessionBusyError.
//
// It never clears a stray character, never closes the picker and never clears a text that did not land,
// so a send that does not land fails with ErrSubmissionNotLanded and leaves its text in the box.
// A line an earlier unlanded send left pending is typed again.
func (r *Runner) SendConditioned(guid, text string, want SendCondition) (turnStarted bool, err error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	if err := validateSendText(text); err != nil {
		return false, err
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	if err := gateHoldRefusal(guid, runDir); err != nil {
		return false, err
	}
	sc, err := r.newSendContext(state, runDir)
	if err != nil {
		return false, err
	}
	sc.keepUnlanded = true
	if err := conditionedReading(sc, want); err != nil {
		return false, err
	}
	sentAt := eventsSize(sc.eventsPath)
	if err := pasteVerified(sc, text); err != nil {
		return false, err
	}
	return awaitTurnStart(sc, sentAt), nil
}

// conditionedReading takes one reading of the strand's pane and events file.
// It returns nil only when the session reads want and can take typed input.
// It waits on nothing and plays no key.
func conditionedReading(sc sendContext, want SendCondition) error {
	capture, err := sc.reed.CapturePane(sc.guid)
	if err != nil {
		return fmt.Errorf("shuttle: capture strand %q's pane before the conditioned send: %w", sc.guid, err)
	}
	if reader, ok := sc.engine.(RewindPickerReader); ok && reader.RewindPicker(capture) {
		return fmt.Errorf("%w: strand %q: nothing was typed or closed, so close it in the pane, then retry", ErrRewindPickerOpen, sc.guid)
	}
	state := readRunSessionState(sc.state, sc.engine, sc.clock.Now()).State
	if state.Name != want.State || state.Cause != want.Cause {
		return fmt.Errorf("%w: strand %q reads %s (%s), want %s (%s)", ErrSendConditionUnmet, sc.guid, state.Name, state.Cause, want.State, want.Cause)
	}
	if reading := judgeReadiness(state, false, readBox(sc.engine, capture)); !reading.ready {
		return &SessionBusyError{Reason: reading.reason, Draft: reading.draft != "", NoInputBox: reading.reason == readinessReasonNoInputBox, Err: fmt.Errorf("%w: strand %q: %s; retry once the session can take input", ErrSessionBusy, sc.guid, reading.reason)}
	}
	if hold := operatorActivityHold(sc.reed, sc.guid, sc.activityFailures); hold != "" {
		return &SessionBusyError{Reason: hold, Err: fmt.Errorf("%w: strand %q: %s; retry once the operator is idle", ErrSessionBusy, sc.guid, hold)}
	}
	return nil
}

// awaitTurnStart reports whether the events file reads a turn start past byte offset sentAt within one submit window.
// The window runs on the context's clock, and the wait ends even under a clock that never advances.
func awaitTurnStart(sc sendContext, sentAt int64) bool {
	window := submitConfirmTimeout(sc.cfg)
	closeAt := sc.clock.Now().Add(window)
	interval := idlePollInitial
	maxPolls := windowPollCap(window, idlePollInitial)
	for poll := 1; ; poll++ {
		if turnStartedSince(sc.engine, sc.eventsPath, sentAt) {
			return true
		}
		if windowClosed(sc.clock, closeAt) || poll >= maxPolls {
			return false
		}
		sc.clock.Sleep(min(interval, closeAt.Sub(sc.clock.Now())))
		interval = min(interval*2, idlePollMax)
	}
}
