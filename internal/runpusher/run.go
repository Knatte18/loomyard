// run.go is the pusher's body: it takes the worktree's pusher lock and pushes until the worktree is level with origin.
// It pushes at the hub's milestones, or once owed work reaches its max age, at most once per interval in force.
// It keeps that timing, and why a push stays owed, in the push ledger.

package runpusher

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

const (
	// defaultInterval is the time between two pushes when the timing names none.
	defaultInterval = time.Minute
	// defaultCeiling is the longest wait before a retry when the timing names none.
	defaultCeiling = 5 * time.Minute
	// defaultMaxAge is how long owed work waits for a milestone when the timing names no max age.
	defaultMaxAge = 10 * time.Minute
	// markWakeFloor is the least time from a wait's start to an early wake.
	markWakeFloor = time.Second
	// owedRepeatsLogged is the count of owed attempts in a row failing with one cause from which each is logged.
	owedRepeatsLogged = 3
)

// RoundWindow is how long a pusher that opens a repository's push round waits for the round's other pushes to queue.
// Every owed pusher of the hub wakes at the same milestone, but each runs its reads and its pre-push check first,
// so their pushes arrive spread over a few seconds.
const RoundWindow = 5 * time.Second

// The reasons a pusher or its start gives for leaving an owed push unpushed.
const (
	reasonLockHeld        = "another pusher holds the target's lock and pushes it"
	reasonGone            = "its worktree is gone"
	reasonRefused         = "a refused push of its branch stands until its way forward runs"
	reasonHandedOver      = "a hand-over mark names its run, so another machine pushes it"
	reasonPaused          = "a Bolt hold of its run holds the push until its hand-over pushes the run's tips or the hold lifts"
	reasonParentRefused   = "its parent push is refused while another machine owns the parent or a carried run"
	reasonHolderNotEnded  = "the pusher holding the target's lock stopped attempting and could not be ended"
	reasonHolderInProcess = "the pusher holding the target's lock stopped attempting inside the dobby, " +
		"which hosts its pushers; a restart of the dobby frees the lock"
	// checkStopPrefix opens the reason of a stop of the pre-push check, followed by the check's own reason.
	checkStopPrefix = "its pre-push check stopped it: "
)

// owedStreak counts the owed attempts in a row that failed with one cause, so a retry stuck on it shows in the log.
type owedStreak struct {
	cause string
	count int
}

// note counts the result of one attempt, a landed push or an owed failure.
// It logs pushErr at Warn once owedRepeatsLogged attempts in a row failed with its cause.
func (s *owedStreak) note(key pushledger.Key, pushErr error) {
	if pushErr == nil {
		*s = owedStreak{}
		return
	}
	if cause := pushErr.Error(); cause != s.cause {
		*s = owedStreak{cause: cause}
	}
	s.count++
	if s.count >= owedRepeatsLogged {
		logger.Warn("runpusher: an owed push keeps failing with one cause", "target", key, "attempts", s.count, "error", pushErr)
	}
}

// ErrRescueOwed is wrapped by a guard error that leaves the attempt owed rather than stopping the pusher.
// The guard pushed the pair's tips to rescue branches, or failed to, so the next attempt pushes them again.
var ErrRescueOwed = errors.New("runpusher: origin cannot take the run's branch, so its tip goes to a rescue branch")

// isOwed reports whether pushErr leaves the attempt owed, so the pusher retries it on its interval.
func isOwed(deps Deps, pushErr error) bool {
	return errors.Is(pushErr, ErrRescueOwed) || deps.Owed(pushErr)
}

// errPauseHolds ends an attempt before its push, since a pause holds the push.
var errPauseHolds = errors.New("runpusher: a pause holds the push")

// errBinaryReplaced ends a wait of a pusher whose lym binary was replaced on disk, so the next start runs the new build.
var errBinaryReplaced = errors.New("runpusher: the lym binary was replaced")

// stopError wraps the failure of a read or the guard that ends the pusher, so no retry treats it as an owed push.
type stopError struct {
	cause error
	// check marks a stop of the guard, the pre-push check.
	check bool
}

// Error returns the wrapped failure's message.
func (e *stopError) Error() string { return e.cause.Error() }

// Unwrap returns the wrapped failure.
func (e *stopError) Unwrap() error { return e.cause }

// decline is why a pass left an owed push unpushed.
type decline struct {
	reason string
	// checkStop marks the pre-push check's stop, which holds the pusher while a pause of its run stands.
	checkStop bool
}

// Deps holds the seams Run drives, so a test drives its pass with fakes.
type Deps struct {
	// Lock tries the pusher lock without waiting.
	// It reports acquired false when another pusher holds it, and release frees a lock it took.
	Lock func() (release func(), acquired bool, err error)
	// EndHolder ends the pusher holding the lock, once Lock found the lock held and that pusher reads as stalled.
	// It reports ended false when it found nothing it can end, and when a cancelled hosted holder keeps the lock.
	// stacks names the file that keeps the holder's goroutine stacks from before its end, empty when none were captured.
	// Nil leaves every holder to its push.
	EndHolder func(now time.Time) (ended bool, stacks string, err error)
	// Holder reads what the pusher holding the lock recorded about itself.
	// Nil reads a holder that recorded nothing.
	Holder func() (HolderState, error)
	// NoteMarkWait records when this pusher last woke in its wait on the push-now mark, and zero once it leaves that wait.
	// Nil records nothing.
	NoteMarkWait func(at time.Time)
	// Ahead reports whether the worktree holds commits origin lacks.
	Ahead func() (bool, error)
	// Conditions returns why the start conditions but the lock no longer hold, empty while they hold.
	Conditions func() (reason string, err error)
	// PauseHolds reports whether a pause holds the push, and is nil for the prime and the landing target.
	PauseHolds func() (bool, error)
	// Guard runs before each push and stops the pusher with an error, and is nil for the prime.
	// An error wrapping ErrRescueOwed instead leaves the attempt owed, pushing nothing.
	Guard func() error
	// Push pushes the worktree once.
	Push func() error
	// WorktreeGone reports whether the worktree no longer stands, holding no `.git` entry.
	WorktreeGone func() (bool, error)
	// Owed reports whether a failed push is owed, so the pusher retries it.
	Owed func(err error) bool
	// NetworkFailure reports whether a failed push never reached origin, so the machine's wait on its host paces the retry.
	// Nil reads no failure as one.
	NetworkFailure func(err error) bool
	// Timing is the push interval, its ceiling and the max age; a zero value reads as one, five and ten minutes.
	Timing fabricengine.PushTiming
	// HubPath is the hub whose push ledger holds the target's entry.
	HubPath string
	// Key names the target's entry in the ledger.
	Key pushledger.Key
	// Now reads the clock the intervals are measured on.
	Now func() time.Time
	// Wait waits d and returns early with nil when wake delivers, the entry asks for a push now or the hub marks a milestone.
	// It returns ctx's error once ctx ends.
	Wait func(ctx context.Context, d time.Duration, wake <-chan struct{}) error
	// Replaced reports whether the lym binary this process started from was replaced on disk.
	// Nil reads it as never replaced.
	Replaced func() bool
	// Parent holds the seams of the parent step, filled for a target runs land on.
	Parent ParentDeps
}

// NewDeps fills every seam of t that reads the worktree, the hub or the clock, pushing on timing.
// Its binary read watches the lym binary this process started from.
// A pair's push is held by a Bolt hold of its run alone, never by a pause of the hub or of the run.
// The board's is held by the pause gate's coverage, and the prime's and the landing target's by none.
// The landing target and a beam pair also get their parent seams.
// Their fetches, refreshes and done writes go through the network gate network carries, and end with network.
// The caller fills Push and Guard, and for a parent target its PushTip, HandOver and, for a beam, Refresh.
func NewDeps(network context.Context, t Target, timing fabricengine.PushTiming) Deps {
	hubPath := t.Location.HubPath
	key := ledgerKey(t)
	deps := Deps{
		Lock:         func() (func(), bool, error) { return lockAsHolder(t) },
		EndHolder:    func(now time.Time) (bool, string, error) { return endHolder(t, now) },
		Holder:       func() (HolderState, error) { return readHolderState(t) },
		NoteMarkWait: func(at time.Time) { recordMarkWait(t, at) },
		Ahead:        func() (bool, error) { return targetAhead(t) },
		Conditions: func() (string, error) {
			stands, err := TargetRefused(t)
			if err != nil {
				return "", err
			}
			if stands {
				return reasonRefused, nil
			}
			if !t.Pair {
				return "", nil
			}
			marked, err := handedOver(t)
			if err != nil || !marked {
				return "", err
			}
			return reasonHandedOver, nil
		},
		WorktreeGone:   func() (bool, error) { return worktreeGone(t.Location.WorktreePath()) },
		Owed:           func(err error) bool { return errors.Is(err, errParentOwed) || fabricengine.IsPushOwed(err) },
		NetworkFailure: fabricengine.IsPushNetworkFailure,
		Timing:         timing,
		HubPath:        hubPath,
		Key:            key,
		Now:            time.Now,
		Wait:           waitForWake(hubPath, key),
		Replaced:       selfexec.New().Replaced,
	}
	switch {
	case t.Pair:
		deps.PauseHolds = func() (bool, error) {
			pause, err := readPause(t)
			return pause.holds, err
		}
	case t.Kind == KindBoard:
		deps.PauseHolds = func() (bool, error) { return pauserecord.GateCovered(), nil }
	}
	if t.Kind == KindLanding || beamPair(t) {
		deps.Parent = parentSeams(network, t)
	}
	return deps
}

// waitForWake returns a wait that ends after d.
// It ends early once the entry of key carries the push-now mark or the hub marks a milestone.
// An early wake never comes within a second of the wait's start.
// A ledger directory that cannot be watched leaves the wait on its timer.
func waitForWake(hubPath string, key pushledger.Key) func(context.Context, time.Duration, <-chan struct{}) error {
	return func(ctx context.Context, d time.Duration, wake <-chan struct{}) error {
		started := time.Now()
		timer := time.NewTimer(d)
		defer timer.Stop()

		entryPath := pushledger.EntryPath(hubPath, key)
		milestoneName := filepath.Base(pushledger.MilestonePath(hubPath))
		var changes <-chan fswatch.Event
		watcher, err := fswatch.Watch(filepath.Dir(entryPath), filepath.Base(entryPath), milestoneName)
		if err != nil {
			logger.Warn("runpusher: could not watch the push ledger, waiting on the timer only", "target", key, "error", err)
		} else {
			defer watcher.Close()
			changes = watcher.Events()
		}
		marked := func() bool {
			entry, _, err := pushledger.Read(hubPath, key)
			if err != nil {
				logger.Debug("runpusher: push ledger entry not read during a wait", "target", key, "error", err)
			}
			return entry.PushNow
		}

		// The first read covers a mark written before the watch opened.
		for woken := marked(); !woken; {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			case <-wake:
				woken = true
			case event, open := <-changes:
				if !open {
					changes = nil
					continue
				}
				woken = event.Name == milestoneName || marked()
			}
		}

		floor := time.NewTimer(markWakeFloor - time.Since(started))
		defer floor.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-floor.C:
			return nil
		}
	}
}

// Run is the pusher of t: it pushes the worktree's commits to origin in order, and returns once it is level or must stop.
// It takes the pusher lock and returns at once when another pusher holds it.
// The exception is a stalled holder, which Run ends to take the lock over.
// A holder is stalled once it has had the lock, and its owed attempt has been due, for over an hour.
// A holder it cannot end keeps the lock, and Run writes that into the owed entry.
// Once ctx ends, Run returns ctx's error, and an attempt it cut short is written nowhere as a failure.
// It reads the lym binary it started from at each pass and at the end of each wait.
// Once two reads in a row find that binary replaced on disk, it returns.
// It then pushes nothing more and writes no reason, and the next start runs the new build.
// It pushes at most once per interval in force, measured from the last attempt the ledger holds.
// A records target's attempt waits for a milestone of the hub, or for its work to reach the max age.
// A target's entry that asks for a push now skips that wait.
// Each push attempt reads the pause first, then runs the guard, reads the pause again and pushes.
// A pause holding the push ends the pusher with nothing pushed.
// A guard stop returns its error, pushing nothing.
// A guard error wrapping ErrRescueOwed pushes nothing and is an owed attempt.
// A failure deps.Owed does not read as owed returns, a refused push and a hand-over among them.
// An owed push is retried quietly after an interval that doubles up to the ceiling.
// A network failure is retried after the base interval.
// Once a few attempts in a row fail with one cause, each further such attempt is logged at Warn with it.
// Once level it releases the lock and reads again.
// A commit made while it exits is pushed by it or by that commit's pusher.
// It returns declined, why it left a push unpushed, empty when it pushed until level or a failure ended it.
// It logs that reason, and writes it, or the failure that ended it, into an owed target's entry.
func Run(ctx context.Context, t Target, deps Deps) (declined string, err error) {
	release, acquired, err := lockForRun(ctx, t, deps)
	if err != nil {
		return "", err
	}
	if !acquired {
		return leaveToLockHolder(deps), nil
	}
	// held is the lock's release while the pass runs, so a panic unwinding past it still frees the lock.
	var held func()
	defer func() {
		if held != nil {
			held()
		}
	}()
	for {
		held = release
		stopped, why, err := pushUntilLevel(ctx, t, deps)
		held = nil
		release()
		if stopped || err != nil {
			noteDeclined(ctx, deps, why, err)
			return why.reason, err
		}
		more, reason, err := workRemains(deps)
		if reason != "" {
			noteDeclined(ctx, deps, decline{reason: reason}, nil)
			return reason, nil
		}
		if err != nil || !more {
			return "", err
		}
		release, acquired, err = lockForRun(ctx, t, deps)
		if err != nil {
			return "", err
		}
		if !acquired {
			return leaveToLockHolder(deps), nil
		}
	}
}

// leaveToLockHolder logs that another pusher holds the lock, and returns that as why this one leaves the push.
func leaveToLockHolder(deps Deps) string {
	logger.Info("runpusher: the pusher exits, leaving the push to the pusher holding the lock", "target", deps.Key)
	return reasonLockHeld
}

// noteDeclined logs why the pusher stopped with the push unpushed and writes it into the target's owed entry.
// With no reason it writes the failure that ended the pusher as the entry's last failure, since the next start retries.
// A cancelled context writes nothing.
// A failed write is logged, since the pusher is already ending.
func noteDeclined(ctx context.Context, deps Deps, why decline, err error) {
	var writeErr error
	switch {
	case why.reason != "":
		logger.Info("runpusher: the pusher leaves an owed push unpushed", "target", deps.Key, "reason", why.reason)
		_, writeErr = recordDeclined(deps.HubPath, deps.Key, why)
	case err != nil && ctx.Err() == nil:
		logger.Info("runpusher: the pusher stopped on a failure", "target", deps.Key, "error", err)
		writeErr = recordFailure(deps.HubPath, deps.Key, err)
	}
	if writeErr != nil {
		logger.Warn("runpusher: why the pusher stopped is not written to the push ledger", "target", deps.Key, "error", writeErr)
	}
}

// recordFailure writes failure as the last failure of the target's entry.
// It drops an older reason the entry records, bar a stop of the pre-push check, since the failure is what holds now.
// It writes nothing to an entry that is absent or owes no push.
func recordFailure(hubPath string, key pushledger.Key, failure error) error {
	entry, found, err := pushledger.Read(hubPath, key)
	if err != nil || !found || !entry.Owed() {
		return err
	}
	return pushledger.Update(hubPath, key, func(entry pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		if found && entry.Owed() {
			entry.LastFailure = failure.Error()
			if !entry.CheckStop {
				entry.Declined = ""
			}
		}
		return entry, found, nil
	})
}

// recordDeclined writes why into the target's entry as why no pusher pushes it, and reports whether it changed the entry.
// It writes nothing to an entry that is absent or owes no push.
// A stop of the pre-push check the entry records is kept over a reason that is none.
func recordDeclined(hubPath string, key pushledger.Key, why decline) (changed bool, err error) {
	writes := func(entry pushledger.Entry, found bool) bool {
		return found && entry.Owed() && (why.checkStop || !entry.CheckStop) &&
			(entry.Declined != why.reason || entry.CheckStop != why.checkStop)
	}
	// This read only spares the ledger lock; the answer that counts is the one under it.
	entry, found, err := pushledger.Read(hubPath, key)
	if err != nil || !writes(entry, found) {
		return false, err
	}
	err = pushledger.Update(hubPath, key, func(entry pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		if !writes(entry, found) {
			return entry, found, nil
		}
		entry.Declined = why.reason
		entry.CheckStop = why.checkStop
		changed = true
		return entry, true, nil
	})
	return changed, err
}

// pushUntilLevel pushes while the worktree is ahead and the conditions hold.
// It reports stopped when a condition, the pause or the guard ended the pass, with why when it left a push owed,
// and the failure of a push or a read as err.
func pushUntilLevel(ctx context.Context, t Target, deps Deps) (stopped bool, why decline, err error) {
	onMark := false
	var streak owedStreak
	for {
		if err := ctx.Err(); err != nil {
			return true, decline{}, err
		}
		if binaryReplaced(deps) != nil {
			return true, decline{}, nil
		}
		reason, err := whyNotPush(deps)
		if err != nil || reason != "" {
			return reason != "", decline{reason: reason}, err
		}
		ahead, err := deps.Ahead()
		if err != nil {
			return false, decline{}, err
		}
		if !ahead {
			return false, decline{}, settleLevelEntry(t, deps)
		}
		if err := markOwed(t, deps); err != nil {
			return false, decline{}, err
		}
		if onMark {
			reason, err := awaitMark(ctx, deps)
			if errors.Is(err, errBinaryReplaced) {
				return true, decline{}, nil
			}
			if err != nil || reason != "" {
				return true, decline{reason: reason}, err
			}
		}
		attemptedAt, err := awaitDue(ctx, t, deps)
		if errors.Is(err, errBinaryReplaced) {
			return true, decline{}, nil
		}
		if err != nil {
			return true, decline{}, err
		}
		before, _, err := pushledger.Read(deps.HubPath, deps.Key)
		if err != nil {
			return false, decline{}, err
		}

		pushErr := attemptPush(ctx, t, deps)
		if ended := ctx.Err(); pushErr != nil && ended != nil {
			return true, decline{}, ended
		}
		var stop *stopError
		switch {
		case errors.Is(pushErr, errPauseHolds):
			return true, decline{reason: reasonPaused}, nil
		case errors.Is(pushErr, errParentRefused):
			return true, decline{reason: reasonParentRefused}, nil
		case errors.As(pushErr, &stop) && stop.check:
			return true, decline{reason: checkStopPrefix + stop.cause.Error(), checkStop: true}, stop.cause
		case errors.As(pushErr, &stop):
			return true, decline{}, stop.cause
		}
		if err := recordAttempt(t, deps, pushErr, attemptedAt); err != nil {
			return false, decline{}, err
		}
		if pushErr != nil && !isOwed(deps, pushErr) {
			return true, decline{}, pushErr
		}
		streak.note(deps.Key, pushErr)

		onMark = false
		if pushErr == nil && deps.Key == pushledger.LandingKey {
			after, _, err := pushledger.Read(deps.HubPath, deps.Key)
			if err != nil {
				return false, decline{}, err
			}
			onMark = len(after.Landings) > 0 && slices.Equal(before.Landings, after.Landings)
		}
	}
}

// markOwed writes the target's entry as owed from now at the base interval, unless it already reads so.
// It clears the reason a pusher left the push unpushed, since this pusher now serves it.
// A stop of the pre-push check stays until an attempt passes the check.
func markOwed(t Target, deps Deps) error {
	entry, found, err := pushledger.Read(deps.HubPath, deps.Key)
	if err != nil {
		return err
	}
	if found && !entry.FirstOwed.IsZero() && (entry.Declined == "" || entry.CheckStop) {
		return nil
	}
	return updateEntry(t, deps, func(entry *pushledger.Entry) {
		if entry.FirstOwed.IsZero() {
			entry.FirstOwed = deps.Now()
			entry.IntervalS = int(baseInterval(deps) / time.Second)
		}
		if !entry.CheckStop {
			entry.Declined = ""
		}
	})
}

// clearCheckStop removes the stop of the pre-push check the target's entry records.
func clearCheckStop(t Target, deps Deps) error {
	entry, _, err := pushledger.Read(deps.HubPath, deps.Key)
	if err != nil || !entry.CheckStop {
		return err
	}
	return updateEntry(t, deps, func(entry *pushledger.Entry) {
		entry.Declined = ""
		entry.CheckStop = false
	})
}

// awaitMark waits until the target's entry asks for a push now or holds no landing.
// It returns why it stopped waiting when the start conditions stop holding while it waits.
// A wait that ends with the lym binary replaced returns errBinaryReplaced.
func awaitMark(ctx context.Context, deps Deps) (reason string, err error) {
	note := func(at time.Time) {
		if deps.NoteMarkWait != nil {
			deps.NoteMarkWait(at)
		}
	}
	defer note(time.Time{})
	for {
		entry, _, err := pushledger.Read(deps.HubPath, deps.Key)
		if err != nil {
			return "", err
		}
		if entry.PushNow || len(entry.Landings) == 0 {
			return "", nil
		}
		note(deps.Now())
		gitrepo.ReleaseObjectMemory()
		if err := deps.Wait(ctx, ceilingInterval(deps), nil); err != nil {
			return "", err
		}
		if err := binaryReplaced(deps); err != nil {
			return "", err
		}
		if reason, err := whyNotPush(deps); err != nil || reason != "" {
			return reason, err
		}
	}
}

// awaitDue waits until the target's next attempt falls due, and returns the time it fell due at.
// An entry asking for a push now is cleared of the mark and is due at once.
// Such an attempt of the board, of the landing target or of a target holding a landing marks a milestone.
// A landing is a milestone other machines need at once.
// Otherwise nextDue decides, read again after each wait, since a wake means the entry or the hub's milestone changed.
// An attempt nextDue marks a milestone for marks one at the time it falls due,
// so every records target of the hub owed by then pushes with it.
// The due time comes from the ledger alone, never from when a wait ended,
// so a wait that ends a moment past it still ends the wait.
// A wait that ends with the lym binary replaced returns errBinaryReplaced.
func awaitDue(ctx context.Context, t Target, deps Deps) (time.Time, error) {
	for {
		entry, _, err := pushledger.Read(deps.HubPath, deps.Key)
		if err != nil {
			return time.Time{}, err
		}
		now := deps.Now()
		if entry.PushNow {
			if err := updateEntry(t, deps, func(entry *pushledger.Entry) { entry.PushNow = false }); err != nil {
				return time.Time{}, err
			}
			if deps.Key == pushledger.BoardKey || deps.Key == pushledger.LandingKey || len(entry.Landings) > 0 {
				if err := pushledger.MarkMilestone(deps.HubPath, now); err != nil {
					return time.Time{}, err
				}
			}
			return now, nil
		}
		milestone, err := pushledger.LastMilestone(deps.HubPath)
		if err != nil {
			return time.Time{}, err
		}
		due, marks := nextDue(entry, milestone, now, deps)
		if now.Before(due) {
			gitrepo.ReleaseObjectMemory()
			if err := deps.Wait(ctx, due.Sub(now), nil); err != nil {
				return time.Time{}, err
			}
			if err := binaryReplaced(deps); err != nil {
				return time.Time{}, err
			}
			continue
		}
		if marks {
			if err := pushledger.MarkMilestone(deps.HubPath, now); err != nil {
				return time.Time{}, err
			}
		}
		return now, nil
	}
}

// nextDue returns when the entry's next attempt falls due as read at now, and whether it marks a milestone of the hub.
// An attempt due at once falls due at now itself, never at a later read of the clock, so the caller finds it due.
// No attempt falls due before the last one plus the interval in force, and a retry of a failed attempt falls due then.
// So does an attempt of the board or the landing target, which other machines need at once, and it marks a milestone.
// A records target's attempt falls due at a milestone marked since it became owed and since its last attempt.
// With none, it falls due once its work reaches the max age, counted from when it became owed or from its last attempt,
// and it marks a milestone.
func nextDue(entry pushledger.Entry, milestone, now time.Time, deps Deps) (due time.Time, marks bool) {
	due = now
	if !entry.LastAttempt.IsZero() {
		interval := baseInterval(deps)
		if entry.IntervalS > 0 {
			interval = time.Duration(entry.IntervalS) * time.Second
		}
		due = later(due, entry.LastAttempt.Add(interval))
	}
	switch {
	case entry.LastFailure != "":
		return due, false
	case deps.Key == pushledger.BoardKey || deps.Key == pushledger.LandingKey:
		return due, true
	case !milestone.Before(entry.FirstOwed) && milestone.After(entry.LastAttempt):
		return due, false
	}
	return later(due, later(entry.FirstOwed, entry.LastAttempt).Add(maxAge(deps))), true
}

// later returns the later of a and b.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// recordAttempt writes the time and failure of a push attempt into the target's entry, with the interval its result sets.
// The attempt's time is when it fell due, so the interval counts from then and not from the push's end.
// A landed push returns the interval to the base, clears the failure and forgets the rescue branches,
// so a later divergence opens new ones.
// It also moves the first-owed time up to the attempt's time:
// the push carried every commit made before then, so work still owed after it can be no older.
// A network failure keeps the base interval, since the machine's wait on the host paces the retry.
// Any other owed failure doubles the interval up to the ceiling.
func recordAttempt(t Target, deps Deps, pushErr error, attemptedAt time.Time) error {
	return updateEntry(t, deps, func(entry *pushledger.Entry) {
		entry.LastAttempt = attemptedAt
		entry.LastFailure = ""
		switch {
		case pushErr == nil:
			entry.FirstOwed = attemptedAt
			entry.IntervalS = int(baseInterval(deps) / time.Second)
			entry.Rescues = nil
		case isOwed(deps, pushErr) && deps.NetworkFailure != nil && deps.NetworkFailure(pushErr):
			entry.IntervalS = int(baseInterval(deps) / time.Second)
			entry.LastFailure = pushErr.Error()
		case isOwed(deps, pushErr):
			current := max(time.Duration(entry.IntervalS)*time.Second, baseInterval(deps))
			entry.IntervalS = int(min(current*2, ceilingInterval(deps)) / time.Second)
			entry.LastFailure = pushErr.Error()
		default:
			entry.LastFailure = pushErr.Error()
		}
	})
}

// settleLevelEntry removes the entry of a level target.
// An entry holding landings is kept as it is.
// One holding only held records, dropped landings or owed hand-overs is kept with no timing and no reason,
// so it reads held and not owed.
func settleLevelEntry(t Target, deps Deps) error {
	_, found, err := pushledger.Read(deps.HubPath, deps.Key)
	if err != nil || !found {
		return err
	}
	return pushledger.Update(deps.HubPath, deps.Key, func(entry pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		switch {
		case !found:
			return entry, false, nil
		case len(entry.Landings) > 0:
			return entry, true, nil
		case entry.HeldRecords == "" && len(entry.Dropped) == 0 && len(entry.HandOvers) == 0:
			return entry, false, nil
		}
		nameTarget(&entry, t, deps.Key)
		entry.FirstOwed = time.Time{}
		entry.LastAttempt = time.Time{}
		entry.IntervalS = 0
		entry.Declined = ""
		entry.CheckStop = false
		entry.LastFailure = ""
		entry.Rescues = nil
		entry.TakeoverFailedAt = time.Time{}
		return entry, true, nil
	})
}

// updateEntry writes the target's entry as mutate changes it, creating it when absent.
func updateEntry(t Target, deps Deps, mutate func(*pushledger.Entry)) error {
	return pushledger.Update(deps.HubPath, deps.Key, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		nameTarget(&entry, t, deps.Key)
		mutate(&entry)
		return entry, true, nil
	})
}

// nameTarget sets the worktree and slug of a records target's entry; the board and landing entries name none here.
func nameTarget(entry *pushledger.Entry, t Target, key pushledger.Key) {
	if key == pushledger.BoardKey || key == pushledger.LandingKey {
		return
	}
	entry.Worktree = t.Location.WorktreePath()
	entry.Slug = t.Slug
}

func baseInterval(deps Deps) time.Duration {
	if deps.Timing.Interval > 0 {
		return deps.Timing.Interval
	}
	return defaultInterval
}

func ceilingInterval(deps Deps) time.Duration {
	if deps.Timing.Ceiling > 0 {
		return deps.Timing.Ceiling
	}
	return defaultCeiling
}

func maxAge(deps Deps) time.Duration {
	if deps.Timing.MaxAge > 0 {
		return deps.Timing.MaxAge
	}
	return defaultMaxAge
}

// workRemains reports whether the worktree still has a push to make.
// reason is why the pusher may not make it, and more is false when it is set.
// A gone worktree gives its reason unread, since what it holds ahead cannot be told.
func workRemains(deps Deps) (more bool, reason string, err error) {
	reason, err = whyNotPush(deps)
	if err != nil || reason == reasonGone {
		return false, reason, err
	}
	ahead, err := deps.Ahead()
	if err != nil || !ahead {
		return false, "", err
	}
	return reason == "", reason, nil
}

// binaryReplaced returns errBinaryReplaced, and logs it, once the process's lym binary is replaced on disk.
// It returns nil before that.
func binaryReplaced(deps Deps) error {
	if deps.Replaced == nil || !deps.Replaced() {
		return nil
	}
	logger.Info("runpusher: the lym binary was replaced, so the pusher exits and the next start runs the new build", "target", deps.Key)
	return errBinaryReplaced
}

// whyNotPush returns why the pusher may not push.
// It is empty while the worktree stands and the start conditions but the lock hold.
func whyNotPush(deps Deps) (string, error) {
	gone, err := deps.WorktreeGone()
	if err != nil {
		return "", err
	}
	if gone {
		return reasonGone, nil
	}
	return deps.Conditions()
}

// readPauseHold returns the error that ends an attempt when a pause holds the push or cannot be read.
func readPauseHold(deps Deps) error {
	if deps.PauseHolds == nil {
		return nil
	}
	held, err := deps.PauseHolds()
	if err != nil {
		return &stopError{cause: err}
	}
	if held {
		return errPauseHolds
	}
	return nil
}

// attemptPush makes one push attempt: the pause read, the guard, the parent step when it has work, then the push.
// A failed pause read, a holding pause and a guard stop are returned without pushing.
// The pause is read again after a guard that passed, so a hold placed while it ran holds this attempt's push.
// A guard error wrapping ErrRescueOwed is returned as it is, after the check stop is cleared, since the check passed on.
// A parent target's landings are settled before it returns, pushing nothing.
// A held-back or failed parent step is returned before the push, which would otherwise clear the parent's refusal.
func attemptPush(ctx context.Context, t Target, deps Deps) error {
	if err := readPauseHold(deps); err != nil {
		return err
	}
	if deps.Guard != nil {
		if err := deps.Guard(); errors.Is(err, ErrRescueOwed) {
			if clearErr := clearCheckStop(t, deps); clearErr != nil {
				return &stopError{cause: clearErr}
			}
			settleBesideRescue(ctx, t, deps)
			return err
		} else if err != nil {
			return &stopError{cause: err, check: true}
		}
	}
	if err := clearCheckStop(t, deps); err != nil {
		return &stopError{cause: err}
	}
	if deps.Guard != nil {
		if err := readPauseHold(deps); err != nil {
			return err
		}
	}
	if deps.Parent.PushTip != nil {
		work, err := hasParentWork(deps)
		if err != nil {
			return err
		}
		if work {
			if _, err := settleParent(ctx, t, deps); err != nil {
				return err
			}
		}
	}
	return deps.Push()
}

// settleBesideRescue settles the landings of a parent target whose branch origin cannot take, and pushes nothing.
// Origin may already hold a landing, and the reset past a dropped one may be what ends the divergence.
// A failure is only logged, since the next attempt settles again.
func settleBesideRescue(ctx context.Context, t Target, deps Deps) {
	if deps.Parent.PushTip == nil {
		return
	}
	work, err := hasParentWork(deps)
	if err == nil && work {
		err = SettleRefused(ctx, t, deps)
	}
	if err != nil {
		logger.Warn("runpusher: the landings of a rescued parent target are not settled", "target", deps.Key, "error", err)
	}
}
