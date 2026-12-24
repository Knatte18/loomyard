// watch.go implements the request's sequence, which the prime's dobby carries, and PauseAndConfirm.
// The sequence waits for the trigger, then pauses the hub and confirms the pause through PauseAndConfirm.
// It then hibernates the machine, detects the wake, and lifts or keeps the request's own pause entry.

package hibernateengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

const (
	// pauseGrace is the grace the hub pause gives busy sessions before the Esc.
	pauseGrace = 10 * time.Second
	// confirmInterval is the wait between two confirmation readings.
	confirmInterval = 5 * time.Second
	// confirmRereads counts the re-reads after the first confirmation reading; confirmation gives up after ten minutes.
	confirmRereads = 120
	// confirmForkRereads counts the re-reads while forks alone withhold the confirmation, up to sixty minutes.
	confirmForkRereads = 720
	// wakeWindow is how much awake time after the hibernate call may pass without a wake before the request fails.
	wakeWindow = 5 * time.Minute
	// wakePoll is how often the wake detection reads the clocks.
	wakePoll = time.Second
	// triggerPollBase is the first wait between trigger readings; it doubles while the reading is unchanged.
	triggerPollBase = time.Second
	// triggerPollCeiling is the longest wait between two trigger readings.
	triggerPollCeiling = 30 * time.Second
	// noticeLineBound is the longest notice line queued as it is; a longer one goes to Deps.NoticePath instead.
	noticeLineBound = 1 << 10
	// noticeRetryBase is the first wait before a refused notice is queued again; it doubles to noticeRetryCeiling.
	noticeRetryBase = time.Second
	// noticeRetryCeiling is the longest wait between two attempts to queue a notice.
	noticeRetryCeiling = 30 * time.Second
	// noticeRetryWindow is how long the waits between attempts to queue a notice may add up to before giving up.
	noticeRetryWindow = 10 * time.Minute
)

// keptPauseOutcome is the tail of a notice whose request kept its owned pause entry live after the wake.
const keptPauseOutcome = "it kept its pause, as the request asked, so the hub stays paused; `lym tender resume` lifts it."

// runGoneError reports that the batten status an after trigger waits for no longer exists.
type runGoneError struct{ slug string }

func (e runGoneError) Error() string {
	return fmt.Sprintf("the batten status of %s is gone", e.slug)
}

// carry runs the sequence of r, a request the running process took up, and returns the request as it ended.
// A request taken up in the hibernating or resuming phase ends failed at once.
// Its owned pause entry is lifted only when it resumes on wake, since the wake it waited for can no longer be seen.
// The reason of a request taken up in the resuming phase adds that its wake reconcile may not have run;
// `lym cleanup --apply` runs it.
// After the wake it reconciles the hub with origin.
// A request that resumes on wake then has its own pause entry lifted whatever the reconcile found,
// and a failed write of the request or a refused notice never keeps that entry live.
// A request that does not resume on wake keeps the entry live on every path after the wake, a failure included,
// so the hub stays paused until the operator lifts it.
// A request cancelled meanwhile ends the sequence quietly, with the entry its pause added lifted by identity;
// since the cancel may have read the request before that entry was recorded.
// The sequence sends no key and no text of its own: every interrupt and resume line is tender's.
func carry(deps Deps, r Request) (Request, error) {
	if r.Phase == PhaseHibernating || r.Phase == PhaseResuming {
		reason := fmt.Sprintf("the sequence that carried it ended in phase %s, so its wake could not be seen", r.Phase)
		if r.Phase == PhaseResuming {
			reason += " and its wake reconcile may not have run, which `lym cleanup --apply` runs"
		}
		return failAtWake(deps, r, nil, reason)
	}
	r, ok, err := waitForTrigger(deps, r)
	if err != nil || !ok {
		return r, err
	}
	if r, ok, err = advance(deps, PhasePausing, ""); err != nil || !ok {
		return r, err
	}

	paused, err := PauseAndConfirm(deps, PauseConfirmRequest{
		Requester: r.Requester,
		Added:     func(ref tenderengine.EntryRef) error { return recordOwned(deps, ref) },
		Confirming: func() (bool, error) {
			next, moved, err := advance(deps, PhaseConfirming, "")
			if moved {
				r = next
			}
			return moved, err
		},
		Carried: func() bool { return stillOurs(deps) },
	})
	// kept holds the entry the pause added even when recording it in the request fails, so the sequence can still lift it.
	kept := paused.Owned
	switch paused.Outcome {
	case ConfirmationNone:
		return fail(deps, r, kept, err.Error())
	case ConfirmationLifted:
		return finish(deps, r, PhaseCancelled, "the pause was lifted before the hibernate")
	case ConfirmationStopped:
		return withdrawn(deps, r, kept, err)
	case ConfirmationTimedOut:
		return fail(deps, r, kept, paused.Withheld)
	}

	// The status read comes first so a cancel that lands during it is seen by the advance that follows.
	status, err := deps.TenderStatus()
	if err != nil {
		return fail(deps, r, kept, fmt.Sprintf("read the hub before the hibernate: %v", err))
	}
	if !hubPaused(status) {
		return finish(deps, r, PhaseCancelled, "the pause was lifted before the hibernate")
	}
	if r, ok, err = advance(deps, PhaseHibernating, ""); err != nil || !ok {
		return withdrawn(deps, r, kept, err)
	}
	woke, err := awaitWake(deps)
	if err != nil {
		return fail(deps, r, kept, err.Error())
	}
	if !woke {
		return fail(deps, r, kept, "no wake was seen within five minutes")
	}

	resuming, ok, err := advance(deps, PhaseResuming, "")
	if err != nil {
		return failAtWake(deps, r, kept, err.Error())
	}
	if !ok {
		return withdrawn(deps, r, kept, nil)
	}
	r = resuming
	// The entry kept from the pause stands in for an owned entry the request failed to record,
	// so the reconcile recognises the request's own hub entry.
	target := r
	if target.Owned == nil {
		target.Owned = kept
	}
	detail, err := reconcileAtWake(deps, target)
	if err != nil {
		return failAtWake(deps, r, kept, err.Error())
	}
	outcome := keptOutcome(target)
	var recordErr error
	switch {
	case r.ResumeOnWake:
		lifted, err := liftOwned(deps, target)
		if err != nil {
			return fail(deps, r, kept, err.Error())
		}
		outcome = wakeOutcome(lifted)
	case r.Owned == nil && kept != nil:
		// The kept entry stays live, and recording it lets the finished request name it to a cancel.
		recordErr = recordOwned(deps, *kept)
	}
	r, writeErr := finish(deps, r, PhaseDone, "")
	headline := "[lym hibernate] The machine woke from hibernation; " + outcome
	line := headline
	if detail != "" {
		line += " " + detail
	}
	return r, errors.Join(recordErr, writeErr, sendNotice(deps, line, headline))
}

// withdrawn ends the sequence of a request that is no longer this process's or has gone terminal, as after a cancel;
// it lifts kept, the entry the sequence's pause added, by identity, and returns err.
// A cancel lifts the entry the request records, but it may have read the request before the pause recorded it;
// a lift of an entry already lifted lifts nothing.
func withdrawn(deps Deps, r Request, kept *tenderengine.EntryRef, err error) (Request, error) {
	if kept == nil {
		return r, err
	}
	if _, liftErr := deps.Lift(*kept); liftErr != nil {
		return r, errors.Join(err, fmt.Errorf("hibernate: lift the pause of a withdrawn request: %w", liftErr))
	}
	return r, err
}

// sendNotice queues line for the orch and, while it is refused, queues it again after a doubling wait.
// It retries until the total wait reaches the retry window;
// right after a wake the orch's session may not be listed yet.
// A line longer than the length bound, or one spanning lines, is written whole to Deps.NoticePath;
// headline is queued in its place with the file named, so the notice stays one short line.
// The last refusal is returned.
func sendNotice(deps Deps, line, headline string) error {
	if len(line) > noticeLineBound || strings.Contains(line, "\n") {
		line = headline + " " + writeNoticeFile(deps, line)
	}
	delay, waited := noticeRetryBase, time.Duration(0)
	for {
		err := deps.Notify(line)
		if err == nil || waited >= noticeRetryWindow {
			return err
		}
		logger.Warn("hibernate: the notice was not delivered, retrying", "error", err, "retry_in", delay)
		deps.Sleep(delay)
		waited += delay
		delay = min(delay*2, noticeRetryCeiling)
	}
}

// writeNoticeFile writes line whole to Deps.NoticePath and returns the sentence that names the file.
// A failed write is logged with the line and named in the sentence instead.
func writeNoticeFile(deps Deps, line string) string {
	err := os.MkdirAll(filepath.Dir(deps.NoticePath), 0o755)
	if err == nil {
		err = os.WriteFile(deps.NoticePath, []byte(line+"\n"), 0o644)
	}
	if err != nil {
		logger.Warn("hibernate: the whole notice could not be written", "path", deps.NoticePath, "error", err, "notice", line)
		return fmt.Sprintf("The whole notice could not be written to %s, so it is in the prime dobby's log.", deps.NoticePath)
	}
	return fmt.Sprintf("The whole notice is in %s.", deps.NoticePath)
}

// wakeOutcome says what became of the request's pause entry, as the tail of the wake notice.
func wakeOutcome(lifted *tenderengine.ResumeReport) string {
	switch {
	case lifted == nil:
		return "it owned no pause, so the hub pause that stood before the request still stands."
	case len(lifted.Resumed) == 0:
		return "its pause had already been lifted."
	}
	return "its pause was lifted."
}

// keptOutcome says, for the tail of a wake notice, what became of the pause entry of r when r keeps it past the wake.
func keptOutcome(r Request) string {
	if r.Owned == nil {
		return wakeOutcome(nil)
	}
	return keptPauseOutcome
}

// ours reports whether r is the request the running process carries.
func ours(deps Deps, r Request) bool {
	return r.DaemonPID == deps.SelfPID && r.DaemonStart == deps.SelfStart
}

// stillOurs reports whether the request file still holds a non-terminal request the running process carries.
// A file that cannot be read is taken as still ours, since the process cannot tell otherwise.
func stillOurs(deps Deps) bool {
	r, found, err := readRequest(deps.RequestPath)
	if err != nil {
		logger.Debug("hibernate: the request could not be read, taking it as still carried here", "error", err)
		return true
	}
	return found && ours(deps, r) && !r.Terminal()
}

// recordOwned writes ref as the request's owned entry, whatever the phase.
func recordOwned(deps Deps, ref tenderengine.EntryRef) error {
	return updateRequest(deps.RequestPath, func(cur Request, found bool) (Request, error) {
		if !found {
			return Request{}, errUnchanged
		}
		cur.Owned = &ref
		return cur, nil
	})
}

// advance moves the request to phase with reason under the lock, and tells the phase to Deps.phased once written.
// It reports false, writing nothing, when the request is not carried here or has gone terminal, as after a cancel.
func advance(deps Deps, phase Phase, reason string) (Request, bool, error) {
	var next Request
	moved := false
	err := updateRequest(deps.RequestPath, func(cur Request, found bool) (Request, error) {
		if !found || !ours(deps, cur) || cur.Terminal() {
			return Request{}, errUnchanged
		}
		cur.Phase, cur.Reason = phase, reason
		next, moved = cur, true
		return cur, nil
	})
	if err != nil || !moved {
		return Request{}, false, err
	}
	deps.tellPhase(phase)
	logger.Info("hibernate: phase change", "phase", phase, "reason", reason)
	return next, true, nil
}

// finish writes a terminal phase and its reason under the lock.
// It returns the request as written, or r when nothing was written.
func finish(deps Deps, r Request, phase Phase, reason string) (Request, error) {
	var written Request
	moved := false
	err := updateRequest(deps.RequestPath, func(cur Request, found bool) (Request, error) {
		if !found || !ours(deps, cur) || cur.Terminal() {
			return Request{}, errUnchanged
		}
		cur.Phase, cur.Reason = phase, reason
		written, moved = cur, true
		return cur, nil
	})
	if err != nil {
		return r, err
	}
	if !moved {
		return r, nil
	}
	deps.tellPhase(phase)
	logger.Info("hibernate: request ended", "phase", phase, "reason", reason)
	return written, nil
}

// fail ends the request failed with reason, lifts the entry it owns and queues one notice.
func fail(deps Deps, r Request, kept *tenderengine.EntryRef, reason string) (Request, error) {
	return failRequest(deps, r, kept, reason, true)
}

// failAtWake ends the request failed with reason after the wake;
// it lifts the entry it owns only when r resumes on wake, and queues one notice.
func failAtWake(deps Deps, r Request, kept *tenderengine.EntryRef, reason string) (Request, error) {
	return failRequest(deps, r, kept, reason, r.ResumeOnWake)
}

// failRequest ends the request failed with reason;
// it lifts the entry it owns when lift is set and queues one notice naming what became of that entry.
// When the request records no owned entry the entry kept from the pause stands in for it.
// The lift and the notice run even when the failed write itself fails, and the write's error is returned.
func failRequest(deps Deps, r Request, kept *tenderengine.EntryRef, reason string, lift bool) (Request, error) {
	r, writeErr := finish(deps, r, PhaseFailed, reason)
	target := r.Owned
	if current, found, err := readRequest(deps.RequestPath); err == nil && found && current.Owned != nil {
		target = current.Owned
	}
	if target == nil {
		target = kept
	}
	var liftErr error
	outcome := "it owned no pause to lift."
	switch {
	case target == nil:
	case !lift:
		outcome = keptPauseOutcome
	default:
		if _, liftErr = deps.Lift(*target); liftErr == nil {
			outcome = "its pause was lifted."
		} else {
			outcome = "its pause could not be lifted."
		}
	}
	notifyErr := sendNotice(deps, fmt.Sprintf("[lym hibernate] The hibernate request failed: %s; %s", reason, outcome), "[lym hibernate] The hibernate request failed; "+outcome)
	return r, errors.Join(writeErr, liftErr, notifyErr)
}

// waitForTrigger reads the trigger until it fires and reports true.
// It reports false when the request ended meanwhile:
// failed because the batten status an after trigger waits for is gone, or not carried here, as after a cancel.
// The wait has no deadline, since the operator cancels a request whose run halted.
func waitForTrigger(deps Deps, r Request) (Request, bool, error) {
	delay := triggerPollBase
	lastReason := r.Reason
	for {
		if !stillOurs(deps) {
			return r, false, nil
		}
		fire, reason, err := triggerReading(deps, r)
		var gone runGoneError
		switch {
		case errors.As(err, &gone):
			ended, finishErr := finish(deps, r, PhaseFailed, gone.Error())
			return ended, false, finishErr
		case err != nil:
			logger.Debug("hibernate: the trigger reading failed", "error", err)
			reason = lastReason
		case fire:
			return r, true, nil
		}
		if reason != lastReason {
			next, moved, err := advance(deps, PhaseWaiting, reason)
			if err != nil || !moved {
				return r, false, err
			}
			r, lastReason, delay = next, reason, triggerPollBase
		} else {
			delay = min(delay*2, triggerPollCeiling)
		}
		logger.Debug("hibernate: the trigger has not fired", "reason", reason)
		deps.Sleep(delay)
	}
}

// triggerReading reads the request's trigger once: whether it fires, and otherwise why it still waits.
// An after trigger whose status has gone fails with a runGoneError.
func triggerReading(deps Deps, r Request) (fire bool, reason string, err error) {
	switch r.Trigger {
	case TriggerAfter:
		status, found, err := deps.RunStatus(r.Slug)
		switch {
		case err != nil:
			return false, "", err
		case !found:
			return false, "", runGoneError{slug: r.Slug}
		case battenrecipe.PastLand(status.State, status.Producer):
			return true, "", nil
		case status.State == shedengine.StateRunning:
			return false, fmt.Sprintf("waiting for %s to finish Land, now at %s", r.Slug, status.Producer), nil
		}
		return false, fmt.Sprintf("the batten run of %s halted at %s (%s); run \"lym hibernate cancel\" to withdraw the request", r.Slug, status.Producer, status.State), nil
	case TriggerAfterAll:
		slugs, err := deps.RunSlugs()
		if err != nil {
			return false, "", err
		}
		var inFlight []string
		for _, slug := range slugs {
			status, found, err := deps.RunStatus(slug)
			if err != nil {
				return false, "", err
			}
			if found && status.State == shedengine.StateRunning {
				inFlight = append(inFlight, slug)
			}
		}
		if len(inFlight) == 0 {
			return true, "", nil
		}
		return false, "waiting for the batten runs in flight: " + strings.Join(inFlight, ", "), nil
	}
	return true, "", nil
}

// Confirmation is how one PauseAndConfirm ended.
type Confirmation int

const (
	// ConfirmationNone: the pause failed, so no reading was made.
	ConfirmationNone Confirmation = iota
	// ConfirmationReached: a reading confirmed the pause.
	ConfirmationReached
	// ConfirmationLifted: no live hub entry stands, the operator's resume having lifted the pause.
	ConfirmationLifted
	// ConfirmationStopped: the caller withdrew the wait.
	ConfirmationStopped
	// ConfirmationTimedOut: no reading confirmed the pause within the wait.
	ConfirmationTimedOut
)

// PauseConfirmRequest is what a caller of PauseAndConfirm adds to the hub pause and its confirmation.
type PauseConfirmRequest struct {
	// Caller, when set, is the caller label the added hub entry records in place of tender's default.
	Caller string
	// Requester is the caller's strand; the readings leave its session out when it parses as the orch.
	Requester string
	// Added, when set, is called with the entry the pause added, after it is on disk and before the grace.
	// Its error ends the pause with the entry live.
	Added func(tenderengine.EntryRef) error
	// Confirming, when set, is called once the pause holds and before the first reading.
	// False or an error ends the wait as ConfirmationStopped, with that error.
	Confirming func() (bool, error)
	// Carried, when set, is asked before each reading whether the caller still wants the wait;
	// false ends it as ConfirmationStopped.
	Carried func() bool
}

// HubPause is what one PauseAndConfirm did.
type HubPause struct {
	// Owned is the hub entry the pause added, nil when a live hub entry already stood and covers the caller.
	// It is set on every outcome once the entry is on disk, so the caller can still lift it.
	Owned *tenderengine.EntryRef
	// Outcome is how the pause and the wait for its confirmation ended.
	Outcome Confirmation
	// Withheld is the last reason a reading withheld the confirmation, set when Outcome is ConfirmationTimedOut.
	Withheld string
}

// PauseAndConfirm pauses the hub through tender with a ten second grace.
// It then reads the hub until a reading confirms that the pause holds it quiet.
// It serves every caller that needs the hub quiet on this machine before it acts, such as a hibernate or a hub stop.
// It owns only an entry it added.
// A live hub entry already standing, the operator's or another caller's, adds none.
// It covers the caller and stays as it is.
// PauseAndConfirm lifts no entry on any outcome.
// A pause lifted during its grace ends as ConfirmationLifted with no reading.
// A failed pause ends as ConfirmationNone with its error.
func PauseAndConfirm(deps Deps, req PauseConfirmRequest) (HubPause, error) {
	var result HubPause
	report, err := deps.Pause(tenderengine.PauseRequest{Grace: pauseGrace, Caller: req.Caller, Added: func(entry pauserecord.Entry) error {
		ref := tenderengine.EntryRef{Scope: entry.Scope, Caller: entry.Caller, PausedAt: entry.PausedAt}
		result.Owned = &ref
		if req.Added == nil {
			return nil
		}
		return req.Added(ref)
	}})
	if err != nil {
		return result, err
	}
	if report.ResumedDuringGrace {
		result.Outcome = ConfirmationLifted
		return result, nil
	}
	if req.Confirming != nil {
		confirming, err := req.Confirming()
		if err != nil || !confirming {
			result.Outcome = ConfirmationStopped
			return result, err
		}
	}
	carried := req.Carried
	if carried == nil {
		carried = func() bool { return true }
	}
	result.Outcome, result.Withheld = awaitConfirmation(deps, report, req.Requester, carried)
	return result, nil
}

// awaitConfirmation reads the hub until a reading confirms the pause.
// The first reading comes right after the pause, and each re-read waits confirmInterval.
// The wait gives up after confirmRereads re-reads unless the latest reading withheld only for forks;
// a fork-only reading may re-read up to confirmForkRereads times.
// The first reading also withholds while the pause report lists a strand still busy or a refused one.
// carried is asked before each reading, and false stops the wait.
// A reading error is logged and counts as unconfirmed and as not fork-only;
// the reason is the last withholding one when the wait times out.
func awaitConfirmation(deps Deps, report tenderengine.PauseReport, requester string, carried func() bool) (Confirmation, string) {
	withheld := ""
	forkOnly := false
	for reading := 0; reading <= confirmForkRereads; reading++ {
		if reading > 0 {
			if reading > confirmRereads && !forkOnly {
				break
			}
			deps.Sleep(confirmInterval)
		}
		if !carried() {
			return ConfirmationStopped, ""
		}
		status, err := deps.TenderStatus()
		landLockReason := ""
		if err == nil {
			landLockReason, err = readLandLock(deps)
		}
		if err != nil {
			logger.Debug("hibernate: a confirmation reading failed", "error", err)
			withheld, forkOnly = "a confirmation reading failed: "+err.Error(), false
			continue
		}
		ok, hubEntry, onlyForks, reason := confirmed(status, landLockReason, requester)
		switch {
		case !hubEntry:
			return ConfirmationLifted, ""
		case ok && reading == 0 && len(report.StillBusy) > 0:
			ok, onlyForks, reason = false, false, "the pause left "+strings.Join(report.StillBusy, ", ")+" busy"
		case ok && reading == 0 && len(report.Refused) > 0:
			ok, onlyForks, reason = false, false, "the pause was refused by "+report.Refused[0].Strand
		}
		if ok {
			return ConfirmationReached, ""
		}
		logger.Debug("hibernate: the pause is not confirmed", "reason", reason)
		withheld, forkOnly = reason, onlyForks
	}
	return ConfirmationTimedOut, withheld
}

// readLandLock returns the reason a held land lock withholds the confirmation, empty while the lock is free.
func readLandLock(deps Deps) (string, error) {
	held, action, err := deps.LandLockHeld()
	switch {
	case err != nil || !held:
		return "", err
	case action != "":
		return fmt.Sprintf("the land lock is held by the script run of the action %s", action), nil
	}
	return "the land lock is held", nil
}

// hubPaused reports whether status shows a live hub entry.
func hubPaused(status tenderengine.StatusReport) bool {
	return slices.ContainsFunc(status.Live, func(entry pauserecord.Entry) bool { return entry.Scope == pauserecord.ScopeHub })
}

// confirmed reports whether one reading confirms the pause.
// A live hub entry must stand, and every session must be idle, asking, dead, or busy only on background shells.
// No network operation may be in flight, and the land lock must be free, which an empty landLockReason says.
// A suspend freezes a shell and resumes it on wake, so a shell withholds nothing, while a background fork does.
// A session whose strand is the requester is left out when the requester parses as the orch;
// a hub pause does not interrupt the orch.
// hubEntry is false when no live hub entry stands;
// reason is the first of the reasons that withhold a reading that is not ok.
// forkOnly is true when the reading withholds and every reason is a background fork;
// it is never true when a network operation is in flight, the land lock is held, or any other session is busy.
// The parent locks in status.Holds are not read, since a paused run keeps its parent lock by design.
func confirmed(status tenderengine.StatusReport, landLockReason, requester string) (ok bool, hubEntry bool, forkOnly bool, reason string) {
	if !hubPaused(status) {
		return false, false, false, "no hub pause is live"
	}
	requesterIsOrch := requesterIsOrchStrand(requester)
	var reasons []string
	forkReasons := 0
	for _, session := range status.Sessions {
		if requesterIsOrch && session.Strand == requester {
			continue
		}
		switch {
		case settledSession(session):
		case session.State == string(shuttleengine.SessionBusy) && session.Cause == shuttleengine.SessionCauseBackground && slices.Contains(session.Background, string(shuttleengine.BackgroundFork)):
			forkReasons++
			reasons = append(reasons, fmt.Sprintf("%s has a background fork outstanding", session.Strand))
		default:
			reasons = append(reasons, fmt.Sprintf("%s reads %s", session.Strand, session.State))
		}
	}
	if len(status.NetOps) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d network operation(s) in flight", len(status.NetOps)))
	}
	if landLockReason != "" {
		reasons = append(reasons, landLockReason)
	}
	if len(reasons) == 0 {
		return true, true, false, ""
	}
	return false, true, forkReasons == len(reasons), reasons[0]
}

// settledSession reports whether a session reads as one a suspend leaves unharmed:
// idle, asking, dead, or busy only on background shells.
func settledSession(session tenderengine.SessionStatus) bool {
	switch shuttleengine.SessionStateName(session.State) {
	case shuttleengine.SessionIdleDone, shuttleengine.SessionIdleStalled, shuttleengine.SessionIdleFresh, shuttleengine.SessionAsking, shuttleengine.SessionDead:
		return true
	case shuttleengine.SessionBusy:
		return session.Cause == shuttleengine.SessionCauseBackground && len(session.Background) > 0 &&
			!slices.ContainsFunc(session.Background, func(kind string) bool { return kind != string(shuttleengine.BackgroundShell) })
	}
	return false
}

// requesterIsOrchStrand reports whether requester parses as an agent name whose role is the orch.
func requesterIsOrchStrand(requester string) bool {
	name, err := agentname.Parse(requester)
	return err == nil && agentname.MatchesRole(name.Role, agentname.RoleOrch)
}

// awaitWake observes the clocks right before the hibernate call and then every wakePoll;
// it reports whether a sleep ending after the call is seen within wakeWindow of awake time.
// A Hibernate error is returned.
func awaitWake(deps Deps) (woke bool, err error) {
	var watch pauserecord.SleepWatch
	watch.Observe(deps.Now(), deps.Awake())
	calledAt := deps.Now()
	if err := deps.Hibernate(); err != nil {
		return false, fmt.Errorf("hibernate: the machine could not be hibernated: %w", err)
	}
	logger.Info("hibernate: the hibernate job is queued")
	start := deps.Awake()
	for deps.Awake()-start < wakeWindow {
		deps.Sleep(wakePoll)
		watch.Observe(deps.Now(), deps.Awake())
		for _, sleep := range watch.Sleeps() {
			if sleep.End.After(calledAt) {
				return true, nil
			}
		}
	}
	return false, nil
}
