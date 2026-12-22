// finalize_join.go implements how a run that joins the landing queue during a young batch gate lands in that batch.
// The leader marks its gate in the queue and stops it for such a run, then takes its batch again with that run in it.
// The joining run reads the mark, and it runs no pre-verify while the leader's batch gates it or can still take it.

package landingshed

import (
	"context"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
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
	// joined reports that a joining run stopped the pass's last gate, so the leader takes its batch again.
	joined bool
}

// leadQueued leads a batch of the queued runs for a run that leads one, under the parent lock.
// A run whose work the parent holds lands as held, and one whose merge would need a conflict session frees the lock.
// A batch whose gate a joining run stopped is taken again, with that run.
// It reports whether it settled the pass, with how the call ends; a true answer with a nil ending freed the lock.
// A false answer leaves the run to land alone.
// Its gate is then marked and watched for a joining run when the batch it took holds the run alone.
func (fz *Finalize) leadQueued(ctx context.Context, parent parentMerger, notice string) (bool, *ending) {
	for {
		fz.join.joined = false
		// The sync may have brought the run's own work onto the parent.
		held, err := fz.parentHoldsWork()
		if err != nil {
			return true, halt(ctx, finalizeName, ownerHoldsReadReason(err))
		}
		if landingcore.NextLeadStep(landingcore.LeadFacts{Last: landingcore.LeadReadHeld, Held: held}) == landingcore.LeadLandHeld {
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
		if landingcore.NextLeadStep(landingcore.LeadFacts{Last: landingcore.LeadTakeBatch, Members: len(members)}) == landingcore.LeadAlone {
			return false, nil
		}
		settled, end := fz.leadBatch(ctx, parent, members, notice)
		if landingcore.NextLeadStep(landingcore.LeadFacts{Last: landingcore.LeadBatch, Joined: fz.join.joined}) == landingcore.LeadReadHeld {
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

// gateWatched runs gate, which returns its verify's error, and reports whether a joining run stopped it.
// It records the answer in the pass's join state.
// With no batch set to watch, or no queue, it runs gate as it is; it consumes the set batch either way.
// Otherwise the gate's mark stands in the queue while gate runs.
// The mark names the batch.
// While the batch is not full, it also names until when landing.batch_restart_min lets the leader take a joining run.
// Until then it reads the queue every joinPoll and once at that time, and stops gate for the first joining run.
// A stop counts only on a gate that returned an error, so a gate that ended on its own keeps its verdict.
// A lone leader's gate first has the run's queue entry name the task head as it stands,
// so the batch taken again after a stop lands the head that a merge of the parent under the lock left;
// a failed read or write of it is logged, and the gate then takes no joining run.
// A failed write or removal of the mark, or a failed read of the queue, is logged and stops no gate.
func (fz *Finalize) gateWatched(ctx context.Context, gate func(context.Context) error) bool {
	members := fz.join.watch
	fz.join.watch, fz.join.joined = nil, false
	facts := landingcore.GateWatchFacts{QueueWired: fz.deps.Queue != nil, Members: len(members)}
	if !landingcore.GateWatch(facts).Marks {
		_ = gate(ctx)
		return false
	}
	queue := fz.deps.Queue
	mark := landingqueue.GateMark{Leader: fz.deps.Slug, Members: members}
	if owner, err := fz.deps.Lock.Owner(); err == nil {
		mark.PID, mark.StartTime = owner.PID, owner.StartTime
	} else {
		logger.Warn("landingshed: could not resolve the parent lock owner, so the gate's mark names no process", "producer", finalizeName, "cause", err)
	}
	window := fz.deps.Config.BatchRestart()
	facts.Window, facts.SleepWired, facts.BatchSize = window, fz.deps.Gather.Sleep != nil, fz.deps.Config.BatchSize()
	answer := landingcore.GateWatch(facts)
	watches := answer.Watches
	if answer.FollowsHead {
		watches = fz.followTaskHead()
	}
	if watches {
		mark.TakesUntil = fz.now().Add(window)
	}
	if err := queue.WriteGateMark(mark); err != nil {
		logger.Warn("landingshed: could not write the gate mark, so a joining run may gate on its own", "producer", finalizeName, "cause", err)
	}
	defer func() {
		if err := queue.RemoveGateMark(); err != nil {
			logger.Warn("landingshed: could not remove the gate mark", "producer", finalizeName, "cause", err)
		}
	}()
	if !watches {
		_ = gate(ctx)
		return false
	}

	gateCtx, stop := context.WithCancel(ctx)
	defer stop()
	joiner := make(chan string, 1)
	go func() { joiner <- fz.watchForJoiner(gateCtx, members, mark.TakesUntil, stop) }()
	gateErr := gate(gateCtx)
	stop()
	slug := <-joiner
	facts.Joiner, facts.GateFailed, facts.ContextDone = slug != "", gateErr != nil, ctx.Err() != nil
	if !landingcore.GateWatch(facts).Stops {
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
	answer := landingcore.GateWatch(landingcore.GateWatchFacts{EntryFound: found, HeadIsEntry: entry.TaskHead == head})
	if !answer.Follows {
		return false
	}
	if !answer.MovesEntry {
		return true
	}
	entry.TaskHead = head
	if err := fz.deps.Queue.Join(entry); err != nil {
		return skip("move the queue entry to the task head", err)
	}
	return true
}

// watchForJoiner reads the landing queue every joinPoll until until, and once at until, for a run joining members.
// On one it calls stop and returns the run's slug.
// It returns "" once ctx ends, once no run joined by until, and on a failed read, which it logs.
func (fz *Finalize) watchForJoiner(ctx context.Context, members []string, until time.Time, stop func()) string {
	size := fz.deps.Config.BatchSize()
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

// leaderTakesRun reports whether a gate mark leaves the run slug to the batch of the lock holder named holder.
// found tells whether a mark stands.
// The mark must be holder's, and its gate must judge the run or still take a run that joins at now.
func leaderTakesRun(mark landingqueue.GateMark, found bool, holder, slug string, now time.Time) bool {
	if !found || mark.Leader != holder {
		return false
	}
	return slices.Contains(mark.Members, slug) || now.Before(mark.TakesUntil)
}

// now reads the clock of the batch wait, or the wall clock when none is told.
func (fz *Finalize) now() time.Time {
	if fz.deps.Gather.Now != nil {
		return fz.deps.Gather.Now()
	}
	return time.Now()
}
