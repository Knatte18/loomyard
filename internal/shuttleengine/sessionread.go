// sessionread.go reads a run's session state from disk: it folds the run's signals and facts into one state.
// It reads files only, so any process may call it, and it writes nothing.

package shuttleengine

import (
	"os"
	"path/filepath"
	"time"
)

// SessionCauseUnsupported is the cause of an unknown state read from an engine that cannot parse session signals.
const SessionCauseUnsupported = "unsupported"

// SessionCauseRelaunching is the cause of an unknown state read from a relaunching run.
// Such a run's record carries a relaunching mark within its bound.
const SessionCauseRelaunching = "relaunching"

// RunSessionState is the session state read for one run.
type RunSessionState struct {
	// StrandName is the run's strand name, the strand guid for a record with no name.
	StrandName string
	// StrandGUID is the run's strand guid.
	StrandGUID string
	// State is the session's current state.
	State SessionState
	// History is every state the reading passed through, in order.
	History []SessionState
	// SessionStartAt is the time of the newest session-start signal read; zero when none.
	SessionStartAt time.Time
	// SessionID is the session id of the newest signal that names one, else the run record's; empty if neither does.
	SessionID string
	// Relaunching is true when the run's record carries a relaunching mark within its bound.
	// Its state is then unknown with cause SessionCauseRelaunching, read from no events file.
	Relaunching bool
}

// ReadSessionStates returns the session state of each running run under the run-directory root of anchorPath.
// The process waiting on a run need not be alive for the run to show.
// A run whose record carries a relaunching mark within its bound reads unknown, relaunching, from no events.
// A directory that is not a run directory and a run with no record are skipped.
// Undecodable records, and runs naming an engine the set does not hold, are skipped, each logged once per episode.
// Each run is read through the engine its record names, the set's default for a record naming none.
// now is the reading's time.
// An absent root returns no readings and no error.
func ReadSessionStates(cfg Config, anchorPath string, engines EngineSet, now time.Time) ([]RunSessionState, error) {
	runs, err := readRunningRuns(cfg, anchorPath, engines)
	if err != nil {
		return nil, err
	}
	var readings []RunSessionState
	bound := relaunchBound(cfg)
	for _, run := range runs {
		readings = append(readings, readRecordedRunSessionState(run.record, run.engine, now, bound))
	}
	return readings, nil
}

// ReadDialogWaits returns the session state, read at now, of each running run whose session waits on an open dialog.
// The runs are those under the run-directory root of anchorPath, in directory order.
// A run being relaunched waits on none.
// It is cheap enough for a caller that redraws every second.
func ReadDialogWaits(cfg Config, anchorPath string, engines EngineSet, now time.Time) ([]RunSessionState, error) {
	runs, err := readRunningRuns(cfg, anchorPath, engines)
	if err != nil {
		return nil, err
	}
	var waits []RunSessionState
	bound := relaunchBound(cfg)
	for _, run := range runs {
		// A full reading also scans the transcript, so only a run whose events leave an ask open gets one.
		if !hasOpenAsk(run.record, run.engine) {
			continue
		}
		if reading := readRecordedRunSessionState(run.record, run.engine, now, bound); reading.State.OnDialog() {
			waits = append(waits, reading)
		}
	}
	return waits, nil
}

// hasOpenAsk reports whether the events of rs's run past its prompt offset leave an ask open.
// It reports false when the events do not read and for an engine that cannot parse session signals.
func hasOpenAsk(rs RunState, engine Engine) bool {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false
	}
	data, _, err := readEventsFrom(rs.EventsPath, rs.PromptOffset)
	if err != nil {
		return false
	}
	signals, _ := parser.ParseSessionSignals(data)
	var asks OpenAsks
	for _, signal := range signals {
		asks.Apply(signal)
	}
	return asks.Any()
}

// runningRun is one run whose record reads running, with the engine its record names.
type runningRun struct {
	record RunState
	engine Engine
}

// readRunningRuns returns the running runs under the run-directory root of anchorPath, in directory order.
// Undecodable records, and runs naming an engine the set does not hold, are left out, each logged once per episode.
// An absent root returns no runs and no error.
func readRunningRuns(cfg Config, anchorPath string, engines EngineSet) ([]runningRun, error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []runningRun
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, found, err := loadRunState(runDir)
		if err != nil {
			unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
			continue
		}
		unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
		if !found || rs.Outcome != runOutcomeRunning {
			continue
		}
		engine, ok := engines.engineOfRun(runDir, rs)
		if !ok {
			continue
		}
		runs = append(runs, runningRun{record: rs, engine: engine})
	}
	return runs, nil
}

// readRecordedRunSessionState reads the session state of the run rs names from its files, at now.
// A record whose relaunching mark is within bound reads unknown with cause SessionCauseRelaunching and no events read.
// Its prompt offset precedes the turn end of the session being replaced.
func readRecordedRunSessionState(rs RunState, engine Engine, now time.Time, bound time.Duration) RunSessionState {
	within, _ := rs.relaunching(now, bound)
	if !within {
		return readRunSessionState(rs, engine, now)
	}
	reading := RunSessionState{StrandName: rs.StrandName, StrandGUID: rs.StrandGUID, SessionID: rs.SessionID, Relaunching: true}
	if reading.StrandName == "" {
		reading.StrandName = rs.StrandGUID
	}
	reading.State = SessionState{Name: SessionUnknown, Cause: SessionCauseRelaunching, Since: now}
	reading.History = []SessionState{reading.State}
	return reading
}

// readRunSessionState reads the session state of rs's run, at now,
// from the signals past rs's prompt offset and the facts read for them.
// An engine that cannot parse session signals reads unknown with cause unsupported.
func readRunSessionState(rs RunState, engine Engine, now time.Time) RunSessionState {
	reading := RunSessionState{StrandName: rs.StrandName, StrandGUID: rs.StrandGUID}
	if reading.StrandName == "" {
		reading.StrandName = rs.StrandGUID
	}

	parser, ok := engine.(SessionSignalParser)
	if !ok {
		reading.SessionID = rs.SessionID
		reading.State = SessionState{Name: SessionUnknown, Cause: SessionCauseUnsupported, Since: now}
		reading.History = []SessionState{reading.State}
		return reading
	}

	var signals []SessionSignal
	eventsUnreadable := false
	if data, err := os.ReadFile(rs.EventsPath); err != nil {
		eventsUnreadable = true
	} else {
		signals, _ = parser.ParseSessionSignals(data[max(0, min(rs.PromptOffset, int64(len(data)))):])
	}

	reading.SessionID = newestSessionID(rs, signals)
	facts := readSessionFacts(rs, engine, signals, now)
	facts.EventsUnreadable = eventsUnreadable
	var fold SessionFold
	fold.Fold(signals, facts)
	reading.State, reading.History, reading.SessionStartAt = fold.State(), fold.History(), fold.SessionStartAt()
	return reading
}

// newestSessionID returns the session id of the newest signal that names one, else the run record's;
// empty when neither names one.
func newestSessionID(rs RunState, signals []SessionSignal) string {
	for i := len(signals) - 1; i >= 0; i-- {
		if signals[i].SessionID != "" {
			return signals[i].SessionID
		}
	}
	return rs.SessionID
}

// readSessionFacts reads the facts of a fold over signals that the signals themselves do not carry, at the time now.
// Interactive and the output files come from the record.
// A run that declares no output file has none that exist.
// Liveness is that of the session named by the newest signal that names one;
// it is that of the record's session when no signal names one.
// The API-error marker is that of the newest turn end among signals.
// The interrupt marker is that of the newest turn start.
// A fact the engine cannot give stays at its zero value, which reads as unproven or absent.
// EventsUnreadable is left for the caller to set.
func readSessionFacts(rs RunState, engine Engine, signals []SessionSignal, now time.Time) SessionFacts {
	facts := SessionFacts{
		Interactive:  rs.Interactive,
		OutputsExist: len(rs.OutputFiles) > 0 && allOutputFilesExist(rs.OutputFiles),
		ReadAt:       now,
	}
	prober, _ := engine.(SessionProber)
	reader, _ := engine.(ActivityReader)

	var newestTurnEnd, newestTurnStart *SessionSignal
	for i := len(signals) - 1; i >= 0; i-- {
		signal := &signals[i]
		switch signal.Kind {
		case SessionSignalTurnEnd, SessionSignalAPIErrorTurnEnd:
			if newestTurnEnd == nil {
				newestTurnEnd = signal
			}
		case SessionSignalTurnStart:
			if newestTurnStart == nil {
				newestTurnStart = signal
			}
		}
	}

	sessionID := newestSessionID(rs, signals)
	if prober != nil && sessionID != "" {
		facts.Liveness = prober.ProcessLiveness(sessionID)
	}
	if reader != nil && newestTurnEnd != nil {
		activity := reader.TurnEndActivity(Event{Raw: newestTurnEnd.Raw})
		facts.APIError, facts.APIErrorText = activity.APIError, activity.APIErrorText
	}
	if prober != nil && newestTurnStart != nil {
		facts.InterruptAt, facts.Interrupted = prober.TurnStartInterrupt(*newestTurnStart)
	}
	return facts
}
