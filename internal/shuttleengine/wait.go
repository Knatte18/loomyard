// wait.go waits for a run's terminal outcome:
// it holds the wait loop, its poll interval and the time the deadline leaves out.
// It also holds the answers to an expired deadline and a failed mechanism.
//
// # Completion Signal Invariant
//
// Any code path in this package that finalizes a negative answer to "did this run finish":
// it must first consult allOutputFilesExist over the run's OutputFiles.
// These negative answers include OutcomeDied, OutcomeTimeout, OutcomeAPIError and runOutcomeStopped records.
// So do a mechanism-failure error and a verdictRespawnEligible.
// Consult it directly or through a helper that does, and never reimplement it.
// The tripwire test completionsignal_enforcement_test.go guards the rule.
//
// A deadline running out, lost bookkeeping or a read that keeps failing says that something went wrong,
// not whether the run finished.
// The agent's output files are its return value,
// so a run that wrote all of them finished, whatever went wrong afterwards.
// Recording it as a failure makes the next resume archive the finished files and re-run an expensive LLM step.
//
// The rule rests on one structural precondition:
// a *Run with an empty OutputFiles exists only for an unawaited session, which never reaches Wait or Attach.
// allOutputFilesExist answers false for an empty list, so no negative answer of an unawaited run reads as finished.

package shuttleengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// pollFloor is the shortest poll interval; a configured value below it is floored to it.
const pollFloor = time.Second

// pollInterval returns the wait's tick interval.
// A configured value below the shortest poll interval, non-positive values included, is silently floored to it,
// so the wait cannot busy-spin.
func pollInterval(cfg Config) time.Duration {
	interval := time.Duration(cfg.PollIntervalMS) * time.Millisecond
	if interval < pollFloor {
		return pollFloor
	}
	return interval
}

// dismissalGap returns the spacing of two gate confirmations with no caret move between, also the probe backoff ceiling:
// the poll interval of cfg times cfg.LivenessEveryNPolls, with a non-positive multiple counted as 1.
func dismissalGap(cfg Config) time.Duration {
	livenessEvery := cfg.LivenessEveryNPolls
	if livenessEvery <= 0 {
		livenessEvery = 1
	}
	return pollInterval(cfg) * time.Duration(livenessEvery)
}

// maxEventsReadRetries bounds consecutive event-read failures before reporting a mechanism failure.
const maxEventsReadRetries = 3

// ErrAgentDied reports that a run's provider started and then died before it wrote its outputs.
// shuttle never returns it.
// A caller that turns an OutcomeDied result into an error wraps it,
// so a classifier can tell the death from other failures.
var ErrAgentDied = errors.New("shuttle: the agent died before it wrote its outputs")

// ErrAgentDiedOnAPIError reports that a run's agent died, or its run ended api-error, on an API-error stall.
// shuttle never returns it.
// A caller that turns such a result into an error wraps it,
// so a classifier can tell an end that followed a failure of the provider's API from any other.
var ErrAgentDiedOnAPIError = errors.New("shuttle: the agent's session stood stalled on an API error")

// Wait blocks until run reaches a terminal outcome.
// A turn end without every output file is held, never terminal, and a hold never extends the run deadline.
// The run ends on OutcomeDone, OutcomeDied, a liveness mechanism failure or OutcomeTimeout.
// It ends on OutcomeAPIError once a spec's APIErrorRetries re-sends of API-error turn ends are spent.
// With no APIErrorRetries, one re-send follows a stall that stood for a bound, and an uncleared stall ends the run.
// It ends at once on a turn end the engine marks ModelRejected.
//
// A result with an error has an empty Outcome but still carries the run's identity: SessionID, StrandGUID and RunDir.
// The caller needs them to diagnose, resume or tear down the run: no cleanup ran,
// so the run directory is still on disk and the strand may still be registered.
//
// A mechanism failure is never reported as OutcomeDied, since the run may still be alive.
// A status without this run's strand, or one that holds it with no pane bound, is such a failure.
// The exception is a handle whose own Stop removed the strand:
// a status without it ends the run as OutcomeDied, recorded as stopped unless the files show the run done.
func (run *Run) Wait() (Result, error) {
	cfg := run.runner.cfg
	interval := pollInterval(cfg)
	livenessEvery := cfg.LivenessEveryNPolls
	if livenessEvery <= 0 {
		livenessEvery = 1
	}
	startupTimeout := time.Duration(cfg.StartupTimeoutS) * time.Second
	startupDeadline := run.clock.Now().Add(startupTimeout)

	// Only a persisted Started fact skips the startup probe:
	// liveness reads cannot tell a booted provider from a failed launch or a killed driver.
	// A probe against a mid-turn pane would misclassify a live agent as OutcomeDied.
	// It could also play the trust-dismiss keys into a live agent's pane when its capture trips a dialog needle.
	// For an attached run never marked Started, the startup window counts from this Wait call's entry.
	started := run.record().Started
	run.sessionLiveness = sessionLivenessState{}
	eventsFailures := 0
	statusFailures := 0

	// A mark left by a crashed step is gone at the next touch,
	// and every return leaves none behind.
	run.clearWait()
	run.endGateHold()
	defer run.endWait()
	run.armHoldGuard()

	// The signal cursor starts at the prompt offset on every path, never at run.offset, which an attach may start later.
	run.shadow = sessionShadow{active: true, cursor: run.record().PromptOffset}
	defer func() { run.shadow.active = false }()

	// The dialog latch reads asks from the larger of the prompt offset and the last dialog-notified offset,
	// so a reattach never re-notifies a dialog it already did.
	run.dialog = dialogLatch{cursor: max(run.record().PromptOffset, run.record().DialogNotifiedOffset)}
	run.apiErrors = apiErrorWatch{cursor: run.record().PromptOffset}
	run.restoreUsageLimitWait()
	// Each Wait warns afresh, since each attach starts a fresh deadline.
	run.deadlineNotice = deadlineWatch{}

	run.turnSince = run.clock.Now()
	for tick := 1; ; tick++ {
		run.observePause()
		if result, finished, ferr := run.settleStaleRelaunch(); finished {
			return result, ferr
		}
		run.deliverPromptOnAttach()
		run.retypeLostPrompt()
		outcome, held, err := run.pollEventsTick()
		if err == nil && run.turnStartRead {
			run.turnSince = run.clock.Now()
			// Ended here, before a finishing outcome of the same tick returns, so the record never keeps the wait unended.
			run.endUsageLimitWaitAtTurnStart()
		}
		run.syncShellWait()
		if err == nil && (run.eventsRead || run.turnStartRead) {
			run.endHeldWait()
			run.pendingHold = nil
		}
		if err == nil && (run.eventsRead || run.turnStartSeen) {
			run.replyHold = nil
		}
		if err != nil {
			eventsFailures++
			if eventsFailures >= maxEventsReadRetries {
				// A satisfied file contract outranks this mechanism failure;
				// it outranks every other negative answer in the loop.
				if result, ferr, ok := run.finishedDespiteMechanismFailure(); ok {
					return result, ferr
				}
				return run.identity(), fmt.Errorf("shuttle: events file unreadable after %d attempts: %w", maxEventsReadRetries, err)
			}
		} else {
			eventsFailures = 0
			if held != nil {
				// A turn end without every output file never ends the run.
				// The log line puts each one in the durable trace.
				logger.Info("shuttle: turn end held, output files missing", "strandGUID", run.record().StrandGUID, "offset", held.offset, "lastAssistantMessage", held.message)
				result, finished, action, serr := run.switchAccountAtLimit(held)
				switch {
				case finished:
					return result, serr
				case action == limitSwitched:
					run.reseedAfterRelaunch()
				case action == limitWaits:
					// The wait sends no notice: the parent cannot act before the reset.
					if !run.turnStartRead {
						run.beginHeldWait(held.offset)
					}
				default:
					run.handleHeldTurnEnd(held)
				}
			} else if outcome != "" && (outcome != OutcomeDone || len(run.gate) == 0) {
				// Any other outcome, or a Done with no gate, finalizes at once.
				// The exception is a Done held while the agent awaits a reply.
				if outcome != OutcomeDone || !run.holdForReply() {
					return run.finalizeAndRemoveDiedWindow(outcome)
				}
			} else if outcome == OutcomeDone {
				// A gated Done marks the writer's turn boundary: per-turn gate state resets here.
				run.endReworkSpans(run.clock.Now())
				run.gateAtBoundary = true
				run.startCleared = false
				run.unsentReprompt = false
				run.noBoxReprompts = 0
				run.boundaryHeld = false
				if run.covered {
					// A pause covers the session: nothing is evaluated or sent until the first uncovered tick.
					run.boundaryHeld = true
				} else if !run.holdForReply() && run.boundaryIdle() {
					// A boundary held for a reply is evaluated once the hold ends.
					if result, finished, ferr := run.handleGatedBoundary(); finished {
						return result, ferr
					}
				}
			} else if run.boundaryHeld && !run.covered && run.gateAtBoundary {
				// The pause lifted: evaluate the held arrival as if it had come now, unless it is held for a reply.
				run.boundaryHeld = false
				if !run.holdForReply() && run.boundaryIdle() {
					if result, finished, ferr := run.handleGatedBoundary(); finished {
						return result, ferr
					}
				}
			} else if run.replyHold != nil {
				// A turn end held for a reply: it ends once no reply is awaited, and nothing else is evaluated meanwhile.
				if result, finished, ferr := run.releaseReplyHold(); finished {
					return result, ferr
				}
			} else if !run.covered && (run.gatePending || run.unsentReprompt) && run.gateAtBoundary {
				// No new arrival, an entry is pending or a re-prompt is unsent, and the writer is idle:
				// re-evaluate, so a verdict recorded since is read without waiting for the writer to speak.
				// A pending entry is re-read at most once per gateRecheckEvery;
				// an unsent re-prompt is retried every tick, since that sends a re-prompt and reads no verdict.
				if (run.unsentReprompt || run.gateRecheckDue()) && run.boundaryIdle() {
					if result, finished, ferr := run.handleGatedBoundary(); finished {
						return result, ferr
					}
				}
			} else if !run.covered && run.startCleared && run.startHoldReleased() {
				// The boundary a turn start cleared is restored: evaluate it as on a new turn end, pending or not.
				if result, finished, ferr := run.handleGatedBoundary(); finished {
					return result, ferr
				}
			} else if len(run.gate) != 0 && !run.gateAtBoundary && run.gateRecheckDue() {
				// Nothing arrived and the writer is off the boundary, mid-turn or with no boundary seen since an attach:
				// ask the entries' read-only probes whether a wait bound has run out.
				// The writer's own turn end would otherwise never show that.
				run.lastGateEvalAt = run.clock.Now()
				if name, expired := run.probeExpiry(); expired {
					logger.Info("shuttle: gate: entry wait expired off the boundary, finalizing", "strandGUID", run.record().StrandGUID, "sessionID", run.record().SessionID, "gate", name)
					run.gateEndCause = fmt.Sprintf("the %s entry's wait ran out", name)
					run.gateVerdict = nil
					return run.finalize(OutcomeDone)
				}
			}
		}

		run.advanceUsageLimitWait()
		if result, finished, ferr := run.retryAPIError(); finished {
			return result, ferr
		}
		run.sendShellNudge()
		run.settleDeferredHold()
		run.watchDialog()
		run.watchDeadline()
		run.logSessionState(tick%livenessEvery == 0)

		if tick%livenessEvery == 0 {
			livenessOutcome, err := run.checkLivenessTick(&started, startupDeadline, false)
			if err != nil {
				statusFailures++
				if statusFailures >= maxStatusRetries {
					// A satisfied file contract outranks this mechanism failure;
					// it outranks every other negative answer in the loop.
					if result, ferr, ok := run.finishedDespiteMechanismFailure(); ok {
						return result, ferr
					}
					switch {
					case errors.Is(err, errStrandNotTracked):
						return run.identity(), fmt.Errorf("shuttle: reed did not track strand %q on %d consecutive liveness checks: %w", run.record().StrandGUID, maxStatusRetries, err)
					case errors.Is(err, errStrandPaneBindingCleared):
						return run.identity(), fmt.Errorf("shuttle: reed held no pane binding for strand %q on %d consecutive liveness checks: %w", run.record().StrandGUID, maxStatusRetries, err)
					default:
						return run.identity(), fmt.Errorf("shuttle: reed status failed %d times consecutively: %w", maxStatusRetries, err)
					}
				}
			} else {
				statusFailures = 0
				if livenessOutcome != "" {
					return run.finalizeAndRemoveDiedWindow(livenessOutcome)
				}
			}
		}

		if !run.covered && run.clock.Now().After(run.deadline) {
			// The run deadline answers whether the clock ran out, not whether the run finished.
			// A run whose every output file is on disk finished, whatever the clock says,
			// so the expiry is classified rather than taken as OutcomeTimeout.
			return run.finalize(run.classifyDeadlineExpiry(OutcomeTimeout))
		}

		run.clock.Sleep(interval)
	}
}

// observePause moves run.deadline by the newly excluded time and records whether a pause covers the run's session.
// The excluded time is the union of the sleeps, the paused intervals, the usage-limit waits and the gate waits.
// The deadline thus counts none of them.
// Sleeps are detected only when the run's clock is an AwakeClock.
// A runner with no pause geometry never covers the run.
// An unreadable record reads as uncovered, and it logs one Warn per change of error.
func (run *Run) observePause() {
	now := run.clock.Now()
	if awake, ok := run.clock.(AwakeClock); ok {
		run.sleeps.Observe(now, awake.Awake())
	}
	var coverage pauserecord.Coverage
	if geometry := run.runner.pause; geometry.RecordPath != "" {
		var err error
		coverage, err = pauserecord.ReadCoverage(geometry.RecordPath, run.coverageSlug(), now)
		switch {
		case err == nil:
			run.pauseReadError = ""
		case err.Error() != run.pauseReadError:
			run.pauseReadError = err.Error()
			logger.Warn("shuttle: pause record unreadable, reading the run as uncovered", "strandGUID", run.record().StrandGUID, "error", err)
		}
	}
	run.covered = coverage.Covered
	run.recordMu.Lock()
	waits := run.state.usageLimitIntervals()
	// A wait the record could not take still counts for the run's own deadline.
	if pending := run.usageWait; pending != nil {
		if _, recorded := run.state.usageLimitWaitAt(pending.Offset); !recorded {
			waits = append(waits, pending.interval())
		}
	}
	for _, ended := range run.unrecordedUsageWaits {
		if recorded, found := run.state.usageLimitWaitAt(ended.Offset); !found || !recorded.Ended {
			waits = append(waits, ended.interval())
		}
	}
	run.recordMu.Unlock()
	excluded := pauserecord.Excluded(slices.Concat(run.sleeps.Sleeps(), coverage.Intervals, waits, run.gateWaitSpans(now)), run.createdAt, now)
	run.deadline = run.deadline.Add(excluded - run.deadlineExcluded)
	run.deadlineExcluded = excluded
}

// coverageSlug returns the slug the run's own session is judged by.
// It uses the slug of the strand name in the run's record.
// Failing that, it uses the slug of the name reed reports for the strand, and then the runner's geometry slug.
func (run *Run) coverageSlug() string {
	if run.sessionSlugKnown {
		return run.sessionSlug
	}
	slug, resolved := run.runner.resolveTargetSlug(run.record().StrandGUID, run.record().StrandName)
	if resolved && run.record().StrandName == "" {
		run.sessionSlug, run.sessionSlugKnown = slug, true
	}
	return slug
}

// classifyDeadlineExpiry reports the outcome for a deadline that has just expired: OutcomeDone when
// the run's file contract is already satisfied, and expired otherwise.
// A deadline answers whether the clock has run out, not whether the run finished, so the file contract outranks it.
func (run *Run) classifyDeadlineExpiry(expired Outcome) Outcome {
	if allOutputFilesExist(run.spec.OutputFiles) {
		return OutcomeDone
	}
	return expired
}

// finishedDespiteMechanismFailure finalizes the run as OutcomeDone if its file contract is satisfied.
// It reports whether it did.
// A mechanism failure does not say whether the run finished, so a satisfied file contract outranks it.
// Without this check, a run could be recorded as a mechanism failure after its agent wrote every output file;
// if reed.json was left corrupt, the next resume would archive the finished files and re-run the step.
// That is the rework the Completion Signal Invariant exists to prevent.
// When the contract is not satisfied, it returns a zero Result and a nil error, with false.
func (run *Run) finishedDespiteMechanismFailure() (Result, error, bool) {
	if allOutputFilesExist(run.spec.OutputFiles) {
		result, err := run.finalize(OutcomeDone)
		return result, err, true
	}
	return Result{}, nil, false
}

// identity returns the run's identifying fields with an empty Outcome.
// It is the Result for a run that reached no classification;
// the caller keeps the handles it needs to diagnose, resume, or tear down the run.
func (run *Run) identity() Result {
	return Result{
		SessionID:  run.sessions().current(),
		StrandGUID: run.record().StrandGUID,
		RunDir:     run.runDir,
		Engine:     run.engineName,
	}
}
