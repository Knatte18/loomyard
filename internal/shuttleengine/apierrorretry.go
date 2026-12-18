// apierrorretry.go re-sends the turn of a run whose provider's API ended a turn on an error.
// A spec that sets APIErrorRetries re-sends after a back-off; any other re-sends once a stall has stood for a bound.
// Any other also hands a stall the provider's usage limit caused to the engine's account switch.
// It ends the run OutcomeAPIError once the re-sends are spent, or at once when the provider rejected the session's model.
// It reads the session signals itself, since an API-error turn end is no event the run loop classifies.

package shuttleengine

import (
	"bytes"
	"cmp"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// apiErrorRetryBackoff is how long after the first API-error turn end is read its turn is re-sent; the wait doubles with each later API-error turn end.
// It is long enough for a provider's passing server error to clear and short enough to leave a settler most of its deadline.
// It is also how long an API-error turn end stands before a run with no APIErrorRetries first reads its usage limit.
// Such a run also waits that long on a re-sent turn's new failure before it acts on it.
const apiErrorRetryBackoff = 30 * time.Second

// apiErrorStallBound is how long a session may stand stalled on an API-error turn end before the run acts.
// It applies to a run with no APIErrorRetries.
// Once it has passed, the turn is re-sent once; once it passes again with the stall still standing, the run ends.
// It leaves a watcher outside the run several minutes to revive the session first.
const apiErrorStallBound = 10 * time.Minute

// apiErrorRetryLine is the one line a run whose turn ended on an API error is given to carry on.
const apiErrorRetryLine = "[lym] Your last turn ended on an API error. Carry on with your task where you stopped."

// apiErrorUnknownText is the error text a run ends on when the API-error turn end read carried none.
const apiErrorUnknownText = "unknown error"

// apiErrorWatch is what one Wait keeps to re-send a turn the provider's API ended.
type apiErrorWatch struct {
	// cursor is the events-file offset the next signal read starts from; it starts at the prompt offset, so an attach counts the run's earlier API errors.
	cursor int64
	// handledOffset is the events-file offset past the last turn end an account switch handled; no read starts before it.
	// Such a turn end is neither counted nor re-sent.
	handledOffset int64
	// turnEnds counts the turn ends, API-error ones included, past the record's launch offset.
	// It is seeded with those before the cursor, so a load turn's end counts as the first.
	// Only the first can be a refused resume's.
	turnEnds int
	// turnEndsSeeded is true once turnEnds holds the turn ends between the launch offset and the cursor.
	turnEndsSeeded bool
	// errors counts the API-error turn ends read past the prompt offset.
	errors int
	// pending is true while the newest turn signal read is an API-error turn end.
	pending bool
	// rejected is true when the pending turn end is one the provider marked ModelRejected.
	rejected bool
	// authFailed is true when the pending turn end is one the provider marked AuthFailed,
	// and no login renewal restarted the session for it yet.
	authFailed bool
	// raw is the pending turn end's events line, which the usage-limit reading is taken from.
	// limited is true once that reading found the provider's usage limit, and limitRead once the reading was taken.
	raw       []byte
	limited   bool
	limitRead bool
	// offset is the events-file offset past the pending turn end's line.
	offset int64
	// text is the pending turn end's error text, and readAt when Wait read it.
	// readExcluded is the time the run's deadline had excluded by then.
	text         string
	readAt       time.Time
	readExcluded time.Duration
	// stallResentAt is when the turn of the current stall was re-sent, for a run with no APIErrorRetries.
	// It is zero before the re-send.
	// A turn end that is no API error, or a session start, ends the stall and clears it.
	// So does an account switch that takes the stall's usage limit.
	// An API error also clears it when it is read at least apiErrorStallBound after the re-send and follows a turn start.
	// Such an error opens a new stall.
	// resentOffset is the offset of the turn end that was re-sent, and resentExcluded the excluded time at the re-send.
	stallResentAt  time.Time
	resentOffset   int64
	resentExcluded time.Duration
	// login is the state for restarting a tented session whose login failed.
	// It starts from the run's record, so a reattach neither notices nor restarts again for a failed login an earlier wait handled,
	// and a relaunch of the session keeps it.
	login loginWatch
}

// retryAPIError acts on an API-error turn end of a run, and reports whether Wait finishes with the returned Result and error.
// A turn end on an API error stays pending until a turn start, a turn end or a session start is read after it.
// While one the engine marks ModelRejected is pending and no pause covers the run, the run ends at once through classifyDeadlineExpiry, whatever the spec's APIErrorRetries, since no re-send changes the model.
// For any other, a spec that sets no APIErrorRetries has its stall bounded by boundAPIErrorStall.
// The exception is an ungated run with every output file on disk, which ends done at once.
// A gated one stays under the bound, since its files may be left from an earlier arrival while the writer reworks.
// For a spec that sets them, the n-th such turn end is re-sent while it is pending and no pause covers the run.
// It is re-sent with apiErrorRetryLine once apiErrorRetryBackoff times 2^(n-1) has passed since it was read.
// The turn end past the last re-send, or one that leaves every output file on disk, ends the run through classifyDeadlineExpiry: done when the files exist, else OutcomeAPIError with Result.APIError naming the error.
// A send that fails is logged once per episode and tried again on a later tick, bounded by the run deadline.
// Under a spec that sets APIErrorRetries, a usage-limited session is handled like any other API error:
// it is re-sent and handed on.
// The exception is a turn end the engine's account switch took, by a relaunch or by a wait until the limit's reset:
// that turn end is neither counted nor re-sent here.
// A refused resume is the other exception.
// It is the first turn end past the record's launch offset.
// It must be an API error no usage limit caused.
// The launch must have resumed a session whose transcript it copied.
// Such a turn end is neither counted nor re-sent, whatever the spec's APIErrorRetries.
// The session starts fresh in the same run, and a finished relaunch ends Wait with its result.
// A failed login of a tented session is the third exception, and no refused resume.
// It is a turn end the engine marks AuthFailed, pending while no pause covers the run.
// The session's login is then renewed and the session resumed.
// That turn end is neither counted nor re-sent, and a finished restart ends Wait with its result.
// A login that is not renewed leaves the turn end to be handled as any other API error.
// While it stays pending, the renewal is tried again at most once per tentingCheckEvery.
// An engine without SessionSignalParser and an unreadable events file change nothing.
func (run *Run) retryAPIError() (Result, bool, error) {
	parser, ok := run.engine.(SessionSignalParser)
	if !ok {
		return Result{}, false, nil
	}
	watch := &run.apiErrors
	if !watch.turnEndsSeeded {
		watch.turnEndsSeeded = true
		watch.turnEnds = run.turnEndsBetween(parser, run.state.LaunchOffset, watch.cursor)
	}
	watch.cursor = max(watch.cursor, watch.handledOffset)
	data, _, err := readEventsFrom(run.state.EventsPath, watch.cursor)
	if err != nil {
		return Result{}, false, nil
	}
	if len(data) > 0 {
		signals, consumed := parser.ParseSessionSignals(data)
		ends := signalEndOffsets(data, watch.cursor, signals)
		watch.cursor += int64(consumed)
		for i, signal := range signals {
			first := false
			isTurnEnd := signal.Kind == SessionSignalAPIErrorTurnEnd || signal.Kind == SessionSignalTurnEnd
			if isTurnEnd && ends[i] > run.state.LaunchOffset {
				watch.turnEnds++
				first = watch.turnEnds == 1
			}
			if signal.Kind == SessionSignalAPIErrorTurnEnd && refusedResume(run.state, signal, first, run.usageLimited(&heldTurnEnd{raw: signal.Raw})) {
				if result, finished, handled, err := run.startFreshAfterRefusedResume(); handled {
					return result, finished, err
				}
			}
			switch signal.Kind {
			case SessionSignalAPIErrorTurnEnd:
				watch.errors++
				// With nothing pending, a turn start was read since the re-send:
				// a re-sent turn that ran this long was revived, so this error opens a new stall.
				// The error is timed by its own stamp where it has one, since a later wait reads it long after it happened.
				if !watch.pending && !watch.stallResentAt.IsZero() {
					now := run.clock.Now()
					if run.awakeSince(watch.stallResentAt, watch.resentExcluded)-now.Sub(cmp.Or(signal.At, now)) >= apiErrorStallBound {
						run.clearAPIErrorResend()
					}
				}
				watch.pending, watch.rejected, watch.text = true, signal.ModelRejected, signal.ErrorText
				watch.readAt, watch.readExcluded = run.clock.Now(), run.deadlineExcluded
				watch.authFailed = signal.AuthFailed
				watch.raw, watch.offset, watch.limited, watch.limitRead = signal.Raw, ends[i], false, false
				if resent := run.state.APIErrorResend; resent != nil && resent.Offset == ends[i] {
					// The recorded excluded time may hold sleeps only the earlier wait saw;
					// capping it keeps a later pause from counting against the bound.
					watch.stallResentAt, watch.resentOffset, watch.resentExcluded = resent.At, resent.Offset, min(resent.Excluded, run.deadlineExcluded)
				}
			case SessionSignalTurnStart:
				watch.pending, watch.rejected, watch.authFailed = false, false, false
			case SessionSignalTurnEnd, SessionSignalSessionStart:
				watch.pending, watch.rejected, watch.authFailed = false, false, false
				run.clearAPIErrorResend()
			}
			if signal.Kind == SessionSignalTurnEnd && watch.login.restarted {
				watch.login.restarted = false
				run.recordLoginWatch()
			}
		}
	}
	if !watch.pending || run.covered {
		return Result{}, false, nil
	}
	if watch.authFailed && watch.login.renewalDue(run.clock.Now()) {
		if result, finished, handled, err := run.restartAfterLoginFailure(); handled {
			watch.authFailed = false
			return result, finished, err
		}
	}
	outcome := run.classifyDeadlineExpiry(OutcomeAPIError)
	if watch.rejected {
		return run.endOnAPIError(outcome, "shuttle: run ended at once on a model the provider rejected")
	}
	if run.spec.APIErrorRetries <= 0 {
		if outcome == OutcomeDone && len(run.gate) == 0 {
			return run.endOnAPIError(outcome, "shuttle: run ended on an API error with every output file written")
		}
		return run.boundAPIErrorStall(outcome)
	}
	if watch.errors > run.spec.APIErrorRetries || outcome == OutcomeDone {
		return run.endOnAPIError(outcome, "shuttle: run ended on API errors its re-sends did not clear")
	}
	if run.clock.Now().Sub(watch.readAt) < apiErrorRetryBackoff<<(watch.errors-1) {
		return Result{}, false, nil
	}
	if err := run.sendWithin(apiErrorRetryLine); err != nil {
		run.failures.Fail("api-error re-send", "shuttle: re-send after an API error not delivered, retrying on a later tick", "strandGUID", run.state.StrandGUID, "apiErrors", watch.errors, "error", err)
		return Result{}, false, nil
	}
	run.failures.Recover("api-error re-send", "shuttle: re-send after an API error delivered again", "strandGUID", run.state.StrandGUID)
	watch.pending = false
	logger.Info("shuttle: re-sent a turn the provider's API ended on an error", "strandGUID", run.state.StrandGUID, "apiErrors", watch.errors, "retries", run.spec.APIErrorRetries, "error", watch.text)
	return Result{}, false, nil
}

// boundAPIErrorStall acts on the pending API-error turn end of a run whose spec sets no APIErrorRetries,
// so a session stalled on an API error does not stand until the run's deadline.
// A turn end the provider's usage limit caused goes to takeAPIErrorLimit.
// No re-send gets past such a limit before its reset.
// The limit's transcript entry may land after the turn end's own line,
// so the limit is read once the turn end has stood for apiErrorRetryBackoff, and again before the run acts on the stall.
// Once any other turn end has stood for apiErrorStallBound, its turn is re-sent once with apiErrorRetryLine.
// A re-sent turn that fails within apiErrorStallBound of the re-send ends the run through classifyDeadlineExpiry.
// The run ends once that failure has stood for apiErrorRetryBackoff.
// A turn that fails later opens a new stall with its own bound and re-send.
// It also ends once the stall still stands apiErrorStallBound after the re-send with no turn started.
// A send that fails is logged once per episode and tried again on a later tick,
// and the run ends once the stall has stood twice the bound with no re-send delivered.
// Both bounds count awake, unpaused time.
func (run *Run) boundAPIErrorStall(outcome Outcome) (Result, bool, error) {
	watch := &run.apiErrors
	resent := !watch.stallResentAt.IsZero()
	stalledFor := run.awakeSince(watch.readAt, watch.readExcluded)
	if !watch.limitRead && stalledFor >= apiErrorRetryBackoff && run.readStallLimit() {
		return run.takeAPIErrorLimit()
	}
	switch {
	case watch.limited:
		return Result{}, false, nil
	case !resent && stalledFor < apiErrorStallBound:
		return Result{}, false, nil
	case resent && watch.offset == watch.resentOffset && run.awakeSince(watch.stallResentAt, watch.resentExcluded) < apiErrorStallBound:
		return Result{}, false, nil
	case resent && watch.offset != watch.resentOffset && stalledFor < apiErrorRetryBackoff:
		return Result{}, false, nil
	}
	if run.readStallLimit() {
		return run.takeAPIErrorLimit()
	}
	if resent {
		return run.endOnAPIError(outcome, "shuttle: run ended on an API-error stall its re-send did not clear")
	}
	if err := run.sendWithin(apiErrorRetryLine); err != nil {
		run.failures.Fail("api-error re-send", "shuttle: re-send after an API error not delivered, retrying on a later tick", "strandGUID", run.state.StrandGUID, "apiErrors", watch.errors, "error", err)
		if stalledFor >= 2*apiErrorStallBound {
			return run.endOnAPIError(outcome, "shuttle: run ended on an API-error stall no re-send reached")
		}
		return Result{}, false, nil
	}
	run.failures.Recover("api-error re-send", "shuttle: re-send after an API error delivered again", "strandGUID", run.state.StrandGUID)
	watch.stallResentAt, watch.resentOffset, watch.resentExcluded = run.clock.Now(), watch.offset, run.deadlineExcluded
	run.recordAPIErrorResend(&APIErrorResend{Offset: watch.resentOffset, At: watch.stallResentAt, Excluded: watch.resentExcluded})
	logger.Info("shuttle: re-sent a turn that stood stalled on an API error", "strandGUID", run.state.StrandGUID, "stalledFor", stalledFor, "error", watch.text)
	return Result{}, false, nil
}

// readStallLimit reads whether the provider's usage limit caused the pending API-error turn end, and keeps a limit found.
func (run *Run) readStallLimit() bool {
	watch := &run.apiErrors
	watch.limitRead = true
	watch.limited = watch.limited || run.usageLimited(&heldTurnEnd{raw: watch.raw})
	return watch.limited
}

// takeAPIErrorLimit gives the usage limit that caused the pending API-error turn end to the engine's account switch.
// It is given as the limit of a held turn end is.
// The switch relaunches the session under another account,
// or the turn end is held uncounted until the limit's capped reset, when its turn is sent again once.
// The hold shows while that wait lasts.
// Either way the stall is over, and a re-send it had is forgotten.
// A limit no switch takes leaves the stall standing.
// finished is true when the relaunch ended the run, and the Result and error are Wait's own.
func (run *Run) takeAPIErrorLimit() (Result, bool, error) {
	watch := &run.apiErrors
	result, finished, action, err := run.switchAccountAtLimit(&heldTurnEnd{raw: watch.raw, offset: watch.offset})
	if finished {
		return result, true, err
	}
	switch action {
	case limitSwitched:
		run.clearAPIErrorResend()
		run.reseedAfterRelaunch()
	case limitWaits:
		run.clearAPIErrorResend()
		run.beginHeldWait(watch.offset)
	}
	return Result{}, false, nil
}

// awakeSince returns the awake, unpaused time passed since at.
// excludedThen is the time the run's deadline had excluded at that moment.
func (run *Run) awakeSince(at time.Time, excludedThen time.Duration) time.Duration {
	return run.clock.Now().Sub(at) - max(0, run.deadlineExcluded-excludedThen)
}

// clearAPIErrorResend forgets the re-send of a stall that is over, in the watch and in the run's record.
func (run *Run) clearAPIErrorResend() {
	if run.apiErrors.stallResentAt.IsZero() {
		return
	}
	run.apiErrors.stallResentAt = time.Time{}
	run.recordAPIErrorResend(nil)
}

// recordAPIErrorResend writes resend to the run's record, so a later wait over the same stall keeps its bound.
// A failed write is logged at Warn and leaves the record as it was.
func (run *Run) recordAPIErrorResend(resend *APIErrorResend) {
	if _, err := run.updateRelaunchRecord(func(rs *RunState) { rs.APIErrorResend = resend }); err != nil {
		logger.Warn("shuttle: persist the API-error re-send failed", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
	}
}

// turnEndsBetween counts the turn ends, API-error ones included, in the events-file bytes from start up to end.
// An unreadable events file counts none.
func (run *Run) turnEndsBetween(parser SessionSignalParser, start, end int64) int {
	if end <= start {
		return 0
	}
	data, _, err := readEventsFrom(run.state.EventsPath, start)
	if err != nil {
		return 0
	}
	data = data[:min(len(data), int(end-start))]
	signals, _ := parser.ParseSessionSignals(data)
	count := 0
	for _, signal := range signals {
		if signal.Kind == SessionSignalAPIErrorTurnEnd || signal.Kind == SessionSignalTurnEnd {
			count++
		}
	}
	return count
}

// refusedResume reports whether signal is a refused resume's.
// The provider then ended the first turn of a resumed session on an API error.
// It holds when rs records that its latest launch copied the session's transcript.
// It also needs signal to be an API-error turn end that is the first past the record's launch offset,
// and no usage limit to have caused it.
// firstTurnEnd and usageLimited are the caller's readings of those two facts.
// A turn end the provider marked AuthFailed is never a tented session's refused resume.
// A fresh session would hold the same login.
func refusedResume(rs RunState, signal SessionSignal, firstTurnEnd, usageLimited bool) bool {
	return rs.TranscriptCopied && signal.Kind == SessionSignalAPIErrorTurnEnd && !(signal.AuthFailed && rs.Tented) && firstTurnEnd && !usageLimited
}

// signalEndOffsets returns the events-file offset just past the line of each of signals, in order.
// data is the slice of the file that begins at startOffset, and signals were parsed from it.
// A signal whose line is not found in data resolves to the end of data.
func signalEndOffsets(data []byte, startOffset int64, signals []SessionSignal) []int64 {
	ends := make([]int64, len(signals))
	searchFrom := 0
	for i, signal := range signals {
		ends[i] = startOffset + int64(len(data))
		at := bytes.Index(data[searchFrom:], signal.Raw)
		if at < 0 || len(signal.Raw) == 0 {
			continue
		}
		end := searchFrom + at + len(signal.Raw)
		if newline := bytes.IndexByte(data[end:], '\n'); newline >= 0 {
			end += newline + 1
		}
		searchFrom = end
		ends[i] = startOffset + int64(end)
	}
	return ends
}

// endOnAPIError finalizes the run with outcome and, for OutcomeAPIError, logs warning at Warn and names the pending error on the Result, or apiErrorUnknownText when the turn end carried none.
// An OutcomeAPIError end also removes the run's own-window strand, since its pane is still live and no caller is guaranteed to stop it.
func (run *Run) endOnAPIError(outcome Outcome, warning string) (Result, bool, error) {
	text := cmp.Or(run.apiErrors.text, apiErrorUnknownText)
	if outcome == OutcomeAPIError {
		logger.Warn(warning, "strandGUID", run.state.StrandGUID, "apiErrors", run.apiErrors.errors, "error", text)
	}
	result, err := run.finalize(outcome)
	if result.Outcome == OutcomeAPIError {
		result.APIError = text
		// A rejected model is no stall, since no re-run changes the model.
		if !run.apiErrors.rejected {
			result.DeathCause = SessionCauseAPIError
		}
		run.removeEndedOwnWindowStrand()
	}
	return result, true, err
}
