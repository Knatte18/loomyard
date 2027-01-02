// finalize.go ends a run with its outcome: it builds the Result, records the outcome and cleans up,
// and it removes the window a died run leaves behind.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// finalize ends the run with outcome and removes no strand beyond what a done run's cleanup removes.
func (run *Run) finalize(outcome Outcome) (Result, error) {
	return run.finalizeRemovingStrand(outcome, func() {})
}

// finalizeRemovingStrand builds run's terminal Result and persists the classification into the run's RunState.Outcome.
// It performs cleanup for OutcomeDone.
// For fork mode, it audits the session's subagents and attaches the result.
//
// removeStrand removes the strand of an end whose cleanup leaves it.
// It is called exactly once: before the session's end is reported, or on a return that reports none.
//
// This is the single gate verdict site.
// On OutcomeDone it evaluates the gate before the Outcome write, the fork audit and cleanup;
// it stamps the verdict onto result.Gate, so no Done escapes ungated.
// An exhausted gate still takes the ordinary Done-path cleanup.
//
// The Outcome write happens for every terminal outcome, before the fork audit.
// It returns early with (result, err) when AuditForks fails.
// A write placed after the audit would leave a run that classified OutcomeDone persisted at "running";
// that is the live-but-idle state the sentinel exists to prevent, when its pane is still alive on a later resume.
// The write is best-effort: a failed record write is only logged;
// the run already reached its outcome, and failing a successful run over a bookkeeping write would invert the cost.
// The accepted residual is that such a record keeps "running";
// if its pane is also still live and idle, it stays attachable for that one run.
//
// This is also the run's teardown observability point.
// The Live-Substrate Spawn Observability invariant requires teardown to be instrumented as the spawn is:
// without the "run finished" Info line, the durable Info+ trace file would show every run beginning and none ending.
// The cleanup failures are logged at Warn for the same reason:
// a teardown that did not confirm clean is what that level is for.
func (run *Run) finalizeRemovingStrand(outcome Outcome, removeStrand func()) (Result, error) {
	removeStrandOnce := sync.OnceFunc(removeStrand)
	defer removeStrandOnce()
	run.logSessionState(true)
	result := Result{
		Outcome:       outcome,
		SessionID:     run.sessions().current(),
		StrandGUID:    run.record().StrandGUID,
		RunDir:        run.runDir,
		Engine:        run.engineName,
		EndedShells:   run.endedShells(run.clock.Now()),
		EndedAt:       run.clock.Now(),
		SessionStates: slices.Clone(run.shadow.states),
	}
	if err := run.endTent(); err != nil {
		return result, err
	}
	if createdAt, err := time.Parse(time.RFC3339, run.record().CreatedAt); err == nil {
		result.StartedAt = createdAt
	}
	if outcome == OutcomeDone {
		// Rework spans still open end before the final evaluation, so its gate span never overlaps them.
		run.endReworkSpans(result.EndedAt)
		gateOutcome, err := run.evaluateGate(true)
		if err != nil {
			return result, fmt.Errorf("shuttle: gate: %w", err)
		}
		if gateOutcome != nil {
			run.closeGateSpans(result.EndedAt)
			gateOutcome = run.withGateSpans(gateOutcome)
			gateOutcome.EndedEarly = run.gateEndedEarly(gateOutcome)
		}
		result.Gate = gateOutcome
	}

	run.recordMu.Lock()
	recorded := string(outcome)
	stopped := run.stopMarked
	if stopped {
		recorded = stopOutcome(recorded, run.spec.OutputFiles)
	}
	saveErr := run.updateState(func(rs *RunState) { rs.Outcome = recorded })
	run.recordMu.Unlock()
	if saveErr != nil {
		logger.Warn("shuttle: persist run outcome failed (non-fatal)", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "outcome", recorded, "error", saveErr)
	}
	// A run its own Stop ended died of the stop, whatever its session stood in.
	if stall, stalled := apiErrorStallBeforeDeath(run.shadow.states); stalled && outcome == OutcomeDied && !stopped {
		result.DeathCause, result.APIError = stall.Cause, stall.Detail
	}
	// Stamped before the cleanup below removes the run directory;
	// a reader that finds no running run still sees this one has just ended.
	if err := stampRunEnd(filepath.Dir(run.runDir), run.clock.Now()); err != nil {
		logger.Warn("shuttle: stamp the run end failed (non-fatal)", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "error", err)
	}

	sessions := run.sessions()
	result.SessionID = sessions.current()
	if reader, ok := run.engine.(UsageReader); ok {
		result.Usage = reader.SessionUsage(sessions.ids, run.runner.paneCwd)
	}
	// An attached run's spec is rebuilt without its role and model, which its record still holds.
	role, model := run.spec.Role, run.spec.Model
	if role == "" {
		role = run.record().Role
	}
	if model == "" {
		model = run.record().Model
	}
	end := SessionEnd{
		SessionID: result.SessionID, EarlierSessionIDs: sessions.earlier(),
		Engine:    result.Engine,
		Role:      role,
		Model:     model,
		Worktree:  run.runner.paneCwd,
		StartedAt: run.record().sessionStart(),
		EndedAt:   result.EndedAt,
		Outcome:   outcome,
		Usage:     result.Usage,
	}

	if outcome == OutcomeDone && run.record().ForkSubagents {
		audit, err := run.auditAuthorizedForks(result.SessionID)
		if err != nil {
			// The run succeeded and nothing has been cleaned up yet, so the caller gets the whole classified Result.
			// Do not return identity() here: it is for the mechanism-failure exits, where no outcome was reached.
			// Here one was, and the identity fields alone would make a run that finished look like one that never classified.
			// ForkAudit stays nil, which means "not audited".
			removeStrandOnce()
			run.runner.reportSessionEnd(end)
			return result, err
		}
		result.ForkAudit = &audit
	}

	cleaned, strandRemoved := outcome == OutcomeDone && !run.spec.KeepPane, false
	if cleaned {
		if _, err := run.runner.reed.RemoveStrand(run.record().StrandGUID, false, "its run finished"); err != nil {
			logger.Warn("shuttle: cleanup: remove strand failed (non-fatal)", "strandGUID", run.record().StrandGUID, "error", err)
		} else {
			strandRemoved = true
		}
	}
	// A provider may write a session's whole cost only as its process exits,
	// and the run directory can name the account whose folder holds the transcript.
	removeStrandOnce()
	run.runner.reportSessionEnd(end)
	if cleaned {
		if err := removeRunDir(run.runDir); err != nil {
			logger.Warn("shuttle: cleanup: remove run dir failed (non-fatal)", "runDir", run.runDir, "error", err)
		}
	}

	run.logEndedShells(result.EndedShells, strandRemoved)
	logger.Info("shuttle: run finished", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "sessionID", result.SessionID, "outcome", string(outcome), "deathCause", result.DeathCause, "cleanedUp", cleaned)
	return result, nil
}

// auditAuthorizedForks audits the forks of the run's session sessionID, whose record authorizes them.
func (run *Run) auditAuthorizedForks(sessionID string) (ForkAudit, error) {
	auditor, ok := run.engine.(ForkAuditor)
	if !ok {
		return ForkAudit{}, fmt.Errorf("shuttle: run %s: engine %q cannot audit the forks its ForkSubagents record authorizes", run.runDir, run.engineName)
	}
	audit, err := run.auditForks(auditor)
	if err != nil {
		return ForkAudit{}, fmt.Errorf("shuttle: audit forks for session %q: %w", sessionID, err)
	}
	return audit, nil
}

// diedCaptureFileName names the run-directory file that holds an ended run's last pane capture.
const diedCaptureFileName = "died-capture.txt"

// finalizeAndRemoveDiedWindow finalizes the run with outcome, then ends the window of a died run's own-window strand.
func (run *Run) finalizeAndRemoveDiedWindow(outcome Outcome) (Result, error) {
	removeDiedWindow := func() {
		if outcome == OutcomeDied {
			run.removeEndedOwnWindowStrand()
		}
	}
	return run.finalizeRemovingStrand(outcome, removeDiedWindow)
}

// removeEndedOwnWindowStrand saves a died or api-error run's last pane capture to died-capture.txt in the run directory;
// it then removes the run's strand when the strand is tracked, own-window and present.
// A window 0 strand is left in place.
// A failed capture or write is a Warn, and the removal still runs;
// a failed removal is a Warn naming `lym reed remove` as the way forward.
func (run *Run) removeEndedOwnWindowStrand() {
	guid := run.record().StrandGUID
	reed := run.runner.reed
	status, err := reed.Status()
	if err != nil {
		logger.Warn("shuttle: ended run: probe reed before removing its own-window strand failed (non-fatal)", "strandGUID", guid, "error", err)
		return
	}
	strand, tracked := strandStatusByGUID(status.Strands, guid)
	if !tracked || !strand.OwnWindow || !strand.Present {
		return
	}
	if capture, err := reed.CapturePane(guid); err != nil {
		logger.Warn("shuttle: ended run: capture the own-window pane failed (non-fatal)", "strandGUID", guid, "error", err)
	} else if err := os.WriteFile(filepath.Join(run.runDir, diedCaptureFileName), []byte(capture), 0o644); err != nil {
		logger.Warn("shuttle: ended run: save the last pane capture failed (non-fatal)", "runDir", run.runDir, "strandGUID", guid, "error", err)
	}
	if _, err := reed.RemoveStrand(guid, false, "its run ended as died or on an API error"); err != nil {
		logger.Warn("shuttle: ended run: remove the own-window strand failed; run \"lym reed remove\" to clear it", "strandGUID", guid, "error", err)
		return
	}
	logger.Info("shuttle: removed an ended run's own-window strand", "runDir", run.runDir, "strandGUID", guid)
}
