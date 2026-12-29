// catchupwait.go is the dobby's use of the catch-up from origin:
// when it owes one, the wait it records while one stands unfinished, and the sync of its runs' bolt-hold entries.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// retriedFaultNotice is how long a fault the dobby retries by itself lasts, in awake time, before the orch is told of it.
const retriedFaultNotice = 15 * time.Minute

// The reasons a catch-up waits, as a CatchUpWait records them.
const (
	// CatchUpWaitOrigin means origin did not answer.
	CatchUpWaitOrigin = "origin"
	// CatchUpWaitRefused means this machine's registration was refused.
	CatchUpWaitRefused = "refused"
	// CatchUpWaitFailed means any other failure.
	// Examples are a skipped Bolt pull, a run fetch that failed in the local repository, and a failed push or hand-over.
	CatchUpWaitFailed = "failed"
)

// CatchUpWait is the catch-up from origin a dobby waits on, as its state record keeps it.
// The record carries none while no catch-up is owed or the last one succeeded.
type CatchUpWait struct {
	// Reason is why the catch-up waits: CatchUpWaitOrigin, CatchUpWaitRefused or CatchUpWaitFailed.
	Reason string `json:"reason"`
	// Detail is the failure's text, folded onto one line.
	Detail string `json:"detail,omitempty"`
	// At is when the failure was read.
	At time.Time `json:"at"`
	// Since is when the catch-up first failed with this reason in a row, so how long it has waited.
	Since time.Time `json:"since,omitzero"`
	// Noticed reports whether the notice of this wait went out.
	Noticed bool `json:"noticed,omitempty"`
}

// waitingSince returns when the wait began, At for a record that carries no Since.
func (w CatchUpWait) waitingSince() time.Time {
	if w.Since.IsZero() {
		return w.At
	}
	return w.Since
}

// toldCatchUpFailure returns wait when it is a CatchUpWaitFailed wait whose notice went out, else nil.
func toldCatchUpFailure(wait *CatchUpWait) *CatchUpWait {
	if wait == nil || wait.Reason != CatchUpWaitFailed || !wait.Noticed {
		return nil
	}
	return wait
}

// oweCatchUp marks the catch-up from origin owed.
// A dobby given no catch-up from origin owes none.
func (d *daemon) oweCatchUp() {
	if d.deps.CatchUp.PullBolt != nil {
		d.catchUpOwed = true
	}
}

// oweRecordedCatchUp owes the catch-up that the recorded wait stands for.
// A failure's notice that went out is remembered, so no other goes this episode whatever reasons come between.
func (d *daemon) oweRecordedCatchUp(wait *CatchUpWait) {
	d.oweCatchUp()
	if toldCatchUpFailure(wait) != nil {
		d.catchUpNoticed = map[string]bool{CatchUpWaitFailed: true}
	}
}

// catchUp runs the owed catch-up from origin when its next try is due, and reports whether it stands owed after the call.
// Success clears the wait, resets the delay and owes every listed run a full pass.
// It also drops the per-run memory of the runs the catch-up touched.
// Failure keeps the catch-up owed and schedules the next try one delay later, doubling from a second to the idle ceiling.
// It records the wait in the state record and logs it.
// A refusal posts one notice per episode at once, and any other failure but an unreachable origin one once it has lasted.
func (d *daemon) catchUp(ctx context.Context, now time.Time) bool {
	if !d.catchUpOwed {
		return false
	}
	if now.Before(d.catchUpNext) {
		return true
	}
	report, err := CatchUp(d.deps.CatchUp)
	if err != nil {
		d.catchUpFailed(ctx, now, err)
		return true
	}
	d.catchUpSucceeded(now, report)
	d.reportDetached(ctx, now, report.Detached)
	return false
}

// reportDetached logs and posts one notice for each run the catch-up left waiting because its code worktree is detached.
// A run stays reported while later catch-ups still list it, and is forgotten once one does not,
// so a later detach of the same run is reported again.
// No notice is posted for a detach already told outside this dobby.
func (d *daemon) reportDetached(ctx context.Context, now time.Time, slugs []string) {
	listed := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		listed[slug] = true
		if d.catchUpDetached[slug] {
			continue
		}
		d.logLine(now, "catch-up left "+slug+" waiting: its code worktree has a detached HEAD")
		line := fmt.Sprintf("%[1]s: the code worktree of %[2]s has a detached HEAD, so the catch-up from origin left its push or hand-over waiting and goes on with the rest; way forward: check the task branch out again in that worktree; a later push of the run then sends what it owes, and `lym batten run %[2]s` hands over a run another machine owns", d.geom.WorktreeName, slug)
		d.noticeDetachOnce(slug, true, func() (bool, error) { return d.post(ctx, line), nil })
	}
	for slug := range d.catchUpDetached {
		if !listed[slug] {
			d.noticeDetachOnce(slug, false, nil)
		}
	}
	d.catchUpDetached = listed
}

// noticeDetachOnce hands a detach, or its end, to the record of told detaches;
// with none kept, a detach is posted.
func (d *daemon) noticeDetachOnce(slug string, detached bool, post func() (bool, error)) {
	if once := d.deps.CatchUp.NoticeDetachOnce; once != nil {
		once(slug, detached, post)
		return
	}
	if detached {
		post()
	}
}

// catchUpFailed records the failed catch-up as the wait of its class and schedules the next try.
func (d *daemon) catchUpFailed(ctx context.Context, now time.Time, err error) {
	reason := catchUpWaitReason(err)
	detail := oneLine(err.Error())
	d.catchUpDelay = nextCatchUpDelay(d.catchUpDelay)
	d.catchUpNext = now.Add(d.catchUpDelay)
	wait := CatchUpWait{Reason: reason, Detail: detail, At: now, Since: now}
	var sleeps []pauserecord.Interval
	if updateErr := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.CatchUp != nil && s.CatchUp.Reason == reason {
			wait.Since, wait.Noticed = s.CatchUp.waitingSince(), s.CatchUp.Noticed
		}
		s.CatchUp, sleeps = &wait, s.Sleeps
		return nil
	}); updateErr != nil {
		logger.Warn("dobbyengine: the catch-up wait could not be recorded", "worktree", d.geom.WorktreeName, "error", updateErr)
	}
	if d.catchUpReason != reason {
		d.catchUpReason = reason
		d.logLine(now, logOpenCatchUp+reason+": "+detail)
	}
	if wait.Noticed || d.catchUpNoticed[reason] {
		return
	}
	lasted := pauserecord.AwakeSince(wait.Since, now, sleeps)
	var line string
	switch {
	case reason == CatchUpWaitRefused:
		line = fmt.Sprintf("%s: this machine's registration is refused, so the dobby schedules nothing: %v; a refusal that names an environment variable also needs lym beam stop, then lym beam start, since the dobby keeps the environment it started with", d.geom.WorktreeName, err)
	case reason == CatchUpWaitFailed && lasted >= retriedFaultNotice:
		line = fmt.Sprintf("%s: the dobby's catch-up from origin has failed for %d minutes, so it schedules nothing: %v; way forward: fix the cause the detail names, and the dobby retries on its own", d.geom.WorktreeName, int(lasted.Minutes()), err)
	default:
		return
	}
	if d.post(ctx, line) {
		d.keepCatchUpNoticed(reason)
	}
}

// keepCatchUpNoticed remembers, in memory and in the recorded wait, that the notice of a wait for reason went out.
func (d *daemon) keepCatchUpNoticed(reason string) {
	if d.catchUpNoticed == nil {
		d.catchUpNoticed = map[string]bool{}
	}
	d.catchUpNoticed[reason] = true
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.CatchUp != nil && s.CatchUp.Reason == reason {
			s.CatchUp.Noticed = true
		}
		return nil
	}); err != nil {
		logger.Warn("dobbyengine: the notice of the catch-up wait could not be recorded", "worktree", d.geom.WorktreeName, "error", err)
	}
}

// catchUpSucceeded clears the wait after a catch-up that succeeded and owes every run a full pass.
// It also drops the per-run memory of each run the catch-up touched.
func (d *daemon) catchUpSucceeded(now time.Time, report CatchUpReport) {
	d.catchUpOwed, d.catchUpDelay, d.catchUpNext, d.catchUpNoticed = false, 0, time.Time{}, nil
	d.catchUpSuccesses++
	if d.catchUpReason != "" {
		d.catchUpReason = ""
		d.logLine(now, logCatchUpSucceeds)
	}
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.CatchUp = nil
		return nil
	}); err != nil {
		logger.Warn("dobbyengine: the catch-up wait could not be cleared", "worktree", d.geom.WorktreeName, "error", err)
	}
	d.owesAll = true
	for _, slugs := range [][]string{report.Pushed, report.HandedOver, report.OwnedHere, report.Detached} {
		for _, slug := range slugs {
			delete(d.childSeen, slug)
			delete(d.liftPending, slug)
			delete(d.wasCovered, slug)
		}
	}
}

// catchUpWaitReason classifies a catch-up's error: an unreachable origin, a registration refusal, or any other failure.
func catchUpWaitReason(err error) string {
	var registration *boardengine.RegistrationError
	switch {
	case errors.Is(err, ErrOriginUnreachable):
		return CatchUpWaitOrigin
	case errors.As(err, &registration):
		return CatchUpWaitRefused
	default:
		return CatchUpWaitFailed
	}
}

// nextCatchUpDelay returns the delay after a failed try that followed previous: a second, then doubling to the idle ceiling.
func nextCatchUpDelay(previous time.Duration) time.Duration {
	if previous == 0 {
		return wakeFloor
	}
	return min(previous*2, idleCeiling)
}

// oweHandOverCatchUp owes the catch-up for each listed run whose verdict hands it over while its pair is still here.
// A run another machine took while its pass was in flight here is handed over that way, and its processes end.
// A run that owed the catch-up through this trigger owes none from it again while it still lists as handed over,
// so a pair directory the hand-over left standing owes the catch-up once.
// A hand-over left waiting on a detached code worktree is therefore not owed again from here.
// A run can owe it from here again once it stops answering hand over or is no longer listed.
func (d *daemon) oweHandOverCatchUp(runs []RunView) {
	if d.handedOver == nil {
		d.handedOver = map[string]bool{}
	}
	answering := make(map[string]bool, len(runs))
	for _, run := range runs {
		if run.Verdict.Answer != runfsm.AnswerHandOver {
			continue
		}
		answering[run.Slug] = true
		if run.PairPresent && !d.handedOver[run.Slug] {
			d.handedOver[run.Slug] = true
			d.oweCatchUp()
		}
	}
	for slug := range d.handedOver {
		if !answering[slug] {
			delete(d.handedOver, slug)
		}
	}
}

// syncBoltHold syncs the bolt-hold entries of the runs this dobby's catch-up covers with the listed runs the hold holds.
// A covered run the tick did not list still has its entry dropped once the hold clears.
// The hold holds every listed run whose verdict reason is held, one that does not read included:
// a run whose push is owed reads another reason and gets no entry, so its push passes the gate.
// A run with no verdict is left out of the sync, so it keeps its entry until it reads again.
// A failed sync is logged once per episode and the tick goes on.
// A bolt-hold entry that carries a hold reason is not lifted once the hold clears but becomes the dobby's own hold entry,
// so the run stays held and its lift is never answered by a resume.
func (d *daemon) syncBoltHold(ctx context.Context) {
	if d.deps.SyncBoltHold == nil {
		return
	}
	scope, err := d.boltHoldScope()
	if err == nil {
		scope = slices.DeleteFunc(slices.Clone(scope), func(slug string) bool {
			return slices.ContainsFunc(d.unreadRuns, func(run RunView) bool { return run.Slug == slug && run.Verdict.Answer == "" })
		})
		var held []string
		for _, run := range slices.Concat(d.listedRuns, d.unreadRuns) {
			if run.Verdict.Reason == runfsm.ReasonHeld {
				held = append(held, run.Slug)
			}
		}
		err = d.deps.SyncBoltHold(ctx, scope, held)
	}
	now := d.deps.Now()
	if err != nil {
		d.syncFailures.Fail("dobbyengine: the bolt-hold sync failed; the tick goes on", "worktree", d.geom.WorktreeName, "error", err)
		if !d.syncFailing {
			d.syncFailing = true
			d.logLine(now, "bolt hold sync failing: "+oneLine(err.Error()))
		}
		return
	}
	d.syncFailures.Recover("dobbyengine: the bolt-hold sync succeeds again", "worktree", d.geom.WorktreeName)
	if d.syncFailing {
		d.syncFailing = false
		d.logLine(now, "bolt hold sync succeeds again")
	}
}

// boltHoldScope returns the slugs the catch-up covers, or the listed runs when it names none.
func (d *daemon) boltHoldScope() ([]string, error) {
	if d.deps.CatchUp.Runs != nil {
		return d.deps.CatchUp.Runs()
	}
	scope := make([]string, 0, len(d.listedRuns)+len(d.unreadRuns))
	for _, run := range slices.Concat(d.listedRuns, d.unreadRuns) {
		scope = append(scope, run.Slug)
	}
	return scope, nil
}
