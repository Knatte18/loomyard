// stop.go is shuttle's stop verb: it ends a run's strand after recording the stop in run.json.
// It has a handle form (`Run.Stop`), a guid form (`Runner.StopStrand`),
// and a form for a finished run no Wait finalizes (`Runner.StopFinishedStrand`).

package shuttleengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// runOutcomeStopped is the RunState.Outcome of a run lym stopped before it finished.
// It is a terminal value that exists only in the run record, not in a reported result.
const runOutcomeStopped = "stopped"

// stopOutcome returns the outcome a stop leaves in a run's record:
// outcome itself when it is done or every file in a non-empty outputFiles exists, runOutcomeStopped otherwise.
// A finished run's files outrank the stop, so a stop never turns finished work into a stopped record.
// An empty outputFiles is an unawaited run's, which has no files to finish, so only its outcome can keep it.
func stopOutcome(outcome string, outputFiles []string) string {
	if outcome == string(OutcomeDone) || allOutputFilesExist(outputFiles) {
		return outcome
	}
	return runOutcomeStopped
}

// record returns the handle's copy of the run's record, as no later write of the handle changes it.
// The caller does not hold run.recordMu.
func (run *Run) record() RunState {
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	record := run.state
	// A write may end a wait in place, in the array the list shares.
	record.UsageLimitWaits = slices.Clone(record.UsageLimitWaits)
	return record
}

// updateState applies change to the run's record in one hold of its lock, then to the handle's copy.
// Every field change leaves alone keeps what the record holds, so a stop, a set-aside or a usage-limit wait survives.
// The write also carries every ended usage-limit wait an earlier failed write left out, and the run stops holding them.
// An absent record is written from the handle's copy with change applied.
// The caller holds run.recordMu, which guards the stop mark and run.state.
func (run *Run) updateState(change func(rs *RunState)) error {
	err := updateRunState(run.runDir, func(rs RunState, found bool) (RunState, error) {
		if !found {
			rs = run.state
		}
		run.foldUnrecordedUsageWaits(&rs)
		change(&rs)
		return rs, nil
	})
	if err != nil {
		return err
	}
	run.foldUnrecordedUsageWaits(&run.state)
	run.unrecordedUsageWaits = nil
	change(&run.state)
	return nil
}

// Stop removes the run's strand, when it is removable, and records the stop.
// A record already terminal keeps its outcome.
// A record still reading running keeps running when all its output files exist.
// Any other record, an unawaited run's included, reads stopped.
// A stop racing another writer of the record loses neither change.
// The handle's copy of the record follows what the stop read and wrote.
// That copy also takes every ended usage-limit wait an earlier failed write left out,
// and the run keeps holding such a wait when the record was already terminal.
// A wait on this handle that sees the strand go records stopped, unless the run's files show it done.
func (run *Run) Stop() error {
	run.recordMu.Lock()
	terminal, err := run.changeUnendedRecord(func(rs *RunState) {
		rs.Outcome = stopOutcome(runOutcomeRunning, run.spec.OutputFiles)
	})
	if err == nil && !terminal {
		run.stopMarked = true
	}
	guid := run.state.StrandGUID
	run.recordMu.Unlock()
	if err != nil {
		return fmt.Errorf("shuttle: stop strand %s: record the stop in %s: %w", guid, run.runDir, err)
	}
	run.runner.removeStoppedStartFiles(run.record(), run.runDir)
	return removeStrandIfPresent(run.runner.reed, guid, "the run was stopped by the process that drives it")
}

// updateRelaunchRecord changes the run's record through change, in one hold of its lock.
// A record a stop made terminal is left as it is, and stopped reports it.
func (run *Run) updateRelaunchRecord(change func(rs *RunState)) (stopped bool, err error) {
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	return run.changeUnendedRecord(change)
}

// changeUnendedRecord changes the run's record through change, unless the record is terminal, which it reports.
// The handle's copy of the record follows what the hold read and wrote.
// Each write also carries every ended usage-limit wait an earlier failed write left out of the record,
// and the run holds such a wait apart until a write that carries it succeeds.
// A terminal record is left as it is;
// the handle's copy still takes the held waits, and the run keeps holding them.
// The caller holds run.recordMu.
func (run *Run) changeUnendedRecord(change func(rs *RunState)) (terminal bool, err error) {
	previous := run.state
	err = updateRunState(run.runDir, func(rs RunState, found bool) (RunState, error) {
		if !found {
			rs = run.state
		}
		run.state = rs
		if isTerminalOutcome(rs.Outcome) {
			terminal = true
			run.foldUnrecordedUsageWaits(&run.state)
			return rs, errLeaveRunRecord
		}
		run.foldUnrecordedUsageWaits(&rs)
		change(&rs)
		run.state = rs
		return rs, nil
	})
	if err != nil {
		run.state = previous
	} else if !terminal {
		run.unrecordedUsageWaits = nil
	}
	return terminal, err
}

// stopForRelaunch is the stop verb's relaunch mode: it ends the run's strand process and keeps the strand and its GUID.
// Before ending the process it marks the record relaunching, so every reader of a running run reads it as live.
// It records no outcome, so a wait on the handle keeps its run.
// It reports true, having ended nothing, when a stop already made the record terminal.
// With false and no error, the process is gone and the relaunch may go on.
// With an error from ending the process, it has also ended the strand's hold and cleared the mark, as far as it could.
func (run *Run) stopForRelaunch() (bool, error) {
	markedAt := run.clock.Now().UTC().Format(time.RFC3339)
	guid := run.record().StrandGUID
	stopped, err := run.updateRelaunchRecord(func(rs *RunState) { rs.RelaunchingAt = markedAt })
	if err != nil {
		return false, fmt.Errorf("shuttle: relaunch strand %s: mark the record relaunching in %s: %w", guid, run.runDir, err)
	}
	if stopped {
		return true, nil
	}
	reed := run.runner.reed
	endErr := reed.EndStrandProcess(guid)
	if endErr == nil {
		return false, nil
	}
	if status, statusErr := reed.Status(); statusErr == nil {
		if strand, tracked := strandStatusByGUID(status.Strands, guid); !tracked || !strand.Live {
			logger.Warn("shuttle: ending the strand's process failed over a strand that is no longer live; relaunching it", "strandGUID", guid, "error", endErr)
			return false, nil
		}
	}
	cause := endErr
	if releaseErr := reed.ReleaseStrandHold(guid); releaseErr != nil {
		cause = fmt.Errorf("%w; end its hold: %w", endErr, releaseErr)
	}
	if _, clearErr := run.updateRelaunchRecord(func(rs *RunState) { rs.RelaunchingAt = "" }); clearErr != nil {
		logger.Warn("shuttle: clear the relaunching mark after a failed relaunch stop failed", "strandGUID", guid, "error", clearErr)
	}
	return false, fmt.Errorf("shuttle: relaunch strand %s: end its process: %w", guid, cause)
}

// markedStopped reports whether Stop recorded a stop on this handle.
func (run *Run) markedStopped() bool {
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	return run.stopMarked
}

// StopStrand records the stop and removes the strand guid names.
// It removes the strand only when it is removable: live, held for a relaunch, or an own-window strand with a dead pane.
// It needs only the guid, not a handle from the process that started the run.
// A guid with no run record is stopped by removing its strand.
// A Wait in another process may overwrite the stopped record with its own terminal outcome.
// Either answer is terminal.
func (r *Runner) StopStrand(guid string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	_, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		reason := "a stop of the strand was asked for, and its run record could not be looked up"
		if errors.Is(err, ErrNoRunRecord) {
			reason = "a stop of the strand was asked for, and no run record names it"
		}
		return removeStrandIfPresent(r.reed, guid, reason)
	}
	return r.stopRecorded(runDir, guid, false, "a stop of its run was asked for")
}

// StopFinishedStrand stops the strand guid names of a run that no Wait finalizes.
// A record still reading running whose output files all exist reads done,
// and its session is reported once to the session-end hook, after the strand is gone.
// Any other record, and a guid with none, is stopped as an unfinished run.
func (r *Runner) StopFinishedStrand(guid string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	// A guid whose run is not found has no record to finish.
	if _, runDir, err := FindRun(r.cfg, r.anchorPath, guid); err == nil {
		reportEnd, err := r.recordFinish(runDir, guid)
		if err != nil {
			return err
		}
		defer reportEnd()
	}
	return r.StopStrand(guid)
}

// recordFinish moves the record at runDir of the strand guid names from running to done.
// It does so only when the run's output files all exist.
// Any other record is left as it is.
// With no error, reportEnd reports the session of a run it recorded done, and does nothing for any other.
func (r *Runner) recordFinish(runDir, guid string) (reportEnd func(), err error) {
	var finished RunState
	recorded := false
	err = updateRunState(runDir, func(rs RunState, found bool) (RunState, error) {
		if !found || rs.Outcome != runOutcomeRunning || !allOutputFilesExist(rs.OutputFiles) {
			return rs, errLeaveRunRecord
		}
		rs.Outcome = string(OutcomeDone)
		finished, recorded = rs, true
		return rs, nil
	})
	if err != nil {
		return nil, fmt.Errorf("shuttle: stop strand %s: record the finished run in %s: %w", guid, runDir, err)
	}
	if !recorded {
		return func() {}, nil
	}
	return r.prepareSessionReport(finished, OutcomeDone), nil
}

// RecordInterruptedStop records the run of the strand guid names as stopped and interrupted, and leaves the strand alone.
// Use it when the strand is removed separately and the run's session is resumed later:
// the record keeps the run's directory, and the account its session ran under, until that resume.
// A record already terminal keeps its outcome, and one still reading running whose output files all exist keeps running.
// A guid with no run record has nothing to record.
// A guid that matches no record counts as having none only when every run directory's record is present and readable.
func (r *Runner) RecordInterruptedStop(guid string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	_, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if errors.Is(err, ErrNoRunRecord) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("shuttle: record the stop of strand %s: %w", guid, err)
	}
	reportEnd, err := r.recordStop(runDir, guid, true)
	if err != nil {
		return err
	}
	reportEnd()
	return nil
}

// stopRecorded writes the stop into the record at runDir, then removes the strand guid names.
// It reports the stopped run's session once the removal is over, since a provider may write its whole cost at exit.
// It removes the strand only when it is removable: live, held for a relaunch, or an own-window strand with a dead pane.
// A failed read or write of the record returns its error with the strand untouched.
// reason says why the strand goes, for the record of its removal.
func (r *Runner) stopRecorded(runDir, guid string, interrupted bool, reason string) error {
	reportEnd, err := r.recordStop(runDir, guid, interrupted)
	if err != nil {
		return err
	}
	defer reportEnd()
	return removeStrandIfPresent(r.reed, guid, reason)
}

// recordStop writes the stop of the strand guid names into the record at runDir.
// A stop racing another writer of the record loses neither change.
// A record already terminal keeps its outcome, and one still reading running whose output files all exist keeps running.
// interrupted marks the stopped record as one whose session ended unfinished, which a later start of its role resumes.
// Whatever the record reads, it also removes what a refused start in a tent left for the run.
// With no error, reportEnd reports the session of a run it recorded stopped, and does nothing for any other.
func (r *Runner) recordStop(runDir, guid string, interrupted bool) (reportEnd func(), err error) {
	var held, stopped RunState
	recorded := false
	err = updateRunState(runDir, func(rs RunState, found bool) (RunState, error) {
		held = rs
		if !found || isTerminalOutcome(rs.Outcome) || stopOutcome(runOutcomeRunning, rs.OutputFiles) != runOutcomeStopped {
			return rs, errLeaveRunRecord
		}
		rs.Outcome = runOutcomeStopped
		rs.Interrupted = interrupted
		stopped, recorded = rs, true
		return rs, nil
	})
	if err != nil {
		return nil, fmt.Errorf("shuttle: stop strand %s: record the stop in %s: %w", guid, runDir, err)
	}
	r.removeStoppedStartFiles(held, runDir)
	if !recorded {
		return func() {}, nil
	}
	return r.prepareSessionReport(stopped, Outcome(runOutcomeStopped)), nil
}

// prepareSessionReport returns the function that reports the session of the run record rs to the session-end hook.
// The session ended with outcome, and its ids are read before the call returns.
// The usage, read when the function is called, is what the record's engine reads for every session id the run has had.
// It is the unknown reading when the set no longer holds the engine, or the engine has no UsageReader.
func (r *Runner) prepareSessionReport(rs RunState, outcome Outcome) (report func()) {
	engine, engineName, err := r.engineFor(rs)
	sessionID := rs.SessionID
	var ids, earlier []string
	if err != nil {
		engineName = rs.Engine
	} else {
		sessions := readRunSessions(engine, rs)
		sessionID, ids, earlier = sessions.current(), sessions.ids, sessions.earlier()
	}
	return func() {
		usage := SessionUsage{}
		if reader, ok := engine.(UsageReader); ok && err == nil {
			usage = reader.SessionUsage(ids, r.paneCwd)
		}
		r.reportSessionEnd(SessionEnd{
			SessionID:         sessionID,
			EarlierSessionIDs: earlier,
			Engine:            engineName,
			Role:              rs.Role,
			Model:             rs.Model,
			Worktree:          r.paneCwd,
			StartedAt:         rs.sessionStart(),
			EndedAt:           r.clock.Now(),
			Outcome:           outcome,
			Usage:             usage,
		})
	}
}

// strandRemovable reports whether a stop removes strand:
// a live strand, a strand held for a relaunch whatever its pane state,
// or an own-window strand whose pane is present but not live, a dead pane or one showing only its shell.
func strandRemovable(strand reedengine.StrandStatus) bool {
	return strand.Live || strand.Held || (strand.OwnWindow && strand.Present)
}

// removeStrandIfPresent removes guid's strand when reed tracks it and it is removable.
// It logs the removal, because a removal may kill a real agent process.
// reason says why the strand goes, for the record of its removal.
func removeStrandIfPresent(reed ReedOps, guid, reason string) error {
	status, err := reed.Status()
	if err != nil {
		return fmt.Errorf("shuttle: stop strand %s: probe reed before removing it: %w", guid, err)
	}
	strand, tracked := strandStatusByGUID(status.Strands, guid)
	if !tracked || !strandRemovable(strand) {
		return nil
	}
	logger.Warn("shuttle: stopping a strand", "strandGUID", guid, "live", strand.Live, "reason", reason)
	if _, err := reed.RemoveStrand(guid, false, reason); err != nil {
		return fmt.Errorf("shuttle: stop strand %s: remove it: %w", guid, err)
	}
	return nil
}
