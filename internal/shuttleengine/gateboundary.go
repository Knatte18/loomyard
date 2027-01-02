// gateboundary.go evaluates a gated run's gate list and acts on the verdict at a turn boundary:
// it finalizes the run, re-prompts the writer or keeps a pending entry waiting.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// gateRecheckEvery is the minimum spacing between gate evaluations started with no new arrival.
// It keeps the re-reads of the entries' files rare,
// and a verdict read this much later costs nothing.
const gateRecheckEvery = 5 * time.Second

// maxNoInputBoxReprompts bounds the consecutive re-prompt sends a pane showing no input box may hold.
// The gated run then ends with the attempts spent so far.
// Each held send has already waited out its idle window,
// so the bound ends a wait on a picker shuttle cannot dismiss within a few idle windows, not at the run deadline.
const maxNoInputBoxReprompts = 5

// gateRecheckDue reports whether the minimum recheck spacing has passed since the last gate evaluation.
// It is always true before the first evaluation.
func (run *Run) gateRecheckDue() bool {
	return gateRecheckDueAt(run.lastGateEvalAt, run.clock.Now())
}

// probeExpiry returns the name of the first entry, in list order, whose Expired probe reports expired.
// It also reports whether there is one.
// Off entries and entries without a probe are skipped.
// A probe error counts as not expired and is only logged:
// it warns once per entry and episode, and an answer after an error logs one Info.
func (run *Run) probeExpiry() (string, bool) {
	for _, entry := range run.gate {
		if entry.Attempts <= 0 || entry.Expired == nil {
			continue
		}
		expired, err := entry.Expired()
		if err != nil {
			run.failures.Fail("expiry:"+entry.Name, "shuttle: gate: expiry probe failed, treating the entry as not expired", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "gate", entry.Name, "error", err)
			continue
		}
		run.failures.Recover("expiry:"+entry.Name, "shuttle: gate: expiry probe answers again", "strandGUID", run.record().StrandGUID, "gate", entry.Name)
		if expired {
			return entry.Name, true
		}
	}
	return "", false
}

// gateEntryError builds the error for a gate entry that breaks the gate contract.
// Do not build it with fmt.Errorf in place of errors.New:
// it is an infrastructure fault, not a negative verdict on whether the run finished.
func gateEntryError(name, problem string) error {
	return errors.New("entry " + strconv.Quote(name) + " " + problem)
}

// handleGatedBoundary evaluates the gate list from its first entry at a turn boundary,
// and it reports whether Wait finishes with the returned Result and error.
//
// A pass finalizes done, and so does a failure whose budget is spent.
// A terminal failure (GateResult.Terminal) also finalizes done, whatever the entry's failure count.
// It sends no re-prompt.
// A failure with budget remaining re-prompts and keeps polling.
// A re-prompt send that fails with ErrSessionBusy, ErrSubmissionNotLanded or ErrPaused changes neither count,
// and it is re-sent later, until the run deadline.
// When maxNoInputBoxReprompts such failures follow each other from a pane with no input box, the loop finalizes done.
// The attempts spent so far are kept.
// A re-prompt whose strand can take no keys is the first turn of the writer's session, resumed in a fresh strand.
// It then counts as delivered, unless a stop made the run's record terminal, which ends the loop.
// A resume refused or failed before its strand registers ends the loop, naming both failures.
// Any other re-prompt send failure ends the loop.
// A pending result sends its Send text when non-empty and keeps polling.
// It sets the result's Delivered once the text is delivered.
// A failed pending send is only logged: it leaves the entry pending and the writer at the boundary.
// It never ends the loop.
func (run *Run) handleGatedBoundary() (Result, bool, error) {
	run.lastGateEvalAt = run.clock.Now()
	verdict, gerr := run.evaluateGate(false)
	if gerr != nil {
		return run.identity(), true, fmt.Errorf("shuttle: gate: %w", gerr)
	}
	facts := gateBoundaryFacts{pending: run.gatePending, failedAt: run.gateFailedAt, terminal: run.gateTerminal}
	if at := facts.failedAt; at >= 0 {
		facts.fails, facts.attempts = run.gateFails[at], run.gate[at].Attempts
	}
	switch decideGateBoundary(facts) {
	case gateBoundaryFinalize:
		// finalize reads the verdict evaluateGate just stored and does not re-validate it.
		result, ferr := run.finalize(OutcomeDone)
		return result, true, ferr
	case gateBoundaryPending:
		run.gateVerdict = nil
		if run.gatePendingSend == "" {
			return Result{}, false, nil
		}
		pendingKey := "pending:" + run.gate[run.gatePendingAt].Name
		if serr := run.sendWithin(run.gatePendingSend); serr != nil {
			run.failures.Fail(pendingKey, "shuttle: gate: pending send failed, entry stays pending", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "gate", run.gate[run.gatePendingAt].Name, "error", serr, "way_forward", run.gatePendingWayForward)
			return Result{}, false, nil
		}
		run.failures.Recover(pendingKey, "shuttle: gate: pending send delivered again", "strandGUID", run.record().StrandGUID, "gate", run.gate[run.gatePendingAt].Name)
		if run.gatePendingDelivered != nil {
			*run.gatePendingDelivered = true
		}
		run.gateAtBoundary = false
		run.boundaryHeld = false
		return Result{}, false, nil
	}
	// An entry failed with budget remaining: re-prompt the agent and keep polling.
	failed := run.gateFailedAt
	reprompt := gateRepromptText(run.gateFindingsPath)
	if render := run.gate[failed].Reprompt; render != nil {
		reprompt = render(run.gateFindingsPath)
	}
	serr := run.sendWithin(reprompt)
	if errors.Is(serr, ErrStrandGone) {
		result, finished, rerr := run.relaunchForReprompt(reprompt)
		switch {
		case finished:
			return result, true, rerr
		case rerr != nil:
			serr = fmt.Errorf("%w; resuming the session in a fresh strand failed: %v", serr, rerr)
		default:
			serr = nil
		}
	}
	if serr != nil {
		if errors.Is(serr, ErrSessionBusy) || errors.Is(serr, ErrSubmissionNotLanded) || errors.Is(serr, ErrPaused) {
			var busy *SessionBusyError
			noInputBox := errors.As(serr, &busy) && busy.NoInputBox
			var bounded bool
			run.noBoxReprompts, bounded = heldRepromptCount(run.noBoxReprompts, noInputBox)
			if bounded {
				logger.Warn("shuttle: gate: re-prompt held by a pane with no input box past the bound, ending the loop with the attempts spent so far", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "gate", run.gate[failed].Name, "holds", run.noBoxReprompts, "error", serr)
				run.gateEndCause = fmt.Sprintf("its pane showed no input box through %d re-prompt sends", run.noBoxReprompts)
				result, ferr := run.finalize(OutcomeDone)
				return result, true, ferr
			}
			// No attempt was spent: keep the writer at the boundary and re-send on a later tick.
			// The send clears its own text where it can.
			// An engine that judges idle by its input box fails each re-send busy while the send leaves that box occupied.
			// The loop then ends at the run deadline.
			// A held send is an ordinary retry iteration: Info when it first holds, Debug while it stays held.
			logHeld := logger.Debug
			if !run.unsentReprompt {
				logHeld = logger.Info
			}
			run.unsentReprompt = true
			logHeld("shuttle: gate: re-prompt not delivered, retrying on a later tick without spending an attempt", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "gate", run.gate[failed].Name, "error", serr)
			run.gateVerdict = nil
			return Result{}, false, nil
		}
		logger.Warn("shuttle: gate: re-prompt send failed, ending the loop with the attempts spent so far", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "error", serr)
		run.gateEndCause = fmt.Sprintf("its re-prompt could not be sent: %v", serr)
		result, ferr := run.finalize(OutcomeDone)
		return result, true, ferr
	}
	run.unsentReprompt = false
	run.noBoxReprompts = 0
	run.gateAtBoundary = false
	run.boundaryHeld = false
	run.gateFails[failed]++
	run.gateSent[failed]++
	if run.gateReprompted != nil {
		run.gateReprompted.RecordReprompt()
	}
	run.gateReworkSince[failed] = run.clock.Now()
	for i, entry := range verdict.Entries {
		if entry.State == GateEntryPassed {
			run.gateFails[i] = 0
		}
	}
	// The run directory is deleted on the Done cleanup every exhausted gate takes.
	// So the findings text, not just its path, goes into this Warn line.
	// The Warn is the durable record of why the gate failed.
	// The file was written by evaluateGate, so a read failure here is unexpected, and the loop goes on.
	findingsText, rerr := os.ReadFile(run.gateFindingsPath)
	if rerr != nil {
		findingsText = []byte(fmt.Sprintf("<unreadable: %v>", rerr))
	}
	logger.Warn("shuttle: gate: re-prompting after a failed attempt", "strandGUID", run.record().StrandGUID, "gate", run.gate[failed].Name, "attempt", run.gateFails[failed], "budget", run.gate[failed].Attempts, "findings", string(findingsText))
	// Clear the memo so the next arrival re-validates rather than reading this arrival's stale verdict.
	run.gateVerdict = nil
	return Result{}, false, nil
}

// evaluateGate runs run's gate entries and returns the verdict, memoized on run.gateVerdict.
// A stored memo is returned unchanged, so the gate runs once per settling.
//
// It returns (nil, nil) when run.gate is empty, an ungated run.
//
// The entries run in list order and stop at the first failure:
// an off entry (Attempts 0) is reported off wherever it sits;
// a PassOnCap entry whose failure count has reached its Attempts is not run and is reported let through;
// every other entry is run and is reported passed, failed, or, for a PassOnCap or MayHold entry, waiting;
// every non-off entry after the stopping entry is reported not reached.
// Passed is true only when every entry that is neither off nor PassOnCap passed at this arrival;
// a pending MayHold entry is never a pass.
// Only a failing result of an entry without PassOnCap may set Terminal;
// only a PassOnCap or MayHold entry may answer Pending or set Final.
// A Terminal failing result is recorded on run.gateTerminal, and its Findings text is carried on GateOutcome.Reason.
// The method never changes a count, so an evaluation afresh after a lost session or a deadline cannot change one.
//
// An entry's closure is Gate, replaced by Forked when the run's record carries fork authorization;
// at a final evaluation it is Final, when the entry sets one.
// A gate that could not run has found no defect; it is an infrastructure fault, not a GateResult{Passed: false}.
//
// On a failing entry the method writes GateResult.Findings to <run.runDir>/gateFindingsFileName.
// It overwrites any previous arrival's file, so the agent always reads the current complaint.
// It sets GateOutcome.FindingsPath and GateOutcome.Findings when the outcome did not pass.
// Do not wrap its errors with "shuttle: gate: %w" context here: that context is added outside, and would be doubled.
// Do not build an error here with fmt.Errorf:
// the completionsignal_enforcement_test.go tripwire reserves that marker for the call sites that finalize a run.
//
// GateOutcome.Attempts is the sum of the entries' re-prompts sent.
func (run *Run) evaluateGate(final bool) (*GateOutcome, error) {
	if run.gateVerdict != nil {
		return run.gateVerdict, nil
	}
	if len(run.gate) == 0 {
		return nil, nil
	}
	if err := run.checkPairAfterTent(); err != nil {
		return nil, err
	}
	if len(run.gateFails) != len(run.gate) {
		run.gateFails = make([]int, len(run.gate))
		run.gateSent = make([]int, len(run.gate))
		run.gateSpans = make([][]GateSpan, len(run.gate))
		run.gateReworkSince = make([]time.Time, len(run.gate))
		run.gateHeldAt = -1
	}
	// While a held span is open, no entry of the gate records a gate span, so no two spans of one entry overlap.
	heldAtStart := run.gateHeldAt >= 0
	for _, entry := range run.gate {
		declared := gateEntryFacts{passOnCap: entry.PassOnCap, mayHold: entry.MayHold, setsFinal: entry.Final != nil}
		if problem := gateEntrySpecProblem(declared); problem != "" {
			return nil, gateEntryError(entry.Name, problem)
		}
	}

	outcome := &GateOutcome{Passed: true, Entries: make([]GateEntryOutcome, len(run.gate))}
	failedAt := -1
	pendingAt := -1
	pendingSend, pendingWayForward := "", ""
	var pendingDelivered *bool
	var reprompted RepromptRecorder
	findingsPath, findings := "", ""
	terminal, reason := false, ""
	for i, entry := range run.gate {
		line := GateEntryOutcome{Name: entry.Name, Attempts: run.gateSent[i]}
		outcome.Attempts += run.gateSent[i]
		facts := gateEntryFacts{
			attempts: entry.Attempts, passOnCap: entry.PassOnCap, mayHold: entry.MayHold, setsFinal: entry.Final != nil,
			fails: run.gateFails[i], stopped: failedAt >= 0 || pendingAt >= 0,
		}
		state, settled := gateEntryStateBefore(facts)
		if !settled {
			closure := entry.Gate
			if entry.Forked != nil && run.record().ForkSubagents {
				closure = entry.Forked
			}
			if final && entry.Final != nil {
				closure = entry.Final
			}
			run.beginGateWait(entry.Name)
			run.beginGateHold()
			closureStart := run.clock.Now()
			result, err := closure()
			closureEnd := run.clock.Now()
			run.endGateHold()
			run.endGateWait()
			if err != nil {
				return nil, err
			}
			run.deadline = run.deadline.Add(result.Waited)
			if !heldAtStart {
				run.gateSpans[i] = append(run.gateSpans[i], GateSpan{Kind: GateSpanGate, Start: closureStart, End: closureEnd})
			}
			var problem string
			state, problem = gateResultState(facts, result)
			if problem != "" {
				return nil, gateEntryError(entry.Name, problem)
			}
			switch state {
			case GateEntryWaiting:
				pendingAt = i
				pendingSend = result.Send
				pendingWayForward = result.SendFailedWayForward
				pendingDelivered = result.Delivered
			case GateEntryFailed:
				findingsPath = filepath.Join(run.runDir, gateFindingsFileName)
				if writeErr := os.WriteFile(findingsPath, []byte(result.Findings), 0o644); writeErr != nil {
					return nil, writeErr
				}
				findings = result.Findings
				reprompted = result.Reprompted
				failedAt = i
				if result.Terminal {
					terminal = true
					reason = result.Findings
				}
			}
		}
		line.State = state
		switch state {
		case GateEntryNotReached, GateEntryWaiting, GateEntryFailed:
			if !entry.PassOnCap {
				outcome.Passed = false
			}
		}
		outcome.Entries[i] = line
	}
	if !outcome.Passed {
		outcome.FindingsPath = findingsPath
		outcome.Findings = findings
		outcome.Reason = reason
	}

	evaluationEnd := run.clock.Now()
	if run.gateHeldAt >= 0 && run.gateHeldAt != pendingAt {
		run.closeGateSpans(evaluationEnd)
	}
	if pendingAt >= 0 && run.gateHeldAt < 0 {
		run.gateHeldAt = pendingAt
		run.gateHeldSince = evaluationEnd
	}

	run.gateVerdict = outcome
	run.gateFailedAt = failedAt
	run.gateTerminal = terminal
	run.gateFindingsPath = findingsPath
	run.gatePending = pendingAt >= 0
	run.gatePendingAt = pendingAt
	run.gatePendingSend = pendingSend
	run.gatePendingWayForward = pendingWayForward
	run.gatePendingDelivered = pendingDelivered
	run.gateReprompted = reprompted
	return outcome, nil
}

// gateEndedEarly returns why the run ends while outcome's failing entry still has re-prompts left.
// It returns "" on a pass, a terminal failure and a failure whose entry spent its budget.
// With no cause recorded, it names the session's end or the run's deadline.
func (run *Run) gateEndedEarly(outcome *GateOutcome) string {
	failed := run.gateFailedAt
	if outcome.Passed || failed < 0 || run.gateTerminal || run.gateFails[failed] >= run.gate[failed].Attempts {
		return ""
	}
	if run.gateEndCause != "" {
		return run.gateEndCause
	}
	return "the session ended, or the run reached its deadline, before the writer was re-prompted"
}
