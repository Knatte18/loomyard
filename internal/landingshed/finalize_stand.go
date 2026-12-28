// finalize_stand.go lets a run that can only land alone wait behind the runs already queued.
// Those runs land together first, so the lone landing sends none of them to merge and gate again.

package landingshed

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// The poll spacing of the wait behind queued runs starts at standPollBase.
// It doubles to standPollCeiling while the set of runs waited for is unchanged.
const (
	standPollBase    = 5 * time.Second
	standPollCeiling = 30 * time.Second
)

// standFreeGrace is how long past a batch wait the parent lock may stay free while a run waits behind queued runs.
// A queued run that has not taken a free lock by then is not on its way to land.
const standFreeGrace = 2 * time.Minute

// standState is what a run knows of its wait behind queued runs.
type standState struct {
	// behind are the slugs of the queued runs the next pass waits for, empty for none.
	behind []string
	// stood reports that the run has waited behind queued runs since its latest fixer session,
	// and that no pause covering it has ended that wait.
	// It then waits behind no later ones, so runs that keep joining cannot keep it from landing.
	stood bool
}

// standBehindFacts is what decides whether a run holding the parent lock waits behind the queued runs.
type standBehindFacts struct {
	// lockHeld and memberSeams mark a run that could lead a batch: it holds the lock and can read the other runs.
	lockHeld    bool
	memberSeams bool
	// stood marks a run that has already waited so.
	stood bool
	// parentHoldsWork marks a run with nothing left to merge, whose landing moves no parent tip.
	parentHoldsWork bool
	// takesPullRequest marks a landing that merges or drops a pull request.
	takesPullRequest bool
	// unjudgedChange marks a run whose fixer change no gate pass judged at the task head.
	unjudgedChange bool
}

// mayStand reports whether the run is able to wait behind the queued runs and has not done so yet.
func (f standBehindFacts) mayStand() bool {
	return f.lockHeld && f.memberSeams && !f.stood && !f.parentHoldsWork
}

// stands reports whether the run waits behind the queued runs, given that there are some.
func (f standBehindFacts) stands() bool {
	return f.mayStand() && (f.takesPullRequest || f.unjudgedChange)
}

// standBehindQueue frees the parent lock when the run can only land alone while other runs are queued.
// It reports whether it did, and the next pass then first waits for those runs.
// The run's own entry gets the failed outcome first, so no two such runs wait for each other.
// held reports whether the parent already holds the run's work.
// A non-nil ending ends the landing.
func (fz *Finalize) standBehindQueue(ctx context.Context, action queueAction, landing prLanding, held bool) (bool, *ending) {
	facts := standBehindFacts{
		lockHeld:         fz.lockHeld,
		memberSeams:      fz.deps.Queue != nil && fz.deps.MemberDeps != nil,
		stood:            fz.stand.stood,
		parentHoldsWork:  held,
		takesPullRequest: landing.merge || landing.atOnce || landing.dropBeamRecord,
	}
	if !facts.mayStand() {
		return false, nil
	}
	if action == queueLead || action == queueAlone {
		changed, err := fz.holdsFixerChange()
		if err != nil {
			return false, fail(ctx, finalizeName, err)
		}
		judged, err := fz.preVerifiedAtTaskHead()
		if err != nil {
			return false, fail(ctx, finalizeName, err)
		}
		facts.unjudgedChange = changed && !judged
	}
	if !facts.stands() {
		return false, nil
	}
	queued, err := fz.queuedRuns(ctx, nil)
	if err != nil {
		return false, fail(ctx, finalizeName, err)
	}
	if len(queued) == 0 {
		return false, nil
	}
	if end := fz.enterQueueOutOfBatches(ctx); end != nil {
		return false, end
	}
	logger.Info("landingshed: the run can only land alone, so it frees the parent lock and waits behind the queued runs",
		"producer", finalizeName, "branch", fz.deps.ParentBranch, "behind", queued, "pullRequest", facts.takesPullRequest)
	fz.stand = standState{behind: queued, stood: true}
	fz.freeLock()
	return true, nil
}

// enterQueueOutOfBatches leaves the run's queue entry with an outcome, so it is in no batch while the run waits.
// An entry with none gets the failed one at the task head, and a run with no entry gets one written with it.
// It returns nil when the call goes on.
func (fz *Finalize) enterQueueOutOfBatches(ctx context.Context) *ending {
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	_, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err != nil {
		return failed("read the queue entry", err)
	}
	if found {
		return fz.keepOutOfBatches(ctx)
	}
	owner, err := fz.deps.Lock.Owner()
	if err != nil {
		return failed("resolve the parent lock owner", err)
	}
	runID, err := fz.deps.QueueRunID()
	if err != nil {
		return failed("read the run id", err)
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	err = fz.deps.Queue.Join(landingqueue.Entry{
		Slug:      fz.deps.Slug,
		Pair:      fz.deps.WorktreeRoot,
		RunID:     runID,
		PID:       owner.PID,
		StartTime: owner.StartTime,
		TaskHead:  head,
		JoinedAt:  time.Now().UTC(),
		Outcome:   landingqueue.OutcomeFailed,
		Commit:    head,
	})
	if err != nil {
		return failed("write the queue entry", err)
	}
	return nil
}

// waitBehindQueue waits, with no lock held, until none of the runs the last pass stood behind is queued any more.
// A run that joined the queue later is not waited for.
// The wait ends early when a pause asks for it.
// A wait that a pause covering the run ended does not count, so the run waits again for the runs then queued.
// It ends too when the parent lock has stayed free for longer than a queued run leaves a free lock.
// It goes to the run's landing wait record when it ends.
// It returns nil when the pass goes on, and at once for a run that stood behind none.
func (fz *Finalize) waitBehindQueue(ctx context.Context) *ending {
	behind := fz.stand.behind
	if len(behind) == 0 {
		return nil
	}
	fz.stand.behind = nil
	gather := fz.deps.Gather
	start := gather.Now()
	clearWait := fz.showStandWait()
	defer func() {
		clearWait()
		fz.recordWait(landingwait.KindLockQueue, start, gather.Now())
	}()
	freeLimit := fz.deps.Config.BatchWait() + standFreeGrace
	freeSince := start
	var pauseFailures logger.Episode
	for pause := standPollBase; ; pause = min(2*pause, standPollCeiling) {
		left, err := fz.queuedRuns(ctx, behind)
		if err != nil {
			return fail(ctx, finalizeName, err)
		}
		if len(left) == 0 {
			return nil
		}
		if ends, covered := fz.standPaused(&pauseFailures); ends {
			if covered {
				fz.stand.stood = false
			}
			return nil
		}
		if len(left) < len(behind) {
			pause = standPollBase
		}
		behind = left
		now := gather.Now()
		if _, held := fz.otherLockHolder(); held {
			freeSince = now
		} else if now.Sub(freeSince) >= freeLimit {
			logger.Warn("landingshed: no queued run takes the free parent lock, so the run waits behind them no longer", "producer", finalizeName, "queued", left)
			return nil
		}
		if err := gather.Sleep(ctx, pause); err != nil {
			if cerr := cancelErr(ctx, finalizeName); cerr != nil {
				return &ending{err: cerr}
			}
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: wait behind the queued runs: %w", finalizeName, err))
		}
	}
}

// showStandWait marks the run as waiting for its turn at the parent lock, and returns the function that clears the mark.
// A failed write is logged, since the wait goes on without the mark.
func (fz *Finalize) showStandWait() (clearWait func()) {
	path := fz.guard.lock.WaitPath
	if err := parentlock.WriteWait(path, parentlock.NewWait(fz.deps.ParentBranch, "")); err != nil {
		logger.Warn("landingshed: could not write the parent lock wait record", "producer", finalizeName, "cause", err)
	}
	fz.guard.markWait("parent lock "+fz.deps.ParentBranch, time.Now())
	return func() {
		if err := parentlock.RemoveWait(path); err != nil {
			logger.Warn("landingshed: could not remove the parent lock wait record", "producer", finalizeName, "cause", err)
		}
		fz.guard.markWait("", time.Time{})
	}
}

// standPaused reports whether the run's wait behind queued runs ends for a pause.
// covered reports that it ends because a pause is read to cover the run.
// A pause asking for the wait for the parent lock to end ends it too, and so does a failed read of the covering pause.
// failures is the episode of failed reads of the former.
func (fz *Finalize) standPaused(failures *logger.Episode) (ends, covered bool) {
	if fz.guard.pauseRequested(failures) {
		return true, false
	}
	pauseCovered := fz.deps.PullRequest.PauseCovered
	if pauseCovered == nil {
		return false, false
	}
	paused, err := pauseCovered()
	if err != nil {
		logger.Warn("landingshed: could not read whether a pause covers the run, so it waits behind the queued runs no longer", "producer", finalizeName, "cause", err)
		return true, false
	}
	return paused, paused
}

// queuedRuns returns the slugs of the other queued runs with no outcome that still stand, in join order.
// A non-nil among limits them to the slugs it holds.
func (fz *Finalize) queuedRuns(ctx context.Context, among []string) ([]string, error) {
	entries, err := fz.deps.Queue.Entries()
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: read the landing queue: %w", finalizeName, err)
	}
	var queued []string
	for _, entry := range entries {
		if entry.Slug == fz.deps.Slug || entry.Outcome != "" || among != nil && !slices.Contains(among, entry.Slug) {
			continue
		}
		if err := cancelErr(ctx, finalizeName); err != nil {
			return nil, err
		}
		if _, stands := fz.queuedMember(entry); stands {
			queued = append(queued, entry.Slug)
		}
	}
	return queued, nil
}
