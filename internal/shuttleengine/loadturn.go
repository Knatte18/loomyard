// loadturn.go runs one skill-load turn of a starting run and holds the prompt through its API errors, up to a cap.
// An API error says nothing about the skills, so such a turn is no skipped skill.
// The load is typed again after a back-off, since a session has no other way of asking whether its API answers.

package shuttleengine

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// loadHoldBackoffCeiling is the longest wait between two load turns of a hold, doubling from apiErrorRetryBackoff.
	loadHoldBackoffCeiling = 5 * time.Minute
	// loadHoldNoticeErrors is the API-error count at which the parent is told of the hold; a passing error sends no notice.
	loadHoldNoticeErrors = 2
	// loadHoldMaxAPIErrors is the API-error turn end count that ends a hold, and the start with it, as an API outage.
	// Its back-offs add up to about half an hour.
	// Past that, an outage is the parent's to judge rather than the hold's to wait out.
	loadHoldMaxAPIErrors = 8
)

// loadAPIErrorCapError ends a start whose load turns the provider's API failed loadHoldMaxAPIErrors times.
type loadAPIErrorCapError struct {
	// errors is the API-error turn ends the hold read, and text is the newest one's error text.
	errors int
	text   string
}

func (e *loadAPIErrorCapError) Error() string {
	return fmt.Sprintf("shuttle: the provider's API failed %d skill-load turns, the cap on one start's hold of %d, so the start ends as an API outage: %s",
		e.errors, loadHoldMaxAPIErrors, cmp.Or(e.text, apiErrorUnknownText))
}

// loadModelRejectedError ends a start whose load turn the provider ended on a model it does not know.
// No further turn changes the model.
type loadModelRejectedError struct {
	// text is the provider's error text.
	text string
}

func (e *loadModelRejectedError) Error() string {
	return "shuttle: the provider rejected the session's model in a skill-load turn: " + e.text
}

// loadDeadlineError ends a start whose load turn was still open, or still to be typed, when the run's deadline passed.
type loadDeadlineError struct {
	// refusal is why the session last refused the load, empty when the turn was open or no send was tried.
	refusal string
}

func (e *loadDeadlineError) Error() string {
	if e.refusal != "" {
		return "shuttle: the session still refused the skill load at the run's deadline: " + e.refusal
	}
	return "shuttle: the skills were still not loaded at the run's deadline"
}

// loadAccountSwitchedError ends a load hold whose load turn a usage limit ended.
// It applies when the engine's switch moved the account.
// The hold counts nothing, and the start repeats its launch under the new account.
type loadAccountSwitchedError struct{}

func (e *loadAccountSwitchedError) Error() string {
	return "shuttle: a usage limit ended a skill-load turn and the worktree's account was switched"
}

// loadRefusedResumeError ends a load hold whose first load turn, in a copied resume, the provider ended on an API error.
// The error is no usage limit, so the resume is refused.
// The hold counts nothing, and the start relaunches the session fresh in the same run.
type loadRefusedResumeError struct{}

func (e *loadRefusedResumeError) Error() string {
	return "shuttle: the provider ended the first skill-load turn of a copied resume on an API error, so the session starts fresh"
}

// loadTurnWatch is the state of one load turn.
type loadTurnWatch struct {
	// refused is true once the first load turn of a copied resume ended on an API error no usage limit caused.
	refused bool
	// switched is true once the engine's account switch took the usage limit that ended the load turn.
	switched bool
	// began is when the turn being awaited began: the call's entry, or the latest turn after an API error.
	began time.Time
	// open is true while a turn start read has no turn end after it.
	open bool
	// turnStart is the newest turn start signal read.
	turnStart SessionSignal
	// errors counts the API-error turn ends read, and since is when the first was read.
	errors int
	since  time.Time
	// pending is true while the newest turn signal read is an API-error turn end, whose load runs again at retypeAt.
	pending  bool
	retypeAt time.Time
	// backoff is the wait the next API error gets.
	backoff time.Duration
	// rejected is true when the pending turn end is marked ModelRejected, and text is the newest error's text.
	rejected bool
	text     string
	// noticed is true once the parent was told of the hold.
	noticed bool
	// refusalNoticed is true once the parent was told that the session refused the load.
	refusalNoticed bool
	// limitWait is true while the pending load waits out a usage limit until retypeAt.
	limitWait bool
	// limitWaited is the length of the usage-limit waits that ended after the hold's first API error.
	// The run's deadline already counts them, so the hold's own length leaves them out.
	limitWaited time.Duration
	// sendingSince is when the first send of the pending load was tried, zero while none was.
	sendingSince time.Time
	// sending is the time spent on sends of the load after the hold's first API error, in spans that ended.
	// The provider held nothing meanwhile, so the hold's own length leaves it out.
	sending time.Duration
	// refusal is why the session last refused the load, empty while it refused none.
	refusal string
}

// heldDeadline returns deadline moved later by the hold that preceded the turn being awaited.
// The hold runs from the first API error to that turn's start, or to the first send tried of a load still pending.
func (w *loadTurnWatch) heldDeadline(deadline time.Time) time.Time {
	if w.errors == 0 {
		return deadline
	}
	return deadline.Add(w.began.Sub(w.since) - w.limitWaited - w.sending)
}

// sendTried records that a send of the pending load is tried at now.
// The first one ends the provider's part of the hold.
func (w *loadTurnWatch) sendTried(now time.Time) {
	if w.sendingSince.IsZero() {
		w.sendingSince, w.began = now, now
	}
}

// sendingOver ends at now the span of the pending load's sends, if one runs.
func (w *loadTurnWatch) sendingOver(now time.Time) {
	if !w.sendingSince.IsZero() && w.errors > 0 {
		w.sending += now.Sub(w.sendingSince)
	}
	w.sendingSince = time.Time{}
}

// usageLimitRead holds the load, uncounted, until until, when the load runs again.
func (w *loadTurnWatch) usageLimitRead(until time.Time) {
	w.open, w.pending, w.limitWait, w.retypeAt = false, true, true, until
	if w.backoff == 0 {
		w.backoff = apiErrorRetryBackoff
	}
}

// apiErrorRead records an API-error turn end read at now and schedules the load's next turn.
func (w *loadTurnWatch) apiErrorRead(text string, rejected bool, now time.Time) {
	w.sendingOver(now)
	if w.errors == 0 {
		w.since, w.backoff = now, apiErrorRetryBackoff
	}
	w.errors++
	w.open, w.pending, w.rejected, w.text = false, true, rejected, text
	w.retypeAt = now.Add(w.backoff)
	w.backoff = min(2*w.backoff, loadHoldBackoffCeiling)
}

// turnStartRead records a turn start read at now, which ends a pending API error.
// The operator, a revive or a typed load line started the turn awaited from now on.
func (w *loadTurnWatch) turnStartRead(signal SessionSignal, now time.Time) {
	w.open, w.pending, w.turnStart = true, false, signal
	w.sendingOver(now)
	if w.errors > 0 {
		w.began = now
	}
}

// loadSkillTurn runs one load turn for skills and returns the first turn end past the run's offset.
// typed says the load message is still to be sent; otherwise the launch line already carried it.
// timeout is measured from the call's entry.
// It ends only a turn no turn start was read for, such as every turn of an engine that reads no turn starts.
// A turn start read with no turn end after it is awaited,
// since a provider retries a failing API inside a turn for minutes before it ends the turn on the error.
// That wait ends at the turn's end, the pane's death, the run's deadline, or the engine's reading of it as interrupted.
// ended is false on a timeout and on an interrupted turn, and died is true when the strand's pane is no longer live.
// A turn that ends on an API error is not returned:
// unless the error ends the hold, the load is held and sent again after a back-off, up to a cap.
// A usage limit the engine's account switch takes is not counted against that cap.
// A load the busy session refuses is sent again after the back-off, until the run's deadline.
// The hold moves the run's deadline later by its length, bar the time spent on sending the load,
// and the run's offset moves past every event read.
func (run *Run) loadSkillTurn(loader SkillLoader, skills []string, timeout time.Duration, typed bool) (turnEnd Event, ended, died bool, err error) {
	reed := run.runner.reed
	guid := run.record().StrandGUID
	if typed {
		if err := run.sendThroughPause(run.newSendContext(), loader.SkillLoadMessage(skills)); err != nil {
			return Event{}, false, false, fmt.Errorf("shuttle: load skills %v: %w", skills, err)
		}
	}
	watch := loadTurnWatch{began: run.clock.Now()}
	defer run.endLoadHold(&watch)
	interval := pollInterval(run.runner.cfg)
	for {
		turnEnd, read := run.readLoadTurn(&watch, skills)
		if watch.switched {
			return Event{}, false, false, &loadAccountSwitchedError{}
		}
		if watch.refused {
			return Event{}, false, false, &loadRefusedResumeError{}
		}
		if read {
			return turnEnd, true, false, nil
		}
		if watch.rejected {
			return Event{}, false, false, &loadModelRejectedError{text: watch.text}
		}
		if watch.pending && watch.errors >= loadHoldMaxAPIErrors {
			return Event{}, false, false, &loadAPIErrorCapError{errors: watch.errors, text: watch.text}
		}
		run.noticeLoadHold(&watch)

		if status, serr := reed.Status(); serr == nil {
			if strand, tracked := strandStatusByGUID(status.Strands, guid); !tracked || !strand.Live {
				return Event{}, false, true, nil
			}
		}
		now := run.clock.Now()
		if watch.limitWait && !watch.pending {
			// A turn start read during the wait: the session took up a turn already.
			run.endLoadLimitWait(&watch)
		}
		if watch.pending {
			if now.Before(watch.retypeAt) {
				sleep := watch.retypeAt.Sub(now)
				if watch.limitWait {
					// A wait may last days, so the pane's liveness is read every poll meanwhile.
					sleep = min(sleep, interval)
				}
				run.clock.Sleep(sleep)
				continue
			}
			if err := run.sendHeldLoad(&watch, loader.SkillLoadMessage(skills)); err != nil {
				return Event{}, false, false, err
			}
			if watch.pending {
				continue
			}
		} else if watch.open {
			if run.loadTurnInterrupted(&watch) {
				return Event{}, false, false, nil
			}
			if !now.Before(watch.heldDeadline(run.deadline)) {
				return Event{}, false, false, &loadDeadlineError{}
			}
		} else if !now.Before(watch.began.Add(timeout)) {
			return Event{}, false, false, nil
		}
		run.clock.Sleep(interval)
	}
}

// sendHeldLoad sends message, the held load, once its back-off or its usage limit's reset has passed.
// A load that went out is no longer pending in watch.
// One the busy session refused stays pending until the next back-off, or the run's deadline when that comes first,
// and the parent is told of the first refusal.
// The error is a *loadDeadlineError once the deadline has passed.
// The deadline counts the time spent here, but no pause and no sleep of the machine.
func (run *Run) sendHeldLoad(watch *loadTurnWatch, message string) error {
	if watch.limitWait {
		run.endLoadLimitWait(watch)
	}
	watch.sendTried(run.clock.Now())
	run.observePause()
	sc := run.newSendContext()
	sc.deadline = watch.heldDeadline(run.deadline)
	if !run.clock.Now().Before(sc.deadline) {
		return &loadDeadlineError{refusal: watch.refusal}
	}
	err := run.sendThroughPause(sc, message)
	run.observePause()
	now := run.clock.Now()
	if err == nil {
		logger.Info("shuttle: held load turn typed again", "strandGUID", run.record().StrandGUID, "apiErrors", watch.errors)
		watch.sendingOver(now)
		watch.pending, watch.began = false, now
		return nil
	}
	watch.refusal = sendRefusalReason(err)
	deadline := watch.heldDeadline(run.deadline)
	busy := errors.Is(err, ErrSessionBusy)
	if busy && !watch.refusalNoticed {
		watch.refusalNoticed = true
		run.noticeSendRefused("the skill load that comes before its prompt", err)
	}
	switch {
	case !now.Before(deadline):
		return &loadDeadlineError{refusal: watch.refusal}
	case !busy:
		return fmt.Errorf("shuttle: send the held skill load %q: %w", message, err)
	}
	logger.Info("shuttle: held load turn not typed, session busy; trying again after the back-off", "strandGUID", run.record().StrandGUID, "error", err)
	watch.retypeAt = earlierTime(now.Add(watch.backoff), deadline)
	return nil
}

// readLoadTurn reads the events past the run's offset into watch.
// It returns the first turn end that is the load turn's own.
// A turn end the transcript marks an API error counts as an API-error turn end.
// Before either kind counts, the engine's switch is asked about the session's newest turn end.
// It is asked only when that turn end reads as a usage limit.
// That holds for an API-error signal with no turn-end event after it in the read, and for an event the transcript marks.
// A switch that moves the worktree sets watch.switched and the read returns nothing more.
// A switch that answers false holds the load until the limit's capped reset, and the turn end counts as nothing.
func (run *Run) readLoadTurn(watch *loadTurnWatch, skills []string) (Event, bool) {
	data, newOffset, err := readEventsFrom(run.record().EventsPath, run.offset)
	if err != nil || len(data) == 0 {
		return Event{}, false
	}
	events, err := run.engine.ParseEvents(data)
	if err != nil {
		return Event{}, false
	}
	run.offset = newOffset
	errorsBefore := watch.errors
	now := run.clock.Now()
	// One ask per read: every turn end of a read is read from the same transcript.
	askedLimit, limitTaken := false, false
	// takenAtLimit reports whether the switch took a turn end the usage limit ended, moving the worktree or waiting.
	takenAtLimit := func(raw []byte) bool {
		if watch.switched {
			return true
		}
		if askedLimit {
			return limitTaken
		}
		limited, action := run.switchAtLoadLimit(raw)
		askedLimit = limited
		switch action {
		case limitSwitched:
			watch.switched = true
		case limitWaits:
			run.beginUsageLimitWait(Event{Raw: raw}, newOffset)
			watch.sendingOver(now)
			watch.usageLimitRead(run.usageWait.End)
		}
		limitTaken = action != limitUnhandled
		return limitTaken
	}
	parser, parses := run.engine.(SessionSignalParser)
	if parses {
		signals, _ := parser.ParseSessionSignals(data)
		for _, signal := range signals {
			switch signal.Kind {
			case SessionSignalTurnStart:
				watch.turnStartRead(signal, now)
			case SessionSignalTurnEnd:
				run.loadTurnEnds++
				watch.open = false
			case SessionSignalSessionStart:
				watch.open = false
			case SessionSignalAPIErrorTurnEnd:
				run.loadTurnEnds++
				if takenAtLimit(signal.Raw) {
					if watch.switched {
						return Event{}, false
					}
					continue
				}
				if refusedResume(run.record(), signal, run.loadTurnEnds == 1, run.usageLimited(&heldTurnEnd{raw: signal.Raw})) {
					watch.refused = true
					return Event{}, false
				}
				watch.apiErrorRead(signal.ErrorText, signal.ModelRejected, now)
			}
		}
	}
	reader, canRead := run.engine.(ActivityReader)
	var turnEnd Event
	found := false
	for _, event := range events {
		if event.Kind != EventStop && event.Kind != EventWaiting {
			continue
		}
		if !parses {
			run.loadTurnEnds++
		}
		if canRead {
			if activity := reader.TurnEndActivity(event); activity.APIError {
				if activity.UsageLimit.Limited && takenAtLimit(event.Raw) {
					if watch.switched {
						return Event{}, false
					}
					continue
				}
				if refusedResume(run.record(), SessionSignal{Kind: SessionSignalAPIErrorTurnEnd}, run.loadTurnEnds <= 1, activity.UsageLimit.Limited) {
					watch.refused = true
					return Event{}, false
				}
				watch.apiErrorRead(activity.APIErrorText, false, now)
				continue
			}
		}
		turnEnd, found = event, true
		break
	}
	if watch.errors > errorsBefore && !found {
		logger.Warn("shuttle: load turn ended on an API error; the prompt waits until the load runs through", "strandGUID", run.record().StrandGUID, "skills", skills, "apiErrors", watch.errors, "error", watch.text, "retypeAt", watch.retypeAt)
	}
	return turnEnd, found
}

// loadTurnInterrupted reports whether the engine reads the open load turn as interrupted by the operator.
// An interrupted turn has no turn end after it.
// An engine that cannot read an interrupt reads every open turn as running.
func (run *Run) loadTurnInterrupted(watch *loadTurnWatch) bool {
	prober, ok := run.engine.(SessionProber)
	if !ok {
		return false
	}
	_, interrupted := prober.TurnStartInterrupt(watch.turnStart)
	return interrupted
}

// noticeLoadHold tells the parent once that the API keeps failing the load.
// It notifies only an autonomous run on a runner with a notifier.
// Otherwise a start held on a lasting error shows nowhere else.
// A notifier error is only logged.
func (run *Run) noticeLoadHold(watch *loadTurnWatch) {
	notify := run.runner.notifier
	if watch.noticed || watch.errors < loadHoldNoticeErrors || notify == nil || run.spec.Interactive {
		return
	}
	watch.noticed = true
	strandName := run.record().StrandName
	if strandName == "" {
		strandName = run.record().StrandGUID
	}
	line := fmt.Sprintf("agent %s is held at its skill-load turn: the provider's API keeps failing it, so its prompt is not typed yet. The load runs again by itself and the prompt follows once the API answers, so nothing is needed unless the error is one that will not pass. At %d API errors the start ends as an API outage.", strandName, loadHoldMaxAPIErrors)
	if err := notify(line); err != nil {
		logger.Warn("shuttle: load hold notice failed", "strandGUID", run.record().StrandGUID, "error", err)
	}
}

// endLoadLimitWait ends the load's wait at a usage limit and moves the run's deadline later by its length.
// The length also counts as excluded time, so the deadline does not move for this wait again.
func (run *Run) endLoadLimitWait(watch *loadTurnWatch) {
	waited := run.finishUsageLimitWait()
	watch.limitWait = false
	run.deadline = run.deadline.Add(waited)
	run.deadlineExcluded += waited
	if watch.errors > 0 {
		watch.limitWaited += waited
	}
}

// endLoadHold moves the run's deadline later by the length of the hold watch kept,
// so the deadline counts no time spent waiting on the API.
// It still counts the time spent on sending the load.
// A usage-limit wait still running ends here.
func (run *Run) endLoadHold(watch *loadTurnWatch) {
	if watch.limitWait {
		run.endLoadLimitWait(watch)
	}
	if watch.errors == 0 {
		return
	}
	now := run.clock.Now()
	watch.sendingOver(now)
	held := now.Sub(watch.since) - watch.limitWaited - watch.sending
	run.deadline = run.deadline.Add(held)
	logger.Info("shuttle: load turn hold over", "strandGUID", run.record().StrandGUID, "apiErrors", watch.errors, "held", held)
}

// abandonLoad ends a start whose load turn failed with err.
// A rejected model or a hold past its API-error cap ends it OutcomeAPIError with Result.APIError naming the error,
// and a turn still open, or a load still refused, at the run's deadline ends it OutcomeTimeout;
// any of them returns the run instead when every output file exists, as a start past its gates.
// Any other failure ends it OutcomeDied.
func (run *Run) abandonLoad(err error) (Result, error) {
	var rejected *loadModelRejectedError
	var capped *loadAPIErrorCapError
	var expired *loadDeadlineError
	var expiredOutcome Outcome
	switch {
	case errors.As(err, &rejected), errors.As(err, &capped):
		expiredOutcome = OutcomeAPIError
	case errors.As(err, &expired):
		expiredOutcome = OutcomeTimeout
	default:
		return run.abandonStartup(OutcomeDied, err)
	}
	outcome := run.classifyDeadlineExpiry(expiredOutcome)
	if outcome == OutcomeDone {
		return Result{}, nil
	}
	result, startErr := run.abandonStartup(outcome, err)
	if rejected != nil {
		result.APIError = rejected.text
	}
	if capped != nil {
		result.APIError = cmp.Or(capped.text, apiErrorUnknownText)
	}
	return result, startErr
}
