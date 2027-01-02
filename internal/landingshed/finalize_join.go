// finalize_join.go implements how a run that joins the landing queue during a young batch gate lands in that batch.
// The joining run runs no pre-verify while the leader's batch gates it or can still take it.
// It also holds the gate mark by which the leader's batch keeps its runs from handling a failed gate of their own.

package landingshed

import (
	"context"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
)

// joinPoll is the spacing of the leader's reads of the landing queue while its gate is young.
const joinPoll = 5 * time.Second

// joinState is what one locked pass knows of the runs that may join the batch its gate judges.
type joinState struct {
	// watch holds the slugs of the batch the next gate judges, which that gate marks and watches for a joining run.
	// Nil marks and watches none.
	watch []string
	// seen holds the slugs of the joining runs a gate of this pass was already stopped for.
	seen []string
	// heldSlots counts the taken runs the batch's chain already holds.
	// A batch taken again takes them again, so each fills a place no joining run can have.
	heldSlots int
	// joined reports that a joining run stopped the pass's last gate, so the leader takes its batch again.
	joined bool
	// marked reports that this pass wrote a gate mark it has not removed.
	marked bool
	// markPID and markStartTime name the process the pass's last gate mark names.
	markPID       int
	markStartTime string
}

// leadQueued leads a batch of the queued runs, under the parent lock.
// A run whose work the parent holds lands as held, and one whose merge would need a conflict session frees the lock.
// A batch whose gate a joining run stopped is taken again, with that run.
// It reports whether it settled the pass, with how the call ends;
// a true answer with a nil ending freed the lock.
// A false answer leaves the run to land alone.
// Its gate is then marked and watched for a joining run when the batch it took holds the run alone.
func (fz *Finalize) leadQueued(ctx context.Context, parent parentMerger, notice string) (bool, *ending) {
	for {
		fz.join.joined, fz.join.heldSlots = false, 0
		// The sync may have brought the run's own work onto the parent.
		held, err := fz.parentHoldsWork()
		if err != nil {
			return true, halt(ctx, finalizeName, ownerHoldsReadReason(err))
		}
		if held {
			return true, fz.landHeld(ctx, notice)
		}
		needsSession, err := fz.mergeNeedsSession()
		if err != nil {
			return true, fail(ctx, finalizeName, err)
		}
		if needsSession {
			return true, fz.freeLeaderLock(ctx)
		}
		members, err := fz.takeBatch(ctx)
		if err != nil {
			return true, fail(ctx, finalizeName, err)
		}
		fz.join.watch = memberSlugs(members)
		if len(members) < 2 {
			return false, nil
		}
		settled, end := fz.leadBatch(ctx, parent, members, notice)
		if fz.join.joined {
			continue
		}
		fz.join.watch = nil
		return settled, end
	}
}

// memberSlugs returns the slugs of members in order, nil for none.
func memberSlugs(members []batchMember) []string {
	var slugs []string
	for _, member := range members {
		slugs = append(slugs, member.entry.Slug)
	}
	return slugs
}

// markGate writes the gate mark that leaves the runs members to this run's batch, in place of a standing one.
// Up to takesUntil the batch also takes a run that joins; the zero time takes none.
// A run that no longer holds the parent lock writes none, so another leader's mark stays.
// A failed write is logged.
func (fz *Finalize) markGate(members []string, takesUntil time.Time) {
	if _, reason, err := fz.guard.stillHeld(finalizeName); err != nil || reason != "" {
		logger.Warn("landingshed: the run may no longer hold the parent lock, so it writes no gate mark", "producer", finalizeName, "reason", reason, "cause", err)
		return
	}
	mark := landingqueue.GateMark{Leader: fz.deps.Slug, Members: members, TakesUntil: takesUntil}
	if owner, err := fz.deps.Lock.Owner(); err == nil {
		mark.PID, mark.StartTime = owner.PID, owner.StartTime
	} else {
		logger.Warn("landingshed: could not resolve the parent lock owner, so the gate's mark names no process", "producer", finalizeName, "cause", err)
	}
	if err := fz.deps.Queue.WriteGateMark(mark); err != nil {
		logger.Warn("landingshed: could not write the gate mark, so a run of the batch may gate on its own", "producer", finalizeName, "cause", err)
	}
	fz.join.marked, fz.join.markPID, fz.join.markStartTime = true, mark.PID, mark.StartTime
}

// unmarkGate removes the gate mark this pass wrote, and no other run's.
// A failed removal is logged.
func (fz *Finalize) unmarkGate() {
	if !fz.join.marked {
		return
	}
	fz.join.marked = false
	if err := fz.deps.Queue.RemoveGateMark(fz.deps.Slug, fz.join.markPID, fz.join.markStartTime); err != nil {
		logger.Warn("landingshed: could not remove the gate mark", "producer", finalizeName, "cause", err)
	}
}

// narrowBatchToChain takes the batch down to the runs chain holds a commit of, and returns their slugs in chain order.
// The gate mark names them alone from here on, and so does a set watch of the next gate.
// A run the chain already holds stops no young gate.
func (fz *Finalize) narrowBatchToChain(chain fabricengine.ChainResult) []string {
	gated := chainSlugs(chain.Commits)
	fz.markGate(gated, time.Time{})
	if fz.join.watch != nil {
		fz.join.watch = gated
	}
	// A held run has no outcome and is no member, so the young gate would otherwise take it for a joining run.
	fz.join.seen = append(fz.join.seen, chain.Held...)
	fz.join.heldSlots = len(chain.Held)
	return gated
}

// dropDecided returns the members that still stand in the queue as they were taken.
// A run that has left the queue, been given an outcome or joined again at another head is left out.
// The leading run stays.
func (fz *Finalize) dropDecided(members []batchMember) ([]batchMember, error) {
	var kept []batchMember
	for _, member := range members {
		slug := member.entry.Slug
		if slug != fz.deps.Slug {
			entry, found, err := fz.deps.Queue.Read(slug)
			if err != nil {
				return nil, err
			}
			if !found || entry.Outcome != "" || entry.TaskHead != member.entry.TaskHead {
				logger.Info("landingshed: a queued run left the batch before its gate", "producer", finalizeName, "slug", slug, "outcome", entry.Outcome, "head", entry.TaskHead)
				continue
			}
		}
		kept = append(kept, member)
	}
	return kept, nil
}

// gateWatched runs gate, which returns its verify's error, and reports whether a joining run stopped it.
// It records the answer in the pass's join state.
// With no batch set to watch, or no queue, it runs gate as it is;
// it consumes the set batch either way.
// Otherwise the gate's mark stands in the queue while gate runs.
// The mark names the batch, and the mark of more than one run is left standing once gate has ended.
// While the batch is not full, it also names until when landing.batch_restart_min lets the leader take a joining run.
// The first run that joins by then stops gate.
// A stop counts only on a gate that returned an error, so a gate that ended on its own keeps its verdict.
// A lone leader's gate first has the run's queue entry name the task head as it stands,
// so the batch taken again after a stop lands the head that a merge of the parent under the lock left;
// a failed read or write of it is logged, and the gate then takes no joining run.
// A failed write or removal of the mark, or a failed read of the queue, is logged and stops no gate.
func (fz *Finalize) gateWatched(ctx context.Context, gate func(context.Context) error) bool {
	members := fz.join.watch
	fz.join.watch, fz.join.joined = nil, false
	if members == nil || fz.deps.Queue == nil {
		_ = gate(ctx)
		return false
	}
	window := fz.deps.Config.BatchRestart()
	watches := window > 0 && fz.deps.Gather.Sleep != nil && len(members) < fz.joinableSize()
	if watches && len(members) == 1 {
		watches = fz.followTaskHead()
	}
	var takesUntil time.Time
	if watches {
		takesUntil = fz.now().Add(window)
	}
	fz.markGate(members, takesUntil)
	defer func() {
		if len(members) > 1 {
			fz.markGate(members, time.Time{})
			return
		}
		fz.unmarkGate()
	}()
	if !watches {
		_ = gate(ctx)
		return false
	}

	gateCtx, stop := context.WithCancel(ctx)
	defer stop()
	joiner := make(chan string, 1)
	go func() { joiner <- fz.watchForJoiner(gateCtx, members, takesUntil, stop) }()
	gateErr := gate(gateCtx)
	stop()
	slug := <-joiner
	if slug == "" || gateErr == nil || ctx.Err() != nil {
		return false
	}
	fz.join.seen = append(fz.join.seen, slug)
	fz.join.joined = true
	logger.Info("landingshed: a run joined the landing queue while the batch gate was young, so the leader stopped the gate to take the run into its batch",
		"producer", finalizeName, "joined", slug, "batch", members)
	return true
}

// followTaskHead has the run's queue entry name the task head as it stands, and reports whether it does.
// A batch lands the run only at the head its entry names,
// and a merge of the parent under the lock moves the head past the one the run joined with.
// A run with no entry answers false, and so does a failed read or write, which it logs.
func (fz *Finalize) followTaskHead() bool {
	skip := func(what string, err error) bool {
		logger.Warn("landingshed: could not "+what+", so no joining run stops the gate", "producer", finalizeName, "cause", err)
		return false
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return skip("read the task head", err)
	}
	entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err != nil {
		return skip("read the queue entry", err)
	}
	if !found {
		return false
	}
	if entry.TaskHead == head {
		return true
	}
	entry.TaskHead = head
	if err := fz.deps.Queue.Join(entry); err != nil {
		return skip("move the queue entry to the task head", err)
	}
	return true
}

// watchForJoiner watches the landing queue until until for a run joining members.
// On one it calls stop and returns the run's slug.
// It returns "" once ctx ends, once no run joined by until, and on a failed read, which it logs.
func (fz *Finalize) watchForJoiner(ctx context.Context, members []string, until time.Time, stop func()) string {
	size := fz.joinableSize()
	for {
		if now := fz.now(); now.Before(until) {
			if err := fz.deps.Gather.Sleep(ctx, min(joinPoll, until.Sub(now))); err != nil {
				return ""
			}
		}
		entries, err := fz.deps.Queue.Entries()
		if err != nil {
			logger.Warn("landingshed: could not read the landing queue, so no joining run stops the gate", "producer", finalizeName, "cause", err)
			return ""
		}
		if slug, joins := joiningRun(entries, members, fz.join.seen, size, fz.deps.Queue.Live); joins {
			stop()
			return slug
		}
		if !fz.now().Before(until) {
			return ""
		}
	}
}

// joinableSize returns the number of runs the gated batch can grow to by taking joining runs.
func (fz *Finalize) joinableSize() int {
	return fz.deps.Config.BatchSize() - fz.join.heldSlots
}

// joiningRun returns the slug of the first entry of entries that a young batch gate is stopped for, and true.
// Such an entry has no outcome and a live run, and it is neither one of members nor one of seen.
// No run joins a batch already holding size runs.
func joiningRun(entries []landingqueue.Entry, members, seen []string, size int, live func(landingqueue.Entry) bool) (string, bool) {
	if len(members) >= size {
		return "", false
	}
	for _, entry := range entries {
		if entry.Outcome != "" || slices.Contains(members, entry.Slug) || slices.Contains(seen, entry.Slug) || !live(entry) {
			continue
		}
		return entry.Slug, true
	}
	return "", false
}

// leftToLeader reports whether the batch of the lock holder named holder takes the run, so the run runs no pre-verify.
// A failed read of the gate mark is logged and answers false.
func (fz *Finalize) leftToLeader(holder string) bool {
	if fz.deps.Queue == nil {
		return false
	}
	mark, found, err := fz.deps.Queue.ReadGateMark()
	if err != nil {
		logger.Warn("landingshed: could not read the gate mark, so the run pre-verifies", "producer", finalizeName, "cause", err)
		return false
	}
	if !leaderTakesRun(mark, found, holder, fz.deps.Slug, fz.now()) {
		return false
	}
	logger.Info("landingshed: the lock holder's batch gates the run or can still take it, so the run does not pre-verify",
		"producer", finalizeName, "holder", holder, "takesUntil", mark.TakesUntil)
	return true
}

// leavesFailureToBatch reports whether a failed gate of the run is a landing batch's to settle and not the run's own.
// It is once a batch has landed the run during its pre-verify, and while the lock holder's batch names the run.
// A merge of the parent or a fixer's commit would take the run out of a batch whose gate judges the same work.
// The pre-verify of a run a batch names is marked as dropped, and its landing failure record is cleared.
// A failed read answers false, and is logged.
func (fz *Finalize) leavesFailureToBatch() bool {
	if fz.landedWhilePreVerifying() {
		return true
	}
	if !fz.preVerifying || fz.deps.Queue == nil {
		return false
	}
	if fz.preVerifyDropped {
		return true
	}
	holder, held := fz.otherLockHolder()
	if !held {
		return false
	}
	mark, found, err := fz.deps.Queue.ReadGateMark()
	if err != nil {
		logger.Warn("landingshed: could not read the gate mark, so the run handles its failed gate itself", "producer", finalizeName, "cause", err)
		return false
	}
	if !found || mark.Leader != holder || !slices.Contains(mark.Members, fz.deps.Slug) {
		return false
	}
	logger.Info("landingshed: the run's own gate failed while the lock holder's batch holds the run, so the pre-verify is dropped and the run waits for the parent lock",
		"producer", finalizeName, "holder", holder)
	fz.gate.clearFailure()
	fz.preVerifyDropped = true
	return true
}

// leaderTakesRun reports whether a gate mark leaves the run slug to the batch of the lock holder named holder.
// found tells whether a mark stands.
// The mark must be holder's, and its gate must judge the run or still take a run that joins at now.
func leaderTakesRun(mark landingqueue.GateMark, found bool, holder, slug string, now time.Time) bool {
	if !found || mark.Leader != holder {
		return false
	}
	return slices.Contains(mark.Members, slug) || now.Before(mark.TakesUntil)
}

// now returns the time on the clock of the batch wait, or on the wall clock when none is told.
func (fz *Finalize) now() time.Time {
	if fz.deps.Gather.Now != nil {
		return fz.deps.Gather.Now()
	}
	return time.Now()
}
