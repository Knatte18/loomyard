// run_test.go drives the pusher's body over fake seams, a real push ledger, a fake clock and a context the test controls.

package runpusher_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var (
	errOwed       = errors.New("push owed")
	errRefused    = errors.New("push refused")
	errHandedOver = errors.New("run handed over")
	errGuardStop  = errors.New("guard stop")
	errReadFailed = errors.New("read failed")
	// errNetwork is an owed push that never reached origin.
	errNetwork = fmt.Errorf("%w: connection reset", errOwed)
)

// fakeStart is the time the fake clock starts at.
var fakeStart = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

// recordsKey is the ledger key of the fake target.
const recordsKey = pushledger.Key("wt-records")

// conditionFails is the reason the fake conditions give when they stop holding.
const conditionFails = "a condition fails"

// pauseHoldsReason is the reason a pusher gives when a pause holds its push.
const pauseHoldsReason = "a Bolt hold of its run holds the push until its hand-over pushes the run's tips or the hold lifts"

// runFake answers each seam from a queue, and records what Run did.
// A queue that runs out answers its default: false for the reads of work, true for the conditions and a free lock.
type runFake struct {
	ahead       []bool
	conditions  []bool
	gone        []bool
	paused      []bool
	replaced    []bool
	lockResults []bool
	pushErrs    []error
	aheadErr    error
	condErr     error
	lockErr     error
	guardErr    error
	// parent holds the parent seams of a target runs land on, zero for any other.
	parent runpusher.ParentDeps
	// doneRuns records each run the done write marked.
	doneRuns []string
	// tipPushes records each tip the parent step pushed.
	tipPushes []string
	// refusals records each reason the parent step recorded for a held-back push.
	refusals []string
	// key is the ledger key of the target, the records key when empty.
	key pushledger.Key
	// onWait runs at every wait before the clock advances, and lets a row cancel the context or mark the entry.
	onWait func()
	// waitOvershoot is how far past its duration each wait ends, as a real timer's does.
	waitOvershoot time.Duration
	// wokenEarly ends the current wait a second in, as a wake does; a row's onWait sets it.
	wokenEarly bool
	// pushTakes is how long each push advances the clock.
	pushTakes time.Duration
	// tick is how far the clock moves at each read, as a real clock moves between two reads.
	tick time.Duration

	hub        string
	now        time.Time
	pushes     int
	guardCalls int
	locksTaken int
	locksFreed int
	// holdersEnded counts the lock holders the pusher ended to take the lock over.
	holdersEnded int
	waits        []time.Duration
	// holder is what the lock's holder recorded about itself.
	holder runpusher.HolderState
	// holderKept has EndHolder find no process to end.
	holderKept bool
	// markWaits records each note of the pusher's wait on the push-now mark.
	markWaits []time.Time
}

// pop returns the head of queue and shortens it, or fallback when it is empty.
func pop(queue *[]bool, fallback bool) bool {
	if len(*queue) == 0 {
		return fallback
	}
	head := (*queue)[0]
	*queue = (*queue)[1:]
	return head
}

// seed writes entry as the target's ledger entry.
func (f *runFake) seed(t *testing.T, entry pushledger.Entry) {
	t.Helper()

	err := pushledger.Update(f.hub, f.targetKey(), func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return entry, true, nil
	})
	if err != nil {
		t.Fatalf("seed the ledger entry: %v", err)
	}
}

func (f *runFake) targetKey() pushledger.Key {
	if f.key == "" {
		return recordsKey
	}
	return f.key
}

// deps builds the seams over the fake, with the pair's pause and guard seams only when pair is set.
// The timing stays zero, so the pusher runs on its defaults.
func (f *runFake) deps(pair bool) runpusher.Deps {
	deps := runpusher.Deps{
		Lock: func() (func(), bool, error) {
			if f.lockErr != nil {
				return nil, false, f.lockErr
			}
			if !pop(&f.lockResults, true) {
				return nil, false, nil
			}
			f.locksTaken++
			return func() { f.locksFreed++ }, true, nil
		},
		EndHolder: func(time.Time) (bool, string, error) {
			f.holdersEnded++
			return !f.holderKept, "", nil
		},
		Holder:       func() (runpusher.HolderState, error) { return f.holder, nil },
		NoteMarkWait: func(at time.Time) { f.markWaits = append(f.markWaits, at) },
		Ahead:        func() (bool, error) { return pop(&f.ahead, false), f.aheadErr },
		Conditions: func() (string, error) {
			if !pop(&f.conditions, true) {
				return conditionFails, f.condErr
			}
			return "", f.condErr
		},
		WorktreeGone: func() (bool, error) { return pop(&f.gone, false), nil },
		Replaced:     func() bool { return pop(&f.replaced, false) },
		Push: func() error {
			f.pushes++
			f.now = f.now.Add(f.pushTakes)
			if len(f.pushErrs) == 0 {
				return nil
			}
			err := f.pushErrs[0]
			f.pushErrs = f.pushErrs[1:]
			return err
		},
		Parent:         f.parent,
		Owed:           func(err error) bool { return errors.Is(err, errOwed) },
		NetworkFailure: func(err error) bool { return errors.Is(err, errNetwork) },
		HubPath:        f.hub,
		Key:            f.targetKey(),
		Now: func() time.Time {
			f.now = f.now.Add(f.tick)
			return f.now
		},
		Wait: func(ctx context.Context, d time.Duration, _ <-chan struct{}) error {
			f.waits = append(f.waits, d)
			if f.onWait != nil {
				f.onWait()
			}
			if f.wokenEarly {
				f.wokenEarly = false
				f.now = f.now.Add(time.Second)
				return ctx.Err()
			}
			f.now = f.now.Add(d + f.waitOvershoot)
			return ctx.Err()
		},
	}
	if pair {
		deps.PauseHolds = func() (bool, error) { return pop(&f.paused, false), nil }
		deps.Guard = func() error {
			f.guardCalls++
			return f.guardErr
		}
	}
	return deps
}

// aheadTimes returns a queue answering n reads of work with true.
func aheadTimes(n int) []bool {
	queue := make([]bool, n)
	for i := range queue {
		queue[i] = true
	}
	return queue
}

// TestRun covers the pusher's pass: its lock, its stops, its pushes, the timing of its attempts and the ledger entry.
// Each row starts with a milestone of the hub at the fake clock's start, as a row's end marks one.
func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	seconds := func(values ...int) []time.Duration {
		waits := make([]time.Duration, len(values))
		for i, v := range values {
			waits[i] = time.Duration(v) * time.Second
		}
		return waits
	}
	// holdersEnded checks how many lock holders the pusher ended.
	holdersEnded := func(want int) func(t *testing.T, f *runFake) {
		return func(t *testing.T, f *runFake) {
			t.Helper()
			if f.holdersEnded != want {
				t.Errorf("lock holders ended = %d; want %d", f.holdersEnded, want)
			}
		}
	}
	// entryKeptWith checks the entry is kept as owed with why it is not pushed and its last failure.
	entryKeptWith := func(declined string, checkStop bool, lastFailure string) func(t *testing.T, f *runFake) {
		return func(t *testing.T, f *runFake) {
			t.Helper()
			entry, found, err := pushledger.Read(f.hub, f.targetKey())
			if err != nil || !found || !entry.Owed() || entry.Declined != declined || entry.CheckStop != checkStop || entry.LastFailure != lastFailure {
				t.Errorf("ledger entry = %+v, %v, %v; want it kept as owed, declined %q, check stop %v, last failure %q",
					entry, found, err, declined, checkStop, lastFailure)
			}
		}
	}
	tests := []struct {
		name           string
		pair           bool
		setup          func(t *testing.T, f *runFake, cancel context.CancelFunc)
		wantPushes     int
		wantErr        error
		wantDeclined   string
		wantGuardCalls int
		wantLocks      int
		wantWaits      []time.Duration
		// check reads the ledger after the run, and is nil when the row pins nothing there.
		check func(t *testing.T, f *runFake)
	}{
		{
			name: "LevelAfterOnePushRemovesTheEntry", wantPushes: 1, wantLocks: 1,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.ahead = aheadTimes(1) },
			check: func(t *testing.T, f *runFake) {
				if entry, found, err := pushledger.Read(f.hub, recordsKey); err != nil || found {
					t.Errorf("ledger entry = %+v, %v, %v; want none", entry, found, err)
				}
			},
		},
		{
			name: "ATipMovedDuringThePushWaitsForTheNextMilestoneOrTheMaxAge", wantPushes: 2, wantLocks: 1, wantWaits: seconds(600),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.ahead = aheadTimes(2) },
		},
		{
			// The board gains commits faster than it pushes, so it stays ahead after every push;
			// the work still owed dates from the landed attempt, not from when the target first fell behind.
			name: "ALandedPushThatLeavesWorkOwedMovesTheFirstOwedTimeToTheAttempt", wantPushes: 1, wantErr: context.Canceled, wantLocks: 1,
			wantWaits: seconds(55),
			setup: func(t *testing.T, f *runFake, cancel context.CancelFunc) {
				f.key = pushledger.BoardKey
				f.ahead = aheadTimes(2)
				f.pushTakes = 5 * time.Second
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-20 * time.Hour), LastAttempt: f.now.Add(-2 * time.Minute), IntervalS: 60})
				f.onWait = cancel
			},
			check: func(t *testing.T, f *runFake) {
				entry, found, err := pushledger.Read(f.hub, pushledger.BoardKey)
				if err != nil || !found || !entry.FirstOwed.Equal(fakeStart) || !entry.LastAttempt.Equal(fakeStart) {
					t.Errorf("ledger entry = %+v, %v, %v; want first owed and last attempt at the attempt, %v", entry, found, err, fakeStart)
				}
			},
		},
		{
			name: "AMilestoneMarkedForAnotherTargetEndsTheWait", wantPushes: 1, wantLocks: 1, wantWaits: seconds(600),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.now = f.now.Add(13 * time.Second)
				other := runpusher.Target{Location: &lymcwd.Location{HubPath: f.hub, WorktreeName: "other"}, Slug: "other", Pair: true}
				f.onWait = func() {
					if err := runpusher.MarkMilestone(other, f.now); err != nil {
						t.Errorf("MarkMilestone() = %v; want nil", err)
					}
					f.wokenEarly = true
				}
			},
		},
		{
			name: "AnAttemptWithNoMilestoneSinceItsWorkBecameOwedWaitsTheMaxAgeAndMarksOne", wantPushes: 1, wantLocks: 1, wantWaits: seconds(600),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.now = f.now.Add(13 * time.Second)
			},
			check: func(t *testing.T, f *runFake) {
				want := fakeStart.Add(613 * time.Second)
				if got, err := pushledger.LastMilestone(f.hub); err != nil || !got.Equal(want) {
					t.Errorf("LastMilestone() = %v, %v; want the max age's mark at %v", got, err, want)
				}
			},
		},
		{
			name: "ANetworkFailureRetriesAtTheBaseInterval", wantPushes: 2, wantLocks: 1, wantWaits: seconds(60),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.pushErrs = []error{errNetwork}
			},
		},
		{
			name: "ACommitWhileExitingWithTheLockFreeAgain", wantPushes: 2, wantLocks: 2,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.ahead = []bool{true, false, true, true} },
		},
		{
			name: "ACommitWhileExitingWithTheLockTakenByAnother", wantPushes: 1, wantLocks: 1,
			wantDeclined: "another pusher holds the target's lock and pushes it",
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = []bool{true, false, true}
				f.lockResults = []bool{true, false}
			},
		},
		{
			name: "ACommitWhileExitingThatAConditionHoldsIsReturned", wantPushes: 1, wantLocks: 1, wantDeclined: conditionFails,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = []bool{true, false, true}
				f.conditions = []bool{true, true, false}
			},
		},
		{
			name: "AConditionFailingOnALevelWorktreeDeclinesNothing", wantPushes: 1, wantLocks: 1,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.conditions = []bool{true, true, false}
			},
		},
		{
			name: "LockHeldAtStart", wantDeclined: "another pusher holds the target's lock and pushes it",
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.lockResults = []bool{false} },
		},
		{
			// The holder kept the lock through a suspend and made no attempt on the board owed for 41 hours.
			name: "AHolderThatStoppedAttemptingIsEndedAndItsTargetPushed", wantPushes: 1, wantLocks: 1, check: holdersEnded(1),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.BoardKey
				f.ahead = aheadTimes(1)
				f.lockResults = []bool{false}
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-41 * time.Hour)})
			},
		},
		{
			name: "AHolderWithinTheGraceKeepsTheLock", wantDeclined: "another pusher holds the target's lock and pushes it", check: holdersEnded(0),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.lockResults = []bool{false}
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-time.Hour), LastAttempt: f.now.Add(-time.Hour), IntervalS: 60})
			},
		},
		{
			name: "AHolderThatJustTookTheLockKeepsIt", wantDeclined: "another pusher holds the target's lock and pushes it", check: holdersEnded(0),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.BoardKey
				f.lockResults = []bool{false}
				f.holder = runpusher.HolderState{Since: f.now.Add(-time.Minute)}
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-41 * time.Hour)})
			},
		},
		{
			name: "AHolderThatCannotBeEndedIsRecordedOnTheEntry", wantDeclined: "another pusher holds the target's lock and pushes it",
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.BoardKey
				f.lockResults = []bool{false, false}
				f.holderKept = true
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-41 * time.Hour)})
			},
			check: func(t *testing.T, f *runFake) {
				want := "the pusher holding the target's lock stopped attempting and could not be ended"
				entry, _, err := pushledger.Read(f.hub, pushledger.BoardKey)
				if err != nil || entry.Declined != want || !entry.TakeoverFailedAt.Equal(fakeStart) {
					t.Errorf("ledger entry = %+v, %v; want declined %q and the takeover failed at %v", entry, err, want, fakeStart)
				}
			},
		},
		{
			name: "ALandingHolderWaitingOnItsMarkKeepsTheLock", wantDeclined: "another pusher holds the target's lock and pushes it", check: holdersEnded(0),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.LandingKey
				f.lockResults = []bool{false}
				f.holder = runpusher.HolderState{MarkWaitAt: f.now.Add(-time.Minute)}
				landing := pushledger.Landing{Run: "task", Tip: "abc", ParentBranch: "trunk", At: f.now.Add(-41 * time.Hour)}
				f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{landing}, FirstOwed: f.now.Add(-41 * time.Hour), LastAttempt: f.now.Add(-41 * time.Hour)})
			},
		},
		{
			name: "ALandingHolderThatStoppedWakingOnItsMarkIsEnded", wantPushes: 1, wantLocks: 1, check: holdersEnded(1),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.LandingKey
				f.ahead = aheadTimes(1)
				f.lockResults = []bool{false}
				f.holder = runpusher.HolderState{MarkWaitAt: f.now.Add(-2 * time.Hour)}
				landing := pushledger.Landing{Run: "task", Tip: "abc", ParentBranch: "trunk", At: f.now.Add(-41 * time.Hour)}
				f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{landing}, FirstOwed: f.now.Add(-41 * time.Hour), LastAttempt: f.now.Add(-41 * time.Hour)})
			},
		},
		{
			name: "WorktreeGone", wantLocks: 1, wantDeclined: "its worktree is gone",
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.gone = []bool{true} },
		},
		{
			name: "ConditionsFail", wantLocks: 1, wantDeclined: conditionFails,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.conditions = []bool{false} },
		},
		{name: "LockTakeFails", setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.lockErr = errReadFailed }, wantErr: errReadFailed},
		{name: "AheadReadFails", setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.aheadErr = errReadFailed }, wantErr: errReadFailed, wantLocks: 1},
		{name: "ConditionsReadFails", setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.condErr = errReadFailed }, wantErr: errReadFailed, wantLocks: 1},
		{
			name: "AHoldingPauseStopsTheRunBeforeTheGuard", pair: true, wantLocks: 1, wantDeclined: pauseHoldsReason,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) { f.ahead = aheadTimes(1); f.paused = []bool{true} },
			check: entryKeptWith(pauseHoldsReason, false, ""),
		},
		{
			name: "AHoldingPauseDuringAnOwedWaitStopsTheNextAttempt", pair: true, wantPushes: 1, wantGuardCalls: 1, wantLocks: 1,
			wantWaits: seconds(120), wantDeclined: pauseHoldsReason, check: entryKeptWith(pauseHoldsReason, false, "push owed"),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.paused = []bool{false, false, true}
				f.pushErrs = []error{errOwed}
			},
		},
		{
			name: "AHoldingPauseAfterALandedPushWhileStillAhead", pair: true, wantPushes: 1, wantGuardCalls: 1, wantLocks: 1,
			wantWaits: seconds(600), wantDeclined: pauseHoldsReason,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.paused = []bool{false, false, true}
			},
		},
		{
			name: "AHoldPlacedWhileTheGuardRanPushesNothing", pair: true, wantGuardCalls: 1, wantLocks: 1, wantDeclined: pauseHoldsReason,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.paused = []bool{false, true}
			},
			check: entryKeptWith(pauseHoldsReason, false, ""),
		},
		{
			name: "AGuardStopPushesNothingAndIsRecordedAsACheckStop", pair: true, wantErr: errGuardStop, wantGuardCalls: 1, wantLocks: 1,
			wantDeclined: "its pre-push check stopped it: guard stop",
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.guardErr = errGuardStop
			},
			check: entryKeptWith("its pre-push check stopped it: guard stop", true, ""),
		},
		{
			name: "APusherServingTheTargetClearsAnEarlierCheckStop", wantPushes: 1, wantErr: errRefused, wantLocks: 1,
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.pushErrs = []error{errRefused}
				f.seed(t, pushledger.Entry{FirstOwed: f.now, Declined: "its pre-push check stopped it: diverged", CheckStop: true})
			},
			check: entryKeptWith("", false, "push refused"),
		},
		{
			name: "AHoldingPauseKeepsAnEarlierCheckStop", pair: true, wantLocks: 1, wantDeclined: pauseHoldsReason,
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.paused = []bool{true}
				f.seed(t, pushledger.Entry{FirstOwed: f.now, Declined: "its pre-push check stopped it: diverged", CheckStop: true})
			},
			check: entryKeptWith("its pre-push check stopped it: diverged", true, ""),
		},
		{
			name: "AReadFailureEndingThePusherIsRecordedAsItsLastFailure", wantErr: errReadFailed, wantLocks: 1,
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.aheadErr = errReadFailed
				f.seed(t, pushledger.Entry{FirstOwed: f.now, Declined: pauseHoldsReason})
			},
			check: entryKeptWith("", false, "read failed"),
		},
		{
			name: "OwedFailuresDoubleTheIntervalUpToTheCeiling", wantPushes: 5, wantLocks: 1, wantWaits: seconds(600, 120, 240, 300),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(5)
				f.pushErrs = []error{nil, errOwed, errOwed, errOwed}
			},
		},
		{
			name: "ALandedPushReturnsTheIntervalToTheBase", wantPushes: 4, wantLocks: 1, wantWaits: seconds(120, 600, 120),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(4)
				f.pushErrs = []error{errOwed, nil, errOwed}
			},
		},
		{
			name: "ASecondPusherWaitsOutTheIntervalSinceTheLastAttempt", wantPushes: 1, wantLocks: 1, wantWaits: seconds(40),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.seed(t, pushledger.Entry{FirstOwed: f.now.Add(-time.Minute), LastAttempt: f.now.Add(-20 * time.Second), IntervalS: 60})
			},
		},
		{
			// The wait ends a millisecond past its due time, as a real timer's does;
			// a defect that recomputes it from the clock waits on.
			name: "AWaitEndingPastItsDueTimeStillEndsIt", wantPushes: 1, wantLocks: 1, wantWaits: seconds(600),
			setup: func(_ *testing.T, f *runFake, cancel context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.now = f.now.Add(13 * time.Second)
				f.waitOvershoot = time.Millisecond
				f.onWait = func() {
					if len(f.waits) > 3 {
						cancel()
					}
				}
			},
		},
		{
			// The clock moves at each read, so a due time taken from a second read lies past the first and is waited on;
			// the wait cancels the context after a few rounds, so such a defect pushes nothing.
			name: "TheBoardPushesAtOnceWhileTheClockMovesBetweenReads", wantPushes: 1, wantLocks: 1,
			setup: func(_ *testing.T, f *runFake, cancel context.CancelFunc) {
				f.key = pushledger.BoardKey
				f.ahead = aheadTimes(1)
				f.tick = time.Millisecond
				f.onWait = func() {
					if len(f.waits) > 3 {
						cancel()
					}
				}
			},
		},
		{
			// A pusher of a replaced binary that waited on unchanged would hold the target's lock past the deploy,
			// so no pusher of the new build could start.
			name: "AReplacedBinaryEndsThePusherAtTheEndOfItsWait", wantPushes: 1, wantLocks: 1, wantWaits: seconds(120),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.pushErrs = []error{errOwed}
				f.replaced = []bool{false, false, true}
			},
			check: entryKeptWith("", false, "push owed"),
		},
		{
			name: "TheMaxAgeCountsFromWhenTheAttemptFellDueNotFromThePushEnd", wantPushes: 2, wantLocks: 1, wantWaits: seconds(595),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.pushTakes = 5 * time.Second
			},
		},
		{
			name: "APushNowMarkSkipsOneWait", wantPushes: 2, wantLocks: 1, wantWaits: seconds(600),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.seed(t, pushledger.Entry{FirstOwed: f.now, LastAttempt: f.now, IntervalS: 60, PushNow: true})
			},
		},
		{
			name: "ALevelPassKeepsAHeldEntryAsNotOwed", wantLocks: 1,
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.seed(t, pushledger.Entry{
					HeldRecords: "abc", FirstOwed: f.now, LastAttempt: f.now, IntervalS: 120,
					Declined: "its pre-push check stopped it: diverged", CheckStop: true, LastFailure: "push owed",
				})
			},
			check: func(t *testing.T, f *runFake) {
				entry, found, err := pushledger.Read(f.hub, recordsKey)
				if err != nil || !found || entry.HeldRecords != "abc" || entry.Owed() || !entry.LastAttempt.IsZero() || entry.IntervalS != 0 ||
					entry.Declined != "" || entry.CheckStop || entry.LastFailure != "" {
					t.Errorf("ledger entry = %+v, %v, %v; want the held records kept with no timing and no reason, not owed", entry, found, err)
				}
			},
		},
		{
			name: "ALandingTargetThatPushedNothingWaitsOnItsMark", wantPushes: 2, wantLocks: 1, wantWaits: seconds(300),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.key = pushledger.LandingKey
				f.ahead = aheadTimes(2)
				landing := pushledger.Landing{Run: "task", Tip: "abc", ParentBranch: "trunk", At: f.now}
				f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{landing}})
				f.onWait = func() {
					f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{landing}, PushNow: true})
				}
			},
			check: func(t *testing.T, f *runFake) {
				// The wait is noted as it begins and cleared as it ends.
				if want := []time.Time{fakeStart, {}}; !reflect.DeepEqual(f.markWaits, want) {
					t.Errorf("mark waits noted = %v; want %v", f.markWaits, want)
				}
			},
		},
		{
			name: "AGuardRescueIsAnOwedAttemptThatTheNextAttemptRunsAgain", pair: true, wantGuardCalls: 2, wantLocks: 1, wantWaits: seconds(120),
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.guardErr = fmt.Errorf("%w: origin moved task (diverged)", runpusher.ErrRescueOwed)
			},
		},
		{
			name: "AGuardRescueStillSettlesALandingOriginHolds", pair: true, wantGuardCalls: 2, wantLocks: 1, wantWaits: seconds(120),
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.guardErr = fmt.Errorf("%w: origin moved task (diverged)", runpusher.ErrRescueOwed)
				f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{{Run: "member", Tip: "abc", ParentBranch: "wt", At: f.now}}})
				f.parent = runpusher.ParentDeps{
					PushTip:        func(string) error { return errReadFailed },
					Fetch:          func() error { return nil },
					LandingCommits: func() (map[string]string, error) { return nil, nil },
					OriginHolds:    func(string) (bool, error) { return true, nil },
					RunOwner:       func(string) (string, string, error) { return "", "", nil },
					DoneWrite:      func(run string) error { f.doneRuns = append(f.doneRuns, run); return nil },
					WakePair:       func(string) error { return nil },
					ClearRefusal:   func() error { return nil },
					RefusalReason:  func() (string, error) { return "", nil },
				}
			},
			check: func(t *testing.T, f *runFake) {
				if !reflect.DeepEqual(f.doneRuns, []string{"member"}) {
					t.Errorf("runs marked done = %q; want member alone", f.doneRuns)
				}
			},
		},
		{
			name: "AParentOwnedElsewhereIsPushedNeitherByTipNorByBranch", pair: true, wantGuardCalls: 1, wantLocks: 1,
			wantDeclined: "its parent push is refused while another machine owns the parent or a carried run",
			setup: func(t *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.seed(t, pushledger.Entry{Landings: []pushledger.Landing{{Run: "member", Tip: "abc", ParentBranch: "wt", At: f.now}}})
				f.parent = runpusher.ParentDeps{
					PushTip:              func(tip string) error { f.tipPushes = append(f.tipPushes, tip); return nil },
					Fetch:                func() error { return nil },
					LandingCommits:       func() (map[string]string, error) { return nil, nil },
					OriginHolds:          func(string) (bool, error) { return false, nil },
					WorkUnderOtherCommit: func(string) (bool, error) { return false, nil },
					Carries:              func(string, string) (bool, error) { return true, nil },
					ParentOwner:          func() (string, error) { return "elsewhere", nil },
					RunOwner:             func(string) (string, string, error) { return "", "", nil },
					RecordRefusal:        func(reason, _ string) error { f.refusals = append(f.refusals, reason); return nil },
				}
			},
			check: func(t *testing.T, f *runFake) {
				want := []string{`the parent is owned by machine "elsewhere"`}
				if len(f.tipPushes) != 0 || !reflect.DeepEqual(f.refusals, want) {
					t.Errorf("tips pushed = %q, refusals = %q; want no tip pushed and %q", f.tipPushes, f.refusals, want)
				}
			},
		},
		{
			name: "AnAuthRefusalReturnsAfterOnePushWithTheEntryKept", wantPushes: 1, wantErr: errRefused, wantLocks: 1,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.pushErrs = []error{errRefused}
			},
			check: entryKeptWith("", false, "push refused"),
		},
		{
			name: "AHandedOverPushReturns", wantPushes: 1, wantErr: errHandedOver, wantLocks: 1,
			setup: func(_ *testing.T, f *runFake, _ context.CancelFunc) {
				f.ahead = aheadTimes(1)
				f.pushErrs = []error{errHandedOver}
			},
		},
		{
			name: "ACancelledContextDuringTheWait", wantPushes: 1, wantErr: context.Canceled, wantLocks: 1, wantWaits: seconds(120),
			setup: func(_ *testing.T, f *runFake, cancel context.CancelFunc) {
				f.ahead = aheadTimes(2)
				f.pushErrs = []error{errOwed}
				f.onWait = cancel
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &runFake{hub: t.TempDir(), now: fakeStart}
			if err := pushledger.MarkMilestone(f.hub, fakeStart); err != nil {
				t.Fatalf("MarkMilestone() = %v; want nil", err)
			}
			tt.setup(t, f, cancel)
			target := runpusher.Target{Location: &lymcwd.Location{HubPath: f.hub, WorktreeName: "wt"}, Pair: tt.pair}

			declined, err := runpusher.Run(ctx, target, f.deps(tt.pair))

			if !errors.Is(err, tt.wantErr) || declined != tt.wantDeclined {
				t.Errorf("Run() = %q, %v; want %q, %v", declined, err, tt.wantDeclined, tt.wantErr)
			}
			if f.pushes != tt.wantPushes {
				t.Errorf("pushes = %d; want %d", f.pushes, tt.wantPushes)
			}
			if f.guardCalls != tt.wantGuardCalls {
				t.Errorf("guard calls = %d; want %d", f.guardCalls, tt.wantGuardCalls)
			}
			if f.locksTaken != tt.wantLocks || f.locksFreed != f.locksTaken {
				t.Errorf("locks taken = %d, released = %d; want %d taken and all released", f.locksTaken, f.locksFreed, tt.wantLocks)
			}
			if !reflect.DeepEqual(f.waits, tt.wantWaits) && len(f.waits)+len(tt.wantWaits) > 0 {
				t.Errorf("waits = %v; want %v", f.waits, tt.wantWaits)
			}
			if tt.check != nil {
				tt.check(t, f)
			}
		})
	}
}

// TestRun_LogsAnOwedCauseThatRepeats covers the log line of owed attempts in a row that fail with one cause.
// It is not parallel, since it points the process-wide logger at its own buffer.
func TestRun_LogsAnOwedCauseThatRepeats(t *testing.T) {
	tiergate.Require(t, 0)

	unreachable := fmt.Errorf("%w: origin unreachable", errOwed)
	lockHeld := fmt.Errorf("%w: lock held", errOwed)
	tests := []struct {
		name       string
		pushErrs   []error
		wantLogged bool
	}{
		{"TwoFailuresWithOneCauseStayQuiet", []error{unreachable, unreachable}, false},
		{"ThreeFailuresWithOneCauseAreLogged", []error{unreachable, unreachable, unreachable}, true},
		{"ThreeFailuresWithChangingCausesStayQuiet", []error{unreachable, lockHeld, unreachable}, false},
		{"ALandedPushEndsTheStreak", []error{unreachable, unreachable, nil, unreachable}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			f := &runFake{hub: t.TempDir(), now: fakeStart, ahead: aheadTimes(len(tt.pushErrs)), pushErrs: tt.pushErrs}
			target := runpusher.Target{Location: &lymcwd.Location{HubPath: f.hub, WorktreeName: "wt"}}

			if _, err := runpusher.Run(context.Background(), target, f.deps(false)); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			got := logs.String()
			logged := strings.Contains(got, "an owed push keeps failing") && strings.Contains(got, "origin unreachable")
			if logged != tt.wantLogged {
				t.Errorf("logged the repeated cause = %v; want %v, log:\n%s", logged, tt.wantLogged, got)
			}
		})
	}
}
