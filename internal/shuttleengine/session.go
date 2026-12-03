// session.go holds Runner's session-cycling surface.
// It reads a live run's events from a caller-held offset.
// It also holds the SessionCycler-backed operations an orchestrator watcher needs:
// context usage, idle probe, clear and compact.
// All of it is provider-invariant; provider specifics stay behind Engine and SessionCycler.

package shuttleengine

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
)

// sessionCycler returns the engine's SessionCycler capability, or an error naming it when the engine lacks it.
func (r *Runner) sessionCycler(engine Engine) (SessionCycler, error) {
	cycler, ok := engine.(SessionCycler)
	if !ok {
		return nil, fmt.Errorf("shuttle: the engine does not implement the SessionCycler capability (ContextTokens, CompactedSince, IdleSession, ClearSessionSequence, CompactSessionSequence, ReloadPluginsSequence), so it cannot cycle a session")
	}
	return cycler, nil
}

// skillLoader returns the engine's SkillLoader capability, or an error naming it when the engine lacks it.
func (r *Runner) skillLoader(engine Engine) (SkillLoader, error) {
	loader, ok := engine.(SkillLoader)
	if !ok {
		return nil, fmt.Errorf("shuttle: the engine does not implement the SkillLoader capability (SkillLoadMessage, ClassifySkillLoad, DefaultSkillLoadTimeout), so it cannot load a skill")
	}
	return loader, nil
}

// LoadSkills types the provider's one-turn skill load message into the live pane of the run identified by guid.
// The send goes through the verified send path.
// It waits for an idle session first and fails with ErrSessionBusy if the session stays busy.
func (r *Runner) LoadSkills(guid string, skills []string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return err
	}
	loader, err := r.skillLoader(engine)
	if err != nil {
		return err
	}
	sc, err := r.newSendContext(state, runDir)
	if err != nil {
		return err
	}
	return sendVerified(sc, loader.SkillLoadMessage(skills))
}

// ClassifySkillLoad returns the classification of the load turn of skills that turnEnd ended.
// The engine is the one the run identified by guid records.
func (r *Runner) ClassifySkillLoad(guid string, turnEnd Event, skills []string) (SkillLoadReport, error) {
	if r.toldErr != nil {
		return SkillLoadReport{}, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return SkillLoadReport{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return SkillLoadReport{}, err
	}
	loader, err := r.skillLoader(engine)
	if err != nil {
		return SkillLoadReport{}, err
	}
	return loader.ClassifySkillLoad(turnEnd, skills), nil
}

// ReadEvents returns the events of the run identified by guid past byte offset, and the offset to resume from.
// A partial trailing line stays unconsumed; a parse error returns the original offset;
// an absent events file returns no events and the original offset.
//
// When the run's engine reads session signals, each event gets the time of the signal marked as yielding it.
// Marked signals pair with events in file order.
// The offset then advances only by the bytes the signal reading consumed.
// A time stamp read ahead of its payload therefore stays unconsumed until the payload arrives.
// When the marked signals and the events do not pair one to one, every event of the read gets the zero time.
// An engine without a signal reading advances to the last complete line and gives every event the zero time.
func (r *Runner) ReadEvents(guid string, offset int64) ([]Event, int64, error) {
	if r.toldErr != nil {
		return nil, offset, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return nil, offset, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return nil, offset, err
	}
	data, newOffset, err := readEventsFrom(state.EventsPath, offset)
	if err != nil {
		return nil, offset, err
	}
	if len(data) == 0 {
		return nil, offset, nil
	}
	parser, canParseSignals := engine.(SessionSignalParser)
	if !canParseSignals {
		events, err := engine.ParseEvents(data)
		if err != nil {
			return nil, offset, err
		}
		return events, newOffset, nil
	}
	signals, consumed := parser.ParseSessionSignals(data)
	if consumed == 0 {
		return nil, offset, nil
	}
	events, err := engine.ParseEvents(data[:consumed])
	if err != nil {
		return nil, offset, err
	}
	stampEventTimes(events, signals)
	return events, offset + int64(consumed), nil
}

// stampEventTimes sets each event's At to the time of the signal marked as yielding an event, paired in file order.
// It stamps nothing when the marked signals and the events differ in count, so no event takes another line's time.
func stampEventTimes(events []Event, signals []SessionSignal) {
	var marked []SessionSignal
	for _, signal := range signals {
		if signal.Event {
			marked = append(marked, signal)
		}
	}
	if len(marked) != len(events) {
		return
	}
	for i := range events {
		events[i].At = marked[i].At
	}
}

// SessionState returns the session state of the run identified by guid, read from its files.
// The time comes from the runner's clock.
func (r *Runner) SessionState(guid string) (RunSessionState, error) {
	if r.toldErr != nil {
		return RunSessionState{}, r.toldErr
	}
	rs, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return RunSessionState{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(rs)
	if err != nil {
		return RunSessionState{}, err
	}
	return readRunSessionState(rs, engine, r.clock.Now()), nil
}

// SessionState returns the session state of this run, read from its files.
// It reads files only and writes nothing, so it is safe to call while another goroutine waits on the run.
func (run *Run) SessionState() (RunSessionState, error) {
	return run.runner.SessionState(run.StrandGUID())
}

// ContextTokens returns the provider's context usage as of turnEnd, for the run identified by guid.
// A reading with Known false means usage could not be read.
func (r *Runner) ContextTokens(guid string, turnEnd Event) (ContextReading, error) {
	if r.toldErr != nil {
		return ContextReading{}, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return ContextReading{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return ContextReading{}, err
	}
	cycler, err := r.sessionCycler(engine)
	if err != nil {
		return ContextReading{}, err
	}
	return cycler.ContextTokens(turnEnd), nil
}

// CompactedSince returns the newest compaction boundary after since in the transcript that turnEnd names.
// The boundary carries the turn ends that follow it.
// found is false when there is none or the transcript could not be read.
func (r *Runner) CompactedSince(guid string, turnEnd Event, since time.Time) (CompactionBoundary, bool, error) {
	if r.toldErr != nil {
		return CompactionBoundary{}, false, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return CompactionBoundary{}, false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return CompactionBoundary{}, false, err
	}
	cycler, err := r.sessionCycler(engine)
	if err != nil {
		return CompactionBoundary{}, false, err
	}
	boundary, found := cycler.CompactedSince(turnEnd, since)
	return boundary, found, nil
}

// UsageLimit returns the usage-limit reading of the transcript that turnEnd names, for the run identified by guid.
// An engine without the capability reads no usage limit.
func (r *Runner) UsageLimit(guid string, turnEnd Event) (UsageLimit, error) {
	if r.toldErr != nil {
		return UsageLimit{}, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return UsageLimit{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return UsageLimit{}, err
	}
	reader, ok := engine.(ActivityReader)
	if !ok {
		return UsageLimit{}, nil
	}
	return reader.TurnEndActivity(turnEnd).UsageLimit, nil
}

// SwitchAccountOnLimit asks the engine of the run identified by guid to record the usage limit turnEnd names.
// It also asks the engine to switch the run's worktree to another account.
// It reports whether the worktree now resolves to another account, so the caller relaunches the session.
// An engine without the capability answers false.
func (r *Runner) SwitchAccountOnLimit(guid string, turnEnd Event) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return false, err
	}
	switcher, ok := engine.(AccountSwitcher)
	if !ok {
		return false, nil
	}
	return switcher.SwitchAccount(runDir, turnEnd)
}

// RenewAccount renews the account the run of the strand guid launched under, through the engine's account capability.
// With always unset it moves the run's record only when the launched account fails the worktree's setting.
// With always set it moves the record whenever the setting resolves to another account now.
// It returns the renewal with the run's directory and session id, which a resume of the run names.
// An engine without the capability renews nothing.
func (r *Runner) RenewAccount(guid string, always bool) (RunAccountRenewal, error) {
	if r.toldErr != nil {
		return RunAccountRenewal{}, r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return RunAccountRenewal{}, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	renewal := RunAccountRenewal{RunDir: runDir, SessionID: state.SessionID}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return renewal, err
	}
	keeper, ok := engine.(AccountKeeper)
	if !ok {
		return renewal, nil
	}
	renewal.AccountRenewal, err = keeper.RenewLaunchedAccount(runDir, always)
	return renewal, err
}

// RefusedResume reports whether turnEnd is a refused resume's.
// That is the first turn end past the launch offset of the record of the run identified by guid.
// The record's launch must have copied a resumed session's transcript.
// The turn end must be an API error no usage limit caused.
// It reads the run's events file from the launch offset to turnEnd.
// The answer is then the one the run's own Wait would give.
// An engine that parses no session signals answers false.
func (r *Runner) RefusedResume(guid string, turnEnd Event) (bool, error) {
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
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false, nil
	}
	data, _, err := readEventsFrom(state.EventsPath, state.LaunchOffset)
	if err != nil {
		return false, fmt.Errorf("shuttle: read the events of strand %q: %w", guid, err)
	}
	signals, _ := parser.ParseSessionSignals(data)
	turnEnds := 0
	for _, signal := range signals {
		if signal.Kind != SessionSignalTurnEnd && signal.Kind != SessionSignalAPIErrorTurnEnd {
			continue
		}
		turnEnds++
		if !bytes.Equal(signal.Raw, turnEnd.Raw) {
			continue
		}
		limited := false
		if reader, ok := engine.(UsageLimitReader); ok {
			limited = reader.TurnEndUsageLimited(turnEnd)
		}
		if activity, ok := engine.(ActivityReader); ok && activity.TurnEndActivity(turnEnd).APIError {
			signal.Kind = SessionSignalAPIErrorTurnEnd
		}
		return refusedResume(state, signal, turnEnds == 1, limited), nil
	}
	return false, nil
}

// SessionIdle reports whether the run identified by guid can take typed input.
// The answer is the readiness reading over the run's hook-derived session state and one pane capture.
// The pane capture is styled where the engine can blank its placeholder.
// A ready reading is idle; a held one is not idle, with its Reason.
// The runner keeps one turn-start hold per strand across calls.
// A ready reading beside a pane that does not show the provider idle still answers idle;
// it logs the disagreement at Debug, with the pane's last lines.
// An unknown reading, and a strand with no run record, fall back to the pane probe, which logs the cause at Debug.
// The engine is the one the run's record names, or for a strand with no run record the live strand's provider.
// So an opened session is read by its own engine.
// A guid that no run record names and reed does not track as a live strand fails.
// TooShort, Draft and NoInputBox are filled only for an answer that is not idle.
// They are filled on the pane fallback as on the readiness reading.
// NoTurn and TurnEndedAt are filled for a ready or held readiness reading that finds no turn.
// This includes the operator-activity hold.
// On the pane fallback, NoTurn is the pane's idle answer.
// For an engine with InterruptGuard, NoTurn is instead true when the following hold:
// the box was found, the pane is not too short, and no running turn shows.
// TurnEndedAt stays zero on the pane fallback.
func (r *Runner) SessionIdle(guid string) (IdleProbe, error) {
	if r.toldErr != nil {
		return IdleProbe{}, r.toldErr
	}
	state, runDir, findErr := FindRun(r.cfg, r.anchorPath, guid)
	if findErr != nil {
		state = RunState{}
	}
	if errors.Is(findErr, ErrNoRunRecord) {
		strand, liveErr := liveStrand(r.reed, guid)
		if liveErr != nil {
			return IdleProbe{}, notShuttleOrLiveStrandError(guid, liveErr)
		}
		state.Engine = strand.Provider
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return IdleProbe{}, err
	}
	cycler, err := r.sessionCycler(engine)
	if err != nil {
		return IdleProbe{}, err
	}
	if err := requireLiveStrand(r.reed, guid); err != nil {
		return IdleProbe{}, err
	}
	if findErr == nil && gateHolds(runDir) {
		logger.Debug("shuttle: session idle probe held", "strandGUID", guid, "reason", gateHoldReason)
		return IdleProbe{Reason: gateHoldReason}, nil
	}
	capture, err := boxCapture(r.reed, engine, guid)
	if err != nil {
		return IdleProbe{}, fmt.Errorf("shuttle: capture strand %q's pane to probe idleness: %w", guid, err)
	}
	if findErr == nil {
		sc, err := r.newSendContext(state, runDir)
		if err != nil {
			return IdleProbe{}, err
		}
		reading := sessionReadiness(sc, cycler, r.holdFor(guid), capture)
		switch {
		case reading.ready:
			if !cycler.IdleSession(capture) {
				logger.Debug("shuttle: readiness reads ready beside a pane that does not show idle", "strandGUID", guid, "paneTail", paneTail(r.reed, guid))
			}
			if hold := operatorActivityHold(r.reed, guid, &r.activityFailures); hold != "" {
				logger.Debug("shuttle: session idle probe held", "strandGUID", guid, "reason", hold)
				return IdleProbe{Reason: hold, NoTurn: reading.noTurn, TurnEndedAt: reading.turnEndedAt}, nil
			}
			return IdleProbe{Idle: true, NoTurn: reading.noTurn, TurnEndedAt: reading.turnEndedAt}, nil
		case !reading.unknown:
			logger.Debug("shuttle: session idle probe held", "strandGUID", guid, "reason", reading.reason)
			return IdleProbe{Reason: reading.reason, Draft: reading.draft != "", TooShort: reading.reason == readinessReasonPaneTooShort, NoInputBox: reading.reason == readinessReasonNoInputBox, NoTurn: reading.noTurn, TurnEndedAt: reading.turnEndedAt}, nil
		}
		logger.Debug("shuttle: session readiness unknown, reading the pane", "strandGUID", guid, "cause", reading.cause)
	}
	probe := IdleProbe{Idle: cycler.IdleSession(capture)}
	probe.NoTurn = probe.Idle
	if !probe.Idle {
		probe.TooShort = cycler.PaneTooShort(capture)
		box := readBox(engine, capture)
		probe.Draft = strings.TrimSpace(box.text) != ""
		probe.NoInputBox = box.reader && !box.read && !probe.TooShort
		if guard, ok := engine.(InterruptGuard); ok {
			probe.NoTurn = box.read && !probe.TooShort && !guard.RunningTurn(capture)
		}
	}
	logger.Debug("shuttle: session idle probe", "strandGUID", guid, "idle", probe.Idle, "tooShort", probe.TooShort, "draft", probe.Draft, "noInputBox", probe.NoInputBox)
	return probe, nil
}

// sendSessionSequence sends the sequence that sequenceFor returns into the live pane of the run identified by guid.
// It goes through the guarded send path.
// A non-empty landing makes a session-start line of that source the send's confirmation.
func (r *Runner) sendSessionSequence(guid string, landing SessionStartSource, sequenceFor func(SessionCycler) []PaneInput) error {
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return err
	}
	cycler, err := r.sessionCycler(engine)
	if err != nil {
		return err
	}
	sc, err := r.newSendContext(state, runDir)
	if err != nil {
		return err
	}
	sc.hold = r.holdFor(guid)
	sc.landingStart = landing
	return sendSequence(sc, sequenceFor(cycler))
}

// ClearSession sends the provider's clear-session command into the live pane of the run identified by guid.
// It waits for an idle session first,
// and it fails with ErrSessionBusy, typing nothing, if the session or its input box stays held.
func (r *Runner) ClearSession(guid string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	return r.sendSessionSequence(guid, SessionStartClear, SessionCycler.ClearSessionSequence)
}

// ReloadPlugins sends the provider's reload-plugins command into the live pane of the run identified by guid.
// It waits for an idle session first,
// and it fails with ErrSessionBusy while the session or its input box is held.
func (r *Runner) ReloadPlugins(guid string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	return r.sendSessionSequence(guid, "", SessionCycler.ReloadPluginsSequence)
}

// TurnOnRemoteControl sends the provider's remote-control command into the live pane of the run identified by guid.
// The command carries the session name name.
// It then reports whether the session's own record shows its remote control connecting within a bounded wait,
// so a connection the provider refuses, such as by an organization's policy, reports false.
// A paste not seen to land still waits for the connection, and the call reports it beside ErrSubmissionNotLanded.
// A failed read of the record after the paste is logged and reports false with no error, since the command has landed.
// An engine without the RemoteController capability types nothing and reports false.
// It waits for an idle session first,
// and it fails with ErrSessionBusy while the session or its input box is held.
// It refuses a name containing a newline, since the name is sent as one line.
func (r *Runner) TurnOnRemoteControl(guid, name string) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	if strings.ContainsAny(name, "\r\n") {
		return false, fmt.Errorf("shuttle: remote-control name for strand %q spans several lines; it is typed as one line, so join it into one", guid)
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return false, err
	}
	checkpoint, err := r.remoteControlCheckpoint(engine, state.SessionID)
	if err != nil {
		return false, err
	}
	typed := false
	err = r.sendSessionSequence(guid, "", func(cycler SessionCycler) []PaneInput {
		controller, ok := cycler.(RemoteController)
		if !ok {
			return nil
		}
		typed = true
		return controller.RemoteControlSequence(name)
	})
	if !typed {
		return false, err
	}
	if err != nil && !errors.Is(err, ErrSubmissionNotLanded) {
		return false, err
	}
	connected, awaitErr := r.awaitRemoteControl(engine, state.SessionID, checkpoint)
	if awaitErr != nil {
		logger.Warn("shuttle: could not read whether the session's remote control connected after its command landed", "strandGUID", guid, "sessionID", state.SessionID, "err", awaitErr)
		return false, err
	}
	return connected, err
}

// TypeColor sends the provider's color command for color into the live pane of the run identified by guid.
// It suits a caller that colors the session itself.
// A provider with no color command, or none for color, types nothing.
// It fails with ErrSessionBusy while the session or its input box is held, so the caller may retry.
func (r *Runner) TypeColor(guid string, color segmentcolor.Color) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	sc, err := r.newSendContext(state, runDir)
	if err != nil {
		return err
	}
	sc.hold = r.holdFor(guid)
	return typeColor(sc, color)
}

// CompactSession sends the provider's compact-session command into the live pane of the run identified by guid.
// The command keeps what focus names.
// It waits for an idle session first,
// and it fails with ErrSessionBusy while the session or its input box is held.
// It refuses a focus containing a newline, since the focus is sent as one line.
func (r *Runner) CompactSession(guid, focus string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	if strings.ContainsAny(focus, "\r\n") {
		return fmt.Errorf("shuttle: compact focus for strand %q spans several lines; it is typed as one line, so join it into one", guid)
	}
	return r.sendSessionSequence(guid, SessionStartCompact, func(cycler SessionCycler) []PaneInput { return cycler.CompactSessionSequence(focus) })
}
