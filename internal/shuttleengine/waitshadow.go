// waitshadow.go keeps and logs the history of a run's session state while the run waits.
// The wait never branches on it, and a failure to read it changes nothing.
// The history reaches the caller on Result.SessionStates,
// and a died run's Result names the API-error stall it shows the session died in.

package shuttleengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// sessionShadow is what a Run keeps to log its session state while it waits.
type sessionShadow struct {
	// active is true while Wait runs; a finalize outside Wait logs nothing.
	active bool
	// cursor is the events-file offset the next signal read starts from, separate from Run.offset.
	// It starts at the run record's prompt offset and stops before an unpaired trailing stamp.
	cursor int64
	fold   SessionFold
	// sessionID is the session id of the newest signal that named one.
	sessionID string
	// turnStart and turnEnd are the newest turn start and turn end folded so far, whose markers every refresh re-reads.
	// A transcript marker can land after the tick that folded its signal.
	// Each is kept without its session id, so the fact read probes sessionID instead.
	turnStart, turnEnd *SessionSignal
	// facts holds the liveness and transcript facts of the latest refresh, reused between refreshes.
	facts     SessionFacts
	factsRead bool

	logged    SessionState
	hasLogged bool
	// states is every state logged, in order, which Result.SessionStates reports.
	states []SessionState
	// unavailableLogged is true once a missing capability or an unreadable events file was logged.
	unavailableLogged bool
}

// apiErrorStallBeforeDeath returns the API-error stall a died session stood in when it died, and whether it stood in one.
// states is the session's states in order.
// The newest state that is neither dead nor unknown decides,
// so a session that left the stall for a new turn before it died stood in none.
func apiErrorStallBeforeDeath(states []SessionState) (SessionState, bool) {
	for i := len(states) - 1; i >= 0; i-- {
		state := states[i]
		if state.Name == SessionDead || state.Name == SessionUnknown {
			continue
		}
		if state.Name == SessionIdleStalled && state.Cause == SessionCauseAPIError {
			return state, true
		}
		return SessionState{}, false
	}
	return SessionState{}, false
}

// logSessionState adds a changed session state to the run's state history and logs it.
// refreshFacts re-reads the liveness and the transcript markers of the newest turn start and turn end;
// otherwise they are reused until new signals arrive.
// A failure to read the session state changes nothing and is only logged, once per Wait at Debug.
func (run *Run) logSessionState(refreshFacts bool) {
	shadow := &run.shadow
	if !shadow.active {
		return
	}
	parser, ok := run.engine.(SessionSignalParser)
	if !ok {
		run.logSessionUnavailable("the engine cannot parse session signals", nil)
		return
	}
	data, _, err := readEventsFrom(run.record().EventsPath, shadow.cursor)
	if err != nil {
		run.logSessionUnavailable("the events file is unreadable", err)
		return
	}

	var signals []SessionSignal
	if len(data) > 0 {
		var consumed int
		signals, consumed = parser.ParseSessionSignals(data)
		shadow.cursor += int64(consumed)
	}
	for _, signal := range signals {
		if signal.SessionID != "" {
			shadow.sessionID = signal.SessionID
		}
		signal.SessionID = ""
		switch signal.Kind {
		case SessionSignalTurnStart:
			shadow.turnStart = &signal
		case SessionSignalTurnEnd, SessionSignalAPIErrorTurnEnd:
			shadow.turnEnd = &signal
		}
	}

	now := run.clock.Now()
	if len(signals) > 0 || refreshFacts || !shadow.factsRead {
		record := run.record()
		record.OutputFiles = nil
		if shadow.sessionID != "" {
			record.SessionID = shadow.sessionID
		}
		var markerSignals []SessionSignal
		for _, signal := range []*SessionSignal{shadow.turnStart, shadow.turnEnd} {
			if signal != nil {
				markerSignals = append(markerSignals, *signal)
			}
		}
		shadow.facts, shadow.factsRead = readSessionFacts(record, run.engine, markerSignals, now), true
	}
	facts := shadow.facts
	facts.Interactive = run.spec.Interactive
	facts.OutputsExist = allOutputFilesExist(run.spec.OutputFiles)
	facts.AwaitsReply = run.record().AwaitsReply
	facts.ReadAt = now
	shadow.fold.Fold(signals, facts)

	state := shadow.fold.State()
	if !shadow.hasLogged || state.Name != shadow.logged.Name || state.Cause != shadow.logged.Cause {
		shadow.logged, shadow.hasLogged = state, true
		shadow.states = append(shadow.states, state)
		logger.Info("shuttle: session state", "strandGUID", run.record().StrandGUID, "state", string(state.Name), "cause", state.Cause, "since", state.Since.Format(time.RFC3339))
	}
}

// logSessionUnavailable logs at Debug, once per Wait, why the session state could not be read.
func (run *Run) logSessionUnavailable(reason string, cause error) {
	if run.shadow.unavailableLogged {
		return
	}
	run.shadow.unavailableLogged = true
	logger.Debug("shuttle: session state unavailable", "strandGUID", run.record().StrandGUID, "reason", reason, "cause", cause)
}
