// finalize_batch.go implements Finalize's lead of a landing batch over the queued runs.
// The leader builds their chain of landing commits and gates it in its own task worktree.
// It lands the chain with one guarded move.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// batchMember is one run of a landing batch: its queue entry and its own seams.
type batchMember struct {
	entry landingqueue.Entry
	deps  Deps
	// leftOut marks a run the batch no longer lands, which the next build of the chain drops.
	leftOut bool
}

// standFacts is what has been read about one queued run to decide whether it still stands.
// A field not yet read holds its zero value, which is never a reason to leave the run out.
type standFacts struct {
	// gone marks a run whose owner process no longer lives.
	gone   bool
	paused bool
	// held marks a run whose landing is held.
	held bool
	// headRead marks taskHead as read: the head the run's task branch is at.
	headRead bool
	taskHead string
}

// memberStands reports whether the queued run of entry still stands, from the facts read about it.
// A run does not stand when its owner process is gone, a pause covers it or its landing is held.
// It does not stand either when its task branch is off the head its entry names.
func memberStands(entry landingqueue.Entry, facts standFacts) bool {
	if facts.gone || facts.paused || facts.held {
		return false
	}
	return !facts.headRead || facts.taskHead == entry.TaskHead
}

// stands reports whether the run may land in a batch as far as its process, pauses, holds and task branch tell.
// A failed read answers false.
func (m batchMember) stands(queue *landingqueue.Store) bool {
	facts := standFacts{gone: !queue.Live(m.entry)}
	if !memberStands(m.entry, facts) {
		return false
	}
	if covered := m.deps.PullRequest.PauseCovered; covered != nil {
		paused, err := covered()
		if err != nil {
			logger.Warn("landingshed: read whether a pause covers a queued run failed, so the batch leaves it out", "producer", finalizeName, "slug", m.entry.Slug, "cause", err)
			return false
		}
		facts.paused = paused
		if !memberStands(m.entry, facts) {
			return false
		}
	}
	hold := m.deps.Hold.read()
	if hold.unread != nil {
		logger.Warn("landingshed: the board does not read, so the batch leaves the queued run out", "producer", finalizeName, "slug", m.entry.Slug, "cause", hold.unread)
	}
	facts.held = hold.stands()
	return memberStands(m.entry, facts) && m.atEntryHead()
}

// atEntryHead reports whether the run's task branch is at the head its entry names;
// a failed read answers false.
func (m batchMember) atEntryHead() bool {
	head, err := m.deps.TaskHead()
	if err != nil {
		logger.Warn("landingshed: read the task head of a queued run failed, so the batch leaves it out", "producer", finalizeName, "slug", m.entry.Slug, "cause", err)
		return false
	}
	return memberStands(m.entry, standFacts{headRead: true, taskHead: head})
}

// takeBatchEntries returns the queue entries one landing batch takes, own first, up to size entries in all.
// The others are the entries of other runs with no outcome that stand, in the order of entries.
// An entry that does not stand is passed over and costs the others nothing.
func takeBatchEntries(own landingqueue.Entry, entries []landingqueue.Entry, size int, stands func(landingqueue.Entry) (bool, error)) ([]landingqueue.Entry, error) {
	taken := []landingqueue.Entry{own}
	for _, entry := range entries {
		if len(taken) >= size {
			break
		}
		if entry.Slug == own.Slug || entry.Outcome != "" {
			continue
		}
		ok, err := stands(entry)
		if err != nil {
			return nil, err
		}
		if ok {
			taken = append(taken, entry)
		}
	}
	return taken, nil
}

// takeBatch returns the runs one landing batch takes, the caller's own first.
// The others are the queued runs with no outcome that still stand, in join order, up to landing.batch_max runs in all.
// A run whose seams cannot be built is skipped.
// It returns none for a run with no queue entry.
func (fz *Finalize) takeBatch(ctx context.Context) ([]batchMember, error) {
	own, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: read the queue entry: %w", finalizeName, err)
	}
	if !found {
		return nil, nil
	}
	entries, err := fz.deps.Queue.Entries()
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: read the landing queue: %w", finalizeName, err)
	}
	standing := map[string]batchMember{}
	stands := func(entry landingqueue.Entry) (bool, error) {
		if err := cancelErr(ctx, finalizeName); err != nil {
			return false, err
		}
		member, ok := fz.queuedMember(entry)
		if ok {
			standing[entry.Slug] = member
		}
		return ok, nil
	}
	taken, err := takeBatchEntries(own, entries, fz.deps.Config.BatchSize(), stands)
	if err != nil {
		return nil, err
	}
	if err := cancelErr(ctx, finalizeName); err != nil {
		return nil, err
	}
	members := []batchMember{{entry: own, deps: fz.deps}}
	for _, entry := range taken[1:] {
		members = append(members, standing[entry.Slug])
	}
	return members, nil
}

// queuedMember returns the queued run of entry with its own seams, and whether that run still stands.
// A run whose owner is gone or whose seams cannot be built does not stand.
func (fz *Finalize) queuedMember(entry landingqueue.Entry) (batchMember, bool) {
	if !fz.deps.Queue.Live(entry) {
		return batchMember{}, false
	}
	deps, err := fz.deps.MemberDeps(entry.Pair)
	if err != nil {
		logger.Warn("landingshed: a queued run's seams cannot be built, so it is passed over", "producer", finalizeName, "slug", entry.Slug, "cause", err)
		return batchMember{}, false
	}
	member := batchMember{entry: entry, deps: deps}
	return member, member.stands(fz.deps.Queue)
}

// chainBisection narrows a chain of landing commits down to the first commit whose prefix fails the batch gate.
// The whole chain has already failed that gate.
// It holds the longest prefix known to pass and the shortest known to fail, as lengths.
// The empty prefix counts as passing and the whole chain as failing.
type chainBisection struct {
	passing, failing int
	// leaderFirst makes the chain's first commit, the leader's own, the first suspect.
	leaderFirst bool
}

// newChainBisection starts the bisection of a failed chain of the given number of landing commits.
// With leaderFirst the chain's first commit is the first suspect.
func newChainBisection(commits int, leaderFirst bool) chainBisection {
	return chainBisection{failing: commits, leaderFirst: leaderFirst}
}

// next returns the length of the prefix to gate next, halfway between the passing and the failing one.
// A bisection whose leader is the first suspect gates the prefix of length one first.
// It reports false once those two are adjacent, when the commit that ends the failing prefix is the culprit.
func (b chainBisection) next() (int, bool) {
	if b.failing-b.passing <= 1 {
		return 0, false
	}
	if b.leaderFirst && b.passing == 0 {
		return 1, true
	}
	return (b.passing + b.failing) / 2, true
}

// record takes the gate's verdict on the prefix of length prefix.
func (b *chainBisection) record(prefix int, passed bool) {
	if passed {
		b.passing = prefix
	} else {
		b.failing = prefix
	}
}

// culprit returns the index in the chain of the commit whose run fails the gate.
func (b chainBisection) culprit() int {
	return b.failing - 1
}

// landable returns the length of the prefix that passed the gate, whose runs may land.
// The runs from the culprit on are left out.
func (b chainBisection) landable() int {
	return b.passing
}

// leadFacts is what has been read about a run to decide whether it may lead a batch before its fixer record is read.
// A field not yet read holds its zero value.
type leadFacts struct {
	action queueAction
	// memberSeams marks that the seams to build the other runs' seams are wired.
	memberSeams bool
	lockHeld    bool
	// landsAtOnce marks a landing that takes a pull request.
	landsAtOnce bool
	// dropsBeamRecord marks a landing that drops a pull request.
	dropsBeamRecord bool
	// preVerifyStands marks that this pass's pre-verify still stands, so the run may land alone on that pass.
	preVerifyStands bool
	// othersWait marks another live run with no outcome in the queue, which a landing alone would leave to gate again.
	othersWait bool
}

// mayLead reports whether the facts leave the run able to lead a batch.
// Only a run with a queue entry that has no outcome or has failed leads one.
// It needs the member seams and the parent lock, and leads for no landing that takes or drops a pull request.
// A run whose pre-verify still stands leads one only while another run waits in the queue.
func (f leadFacts) mayLead() bool {
	if f.action != queueLead && f.action != queueAlone {
		return false
	}
	return f.memberSeams && f.lockHeld && !f.landsAtOnce && !f.dropsBeamRecord && (!f.preVerifyStands || f.othersWait)
}

// leadDecision is whether a run that may lead a batch does, and whether its queue outcome is cleared for it.
type leadDecision struct {
	leads         bool
	clearsOutcome bool
}

// decideLead decides whether a run that may lead a batch does, from its queue action and its fixer record.
// A run with no fixer change in its current Finalize entry leads when its entry has no outcome.
// A run with a fixer change leads only when this pass's pre-verify judged it at the task head.
// Its outcome is then cleared.
func decideLead(action queueAction, fixerChange, judgedAtTaskHead bool) leadDecision {
	if !fixerChange {
		return leadDecision{leads: action == queueLead}
	}
	return leadDecision{leads: judgedAtTaskHead, clearsOutcome: judgedAtTaskHead}
}

// leadsBatch reports whether the run, holding the parent lock, leads a batch of the queued runs.
// A run whose entry has no outcome leads one when its current Finalize entry holds no fixer change.
// A run whose current Finalize entry holds a fixer change leads one only when this pass's pre-verify passed
// at the task head, and its queue entry then has its outcome cleared.
// No run leads with no member seams or no lock held, nor for a landing that takes or drops a pull request.
// A run whose pre-verify still stands leads one only while another live run with no outcome waits in the queue,
// so its landing never leaves that run to merge and gate again.
func (fz *Finalize) leadsBatch(action queueAction, landing prLanding, parent parentMerger) (bool, error) {
	facts := leadFacts{
		action:          action,
		memberSeams:     fz.deps.MemberDeps != nil,
		lockHeld:        fz.lockHeld,
		landsAtOnce:     landing.atOnce,
		dropsBeamRecord: landing.dropBeamRecord,
	}
	if !facts.mayLead() {
		return false, nil
	}
	facts.preVerifyStands = fz.preVerifiedStands(parent)
	if facts.preVerifyStands {
		var err error
		if facts.othersWait, err = fz.othersQueued(); err != nil {
			return false, err
		}
	}
	if !facts.mayLead() {
		return false, nil
	}
	changed, err := fz.holdsFixerChange()
	if err != nil {
		return false, err
	}
	judged := false
	if changed {
		if judged, err = fz.preVerifiedAtTaskHead(); err != nil {
			return false, err
		}
	}
	decision := decideLead(action, changed, judged)
	if decision.clearsOutcome {
		if err := fz.deps.Queue.SetOutcome(fz.deps.Slug, "", ""); err != nil {
			return false, fmt.Errorf("landingshed: %s: clear the queue outcome of a run whose fixer change a gate pass judged: %w", finalizeName, err)
		}
		logger.Info("landingshed: the run's fixer change passed its pre-verify, so it leads a batch with its commit as the first suspect", "producer", finalizeName, "head", fz.preVerified.taskHead)
	}
	return decision.leads, nil
}

// chainFacts is which runs of a built landing chain the chain left out, by slug.
type chainFacts struct {
	// conflicted are the runs whose work does not merge onto the chain.
	conflicted []string
	// held are the runs whose work the chain's base already holds.
	held []string
}

// chainLeaderFate is what a built chain leaves the leading run.
type chainLeaderFate int

const (
	// chainLeaderLeads is a leader the chain holds, which goes on to gate it.
	chainLeaderLeads chainLeaderFate = iota
	// chainLeaderConflicted is a leader whose work does not merge onto the chain, so it has no chain to lead.
	chainLeaderConflicted
	// chainLeaderHeld is a leader whose work the base already holds, so it lands as a held run.
	chainLeaderHeld
)

// leaderFate returns what the chain leaves the leading run named leader.
func (c chainFacts) leaderFate(leader string) chainLeaderFate {
	switch {
	case slices.Contains(c.conflicted, leader):
		return chainLeaderConflicted
	case slices.Contains(c.held, leader):
		return chainLeaderHeld
	}
	return chainLeaderLeads
}

// memberFate reports what the batch does with the run slug the chain left out:
// whether it gets the conflict outcome, and whether the next build of the chain drops it.
func (c chainFacts) memberFate(slug string) (setsConflict, leftOut bool) {
	setsConflict = slices.Contains(c.conflicted, slug)
	return setsConflict, setsConflict || slices.Contains(c.held, slug)
}

// batchStep is what the batch does once a bisection of a failed chain has returned.
type batchStep int

const (
	// batchStepGiveUp gives up the batch, and the leader lands alone.
	batchStepGiveUp batchStep = iota
	// batchStepEnd ends the call with the bisection's ending.
	batchStepEnd
	// batchStepRebuild builds the chain again, for a bisection that moved nothing.
	batchStepRebuild
)

// stepAfterBisection picks the step after a bisection.
func stepAfterBisection(givenUp, ended, lockFreed bool) batchStep {
	switch {
	case givenUp:
		return batchStepGiveUp
	case ended || lockFreed:
		return batchStepEnd
	}
	return batchStepRebuild
}

// mayBuildChain reports whether a leader may build its batch's chain again after builds earlier builds.
// The first build is followed by at most batchSize rebuilds, each for a run left out or a parent that moved,
// so a parent that moves at every gate gives the batch up and the leader lands alone.
func mayBuildChain(builds, batchSize int) bool {
	return builds <= batchSize
}

// markRecords returns the records commit a batch's move mark holds for a run:
// the one read for the landing, or the one the run's queue entry names when that read failed.
func markRecords(read string, readFailed bool, entryRecords string) string {
	if readFailed {
		return entryRecords
	}
	return read
}

// freeLeaderLock frees the parent lock a leading run holds, for a pass that lands nothing.
// A run whose attempt record holds a fixer change first gets its failed outcome back,
// so no other leader takes the unjudged change into a batch while the lock is free.
// It returns nil once the lock is freed, or a non-nil ending with the lock still held.
func (fz *Finalize) freeLeaderLock(ctx context.Context) *ending {
	changed, err := fz.holdsFixerChange()
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if changed {
		if end := fz.keepOutOfBatches(ctx); end != nil {
			return end
		}
	}
	fz.freeLock()
	return nil
}

// leadBatch lands members, the caller's own run first, under the parent lock the caller holds,
// as a chain of one landing commit per run on the parent's head, gated as a whole.
// A run whose work does not merge onto the chain gets the conflict outcome, and one whose work it holds is left out.
// A run left out later, or a parent that moved, rebuilds and gates again, at most landing.batch_max times.
// A run whose work fails the gate gets the failed outcome, and the runs before it are landed.
// A chain gate whose call failed with no failed run sets no outcome:
// the same chain is gated again, with the lock held, until a call judges code or a Finalize pause halts the row.
// A gate of the chain or of a prefix of it that fails only on test packages over their time budget, cost baseline
// or test count gives up the batch, and each run then lands alone.
// The gate mark names the batch from before its first chain is built until this returns or the lock is freed,
// so no run of the batch answers a failed gate of its own while the batch may still land it.
// A run that joins while the chain's gate is young stops it; the pass's join state says so, with a false answer.
// It reports whether it settled the pass.
// A false answer leaves the caller to land alone.
// A true one with a nil ending is a pass that freed the lock.
func (fz *Finalize) leadBatch(ctx context.Context, parent parentMerger, members []batchMember, notice string) (bool, *ending) {
	defer fz.removeDetachMarker()
	defer fz.unmarkGate()
	failed := func(what string, err error) (bool, *ending) {
		return true, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	leader := members[0].entry.Slug
	for builds := 0; mayBuildChain(builds, fz.deps.Config.BatchSize()); builds++ {
		members = slices.DeleteFunc(members, func(m batchMember) bool { return m.leftOut })
		// A run that finds no mark gives its entry an outcome before it changes, so the entries are read after the mark.
		fz.markGate(memberSlugs(members), time.Time{})
		var err error
		if members, err = fz.dropDecided(members); err != nil {
			return failed("read the queue entries of the batch", err)
		}
		if len(members) < 2 || members[0].entry.Slug != leader {
			return false, nil
		}
		base, err := parent.HeadSHA()
		if err != nil {
			return failed("read the parent head", err)
		}
		links := make([]fabricengine.ChainLink, len(members))
		for i, m := range members {
			links[i] = fabricengine.ChainLink{Slug: m.entry.Slug, TaskHead: m.entry.TaskHead, Message: m.entry.Message, TrueMerge: m.entry.TrueMerge, MergeTask: m.entry.MergeTask}
		}
		chain, err := fz.deps.BuildChain(base, links)
		if err != nil {
			return failed("build the landing chain", err)
		}
		// The caller's own link leaves it with no chain to lead, and sets no outcome on its entry,
		// but a fixer change it holds is kept out of other batches.
		left := chainFacts{conflicted: chain.Conflicted, held: chain.Held}
		switch left.leaderFate(leader) {
		case chainLeaderConflicted:
			return true, fz.freeLeaderLock(ctx)
		case chainLeaderHeld:
			return true, fz.landHeld(ctx, notice)
		}
		for i := range members {
			slug := members[i].entry.Slug
			setsConflict, leftOut := left.memberFate(slug)
			if setsConflict {
				if err := fz.deps.Queue.SetOutcome(slug, landingqueue.OutcomeConflict, ""); err != nil {
					return failed("set the conflict outcome of "+slug, err)
				}
			}
			members[i].leftOut = members[i].leftOut || leftOut
		}
		if len(chain.Commits) < 2 {
			return false, nil
		}

		gated := fz.narrowBatchToChain(chain)
		tip := chain.Commits[len(chain.Commits)-1].Commit
		var result verifytree.Result
		var reason string
		var chainFailures gateFailures
		end := fz.gateUntilJudged(ctx, gated, func() (verifytree.Result, string, *ending) {
			var end *ending
			result, reason, chainFailures, end = fz.gateChainCommit(ctx, tip, testsProbe{})
			return result, reason, end
		})
		if end != nil {
			return true, end
		}
		if fz.join.joined {
			return false, nil
		}
		switch judgeBatchGate(result, reason) {
		case batchGateUnjudged:
			return true, landingHalt(ctx, finalizeName, gateHaltKind(result), reason)
		case batchGateBudgetOnly:
			logBatchGivenUp(result)
			return false, nil
		case batchGateBlames:
			end, givenUp := fz.bisectBatch(ctx, parent, base, chain.Commits, members, result, chainFailures, notice)
			// A bisection that ends nothing and freed no lock moved nothing, so the chain is built again.
			switch stepAfterBisection(givenUp, end != nil, fz.lockFreed) {
			case batchStepGiveUp:
				return false, nil
			case batchStepEnd:
				return true, end
			}
			continue
		}
		landed, end := fz.landPrefix(ctx, parent, base, chain.Commits, members, notice)
		if landed || end != nil {
			return true, end
		}
	}
	logger.Info("landingshed: the batch was rebuilt as often as it may be, so the run lands alone", "producer", finalizeName)
	return false, nil
}

// bisectBatch finds the run that fails the batch gate in chain, whose whole failed with failed.
// chainFailures names what the chain's gate failed before any rerun, when that gate ran its failed tests once more,
// and is zero otherwise.
// The run whose commit first fails gets the failed outcome with that commit, and the runs after it get none.
// The runs before it are landed.
// A failing run that is the caller's own lands nothing, and goes on to its fixer.
// When the parent fails the same tests with no run on it, no run is blamed or gets an outcome, and the row halts.
// A nil ending with no lock freed is a prefix that was not landed, whose chain must be built again.
// The runs from the failing one on are marked left out.
// A prefix failing only on test packages over time budget, cost baseline or test count gives up the batch, landing none.
// givenUp reports that.
// A prefix whose call failed with no failed run is gated again under the lock.
// That goes on until a call judges code or a pause that names Finalize halts the row.
// A leader that holds a fixer change is the first suspect.
func (fz *Finalize) bisectBatch(ctx context.Context, parent parentMerger, base string, chain []fabricengine.ChainCommit, members []batchMember, failed verifytree.Result, chainFailures gateFailures, notice string) (end *ending, givenUp bool) {
	suspect, err := fz.holdsFixerChange()
	if err != nil {
		return fail(ctx, finalizeName, err), false
	}
	bisection := newChainBisection(len(chain), suspect)
	probe := failedTestsProbe(finalizeName, failed, chainFailures)
	probe.firstRun = chainFailures
	// failedFirst is what the first run behind failed reported, kept beside it.
	failedFirst := chainFailures
	for prefix, more := bisection.next(); more; prefix, more = bisection.next() {
		var result verifytree.Result
		var reason string
		var firstRun gateFailures
		// No prefix gate is watched: a run that joined would stop it before it has a verdict to bisect by.
		end := fz.gateUntilJudged(ctx, nil, func() (verifytree.Result, string, *ending) {
			var end *ending
			result, reason, firstRun, end = fz.gateChainCommit(ctx, chain[prefix-1].Commit, probe)
			return result, reason, end
		})
		if end != nil {
			return end, false
		}
		switch judgeBatchGate(result, reason) {
		case batchGatePassed:
			bisection.record(prefix, true)
		case batchGateUnjudged:
			return landingHalt(ctx, finalizeName, gateHaltKind(result), reason), false
		case batchGateBudgetOnly:
			logBatchGivenUp(result)
			return nil, true
		case batchGateBlames:
			bisection.record(prefix, false)
			failed, failedFirst = result, firstRun
		}
	}

	passing := bisection.landable()
	culprit := chain[bisection.culprit()]
	// Any other culprit follows a prefix that passed, so the parent under that prefix does not have the failure.
	if passing == 0 {
		if end := fz.parentFailure(ctx, base, failed, failedFirst); end != nil {
			return end, false
		}
	}
	if err := fz.deps.Queue.SetOutcome(culprit.Slug, landingqueue.OutcomeFailed, culprit.Commit); err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: set the failed outcome of %s: %w", finalizeName, culprit.Slug, err)), false
	}
	logger.Warn("landingshed: the batch gate fails on a run's work", "producer", finalizeName, "slug", culprit.Slug, "commit", culprit.Commit, "log", failed.Log)
	for _, link := range chain[passing:] {
		for i := range members {
			if members[i].entry.Slug == link.Slug {
				members[i].leftOut = true
			}
		}
	}
	// The mark stops naming the runs left out, which the batch will not land.
	if passing == 0 {
		fz.unmarkGate()
		fz.removeDetachMarker()
		return fz.failAsCulprit(ctx, base, failed), false
	}
	fz.markGate(chainSlugs(chain[:passing]), time.Time{})
	_, end = fz.landPrefix(ctx, parent, base, chain[:passing], members, notice)
	return end, false
}

// logBatchGivenUp logs that the batch gate gives up the batch on a budget-only result.
// A budget is judged over one run's own touched set, so the chain's result blames no run.
func logBatchGivenUp(result verifytree.Result) {
	logger.Info("landingshed: the batch gate's only failures are test packages over their time budget, cost baseline or test count,so the batch is given up and each run lands alone", "producer", finalizeName, "packages", result.BudgetFindings, "log", result.Log)
}

// failAsCulprit takes a run whose own work fails the batch gate on base to its fixer, without gating again.
// It merges base into the task worktree under the lock, which gives the tree that failed,
// and records result as the landing failure.
// The run is then treated as after a failing gate.
// It returns nil when the fixer's change was let through, or when the run first merges a parent that has moved.
func (fz *Finalize) failAsCulprit(ctx context.Context, base string, result verifytree.Result) *ending {
	if end := fz.mergeParent(ctx, base); end != nil {
		return end
	}
	fz.gate.recordFailure(result)
	rec, reason, err := fz.readAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName))
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if reason != "" {
		return landingHalt(ctx, finalizeName, HaltAttemptRecord, reason)
	}
	if rec.Spent >= fz.deps.Config.FinalizeFixAttempts {
		gate := spentGateOf(result, "")
		gate.repairedEarlier = rec.Judged != "" && rec.Spent == rec.JudgedSpent
		return fz.endSpent(ctx, rec, gate)
	}
	return fz.fixFailure(ctx, rec, verifytree.Result{}, gateFailures{})
}

// gateChainCommit runs the batch gate over commit, checked out with a detached HEAD in the caller's task worktree.
// When probe holds a run of failed tests alone, that run's result and reason stand for the gate's,
// and the whole gate does not run, if its failure report names a probed test again,
// or if it passes and probe covers the gate it stands in for.
// A run that joins while a watched gate is young stops it, and it then returns no verdict.
// It leaves the detach marker standing, with the worktree back on the task branch.
// It returns the gate's result and the reason it failed, empty for a pass.
// When the gate ran its failed tests once more, firstRun names what its first run failed.
// It is what probe holds as its first run when the probe's result stands for the gate's, and is zero otherwise.
// A non-nil ending ends the call.
func (fz *Finalize) gateChainCommit(ctx context.Context, commit string, probe testsProbe) (result verifytree.Result, reason string, firstRun gateFailures, end *ending) {
	end = fz.atCommit(ctx, commit, func(gate verifyGate) *ending {
		if probe.call != "" {
			probed, again, err := gate.repeatsFailure(ctx, finalizeName, probe)
			if err != nil {
				return fail(ctx, finalizeName, err)
			}
			if len(again) > 0 {
				logger.Info("landingshed: the chain's failed tests fail again at this commit, so its whole batch gate does not run", "producer", finalizeName, "commit", commit, "log", probed.Log)
				result, firstRun = probed, probe.firstRun
				if reason, err = gate.verdict(probed, "landing gate", finalizeName, fz.deps.ParentBranch); err != nil {
					return fail(ctx, finalizeName, err)
				}
				return nil
			}
			if probe.coversGate && (probed.Status == verifytree.StatusPassed || probed.Status == verifytree.StatusSkipped) {
				logger.Info("landingshed: the chain's failed tests pass at this commit, and the chain's whole gate passed every other test, so its whole batch gate does not run", "producer", finalizeName, "commit", commit, "log", probed.Log)
				result = probed
				return nil
			}
		}
		gate.onRerun = func(failures gateFailures) { firstRun = failures }
		gate.onFlakyPass = func(pass flakyPass) {
			for _, failure := range pass.failures {
				logger.Warn("landingshed: a failure of the batch gate did not repeat", "producer", finalizeName, "commit", commit, "failure", failure, "log", pass.log)
			}
		}
		var err error
		if fz.gateWatched(ctx, func(gateCtx context.Context) error {
			reason, _, result, err = gate.checkResult(gateCtx, finalizeName, fz.deps.ParentBranch)
			return err
		}) {
			reason, firstRun = "", gateFailures{}
			return nil
		}
		if err != nil {
			return fail(ctx, finalizeName, err)
		}
		return nil
	})
	return result, reason, firstRun, end
}

// atCommit calls use with commit checked out, with a detached HEAD, in the caller's task worktree.
// The gate it hands over is the batch gate, which writes no failure record.
// The worktree is clean before the first run, so what a run of that gate changes in tracked files is discarded after it.
// A verify call that finds the tree dirty is made again when that discard leaves the tree clean.
// A pass of that gate, bar an uncarried one, is remembered for the life of the process,
// and a later call of the same command on the same tree is skipped while the gate config allows it.
// It puts the worktree back on the task branch on every way out.
// It writes the detach marker and leaves it standing.
// It returns use's ending, or the one of a worktree that could not be moved or put back.
func (fz *Finalize) atCommit(ctx context.Context, commit string, use func(gate verifyGate) *ending) (end *ending) {
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	if err := fz.deps.Detach.WriteMarker(); err != nil {
		return failed("write the detach marker", err)
	}
	left, err := fz.deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	leftovers := newMergeLeftovers(fz.deps)
	if err := leftovers.keepBase(finalizeName, left); err != nil {
		return &ending{err: err}
	}

	defer func() {
		// The base file is only an aid to the cleanup, so a failed write of it never stops the restore.
		keepErr := leftovers.keepBase(finalizeName, commit)
		if err := fz.deps.Detach.Restore(); err != nil {
			dirty, dirtyErr := fz.gate.dirtyPaths(finalizeName, "after the gate of a detached commit")
			if dirtyErr != nil {
				logger.Warn("landingshed: read the dirty paths after a failed restore failed", "producer", finalizeName, "cause", dirtyErr)
			}
			end = halt(ctx, finalizeName, fmt.Sprintf("the task worktree could not be put back on its branch from the detached commit %s: %v; dirty paths: %s; way forward: clean them in the task worktree, then `lym loom resume`", commit, err, dirtyPathList(dirty)))
			return
		}
		if keepErr != nil {
			end = &ending{err: keepErr}
			return
		}
		if restored := fz.removeLeftovers(ctx); restored != nil {
			end = restored
			return
		}
		cleanReason, err := fz.gate.clean(finalizeName, "after the gate of a detached commit")
		if cleaned := gateEnding(ctx, finalizeName, cleanReason, err); cleaned != nil {
			end = cleaned
		}
	}()

	if err := fz.deps.Detach.Checkout(commit); err != nil {
		return failed("check out "+commit, err)
	}
	if end := fz.removeLeftovers(ctx); end != nil {
		return end
	}
	cleanReason, err := fz.gate.clean(finalizeName, "at the detached commit")
	if end := gateEnding(ctx, finalizeName, cleanReason, err); end != nil {
		return end
	}
	gate := newBatchGate(fz.deps)
	// The batch gate runs its calls through the landing gate's verify, so a test that fakes that verify fakes both.
	if fz.gate.verify != nil {
		gate.verify = fz.gate.verify
	}
	gate.verify = fz.batchVerify(commit, gate.verify)
	return use(gate)
}

// batchPass identifies a pass of the batch gate.
// It holds the tree the gate passed on, the command and the fingerprint of what the gate config declared for it.
type batchPass struct {
	tree, command, fingerprint string
}

// batchVerify wraps verify for the batch gate over commit, checked out in the detached task worktree.
// The returned call discards what a run changed in tracked files.
// It answers a skip for a pass it remembers on the tree of commit, and remembers no uncarried pass.
func (fz *Finalize) batchVerify(commit string, verify verifyFunc) verifyFunc {
	return func(ctx context.Context, p verifytree.Paths, site verifytree.Site, command string) (verifytree.Result, error) {
		fingerprint, reuses := gateFingerprint(site, command)
		if reuses {
			tree, err := fz.rememberedTree(commit, command, fingerprint)
			if err != nil {
				return verifytree.Result{}, err
			}
			if tree != "" {
				return verifytree.Result{Status: verifytree.StatusSkipped, Tree: tree}, nil
			}
		}
		for {
			result, err := verify(ctx, p, site, command)
			if err := errors.Join(err, fz.discardGateChanges(commit)); err != nil {
				return result, err
			}
			if result.Status == verifytree.StatusPassed && !result.Uncarried {
				if fz.batchPasses == nil {
					fz.batchPasses = map[batchPass]bool{}
				}
				fz.batchPasses[batchPass{tree: result.Tree, command: command, fingerprint: fingerprint}] = true
			}
			if result.Status != verifytree.StatusDirty {
				return result, nil
			}
			// A pause can stop the command inside one verify call, which then finds the stopped command's own changes.
			// A change the discard cannot put back keeps the dirty result.
			left, err := fz.gate.dirtyPaths(finalizeName, "after the batch gate's changes were discarded")
			if err != nil || len(left) > 0 {
				return result, err
			}
		}
	}
}

// gateFingerprint returns the fingerprint of what site's gate config declares for command.
// The bool reports whether an earlier pass with that fingerprint may stand for a run.
// A site told no config answers an empty fingerprint that may be reused.
// A config that does not load allows no reuse.
func gateFingerprint(site verifytree.Site, command string) (fingerprint string, reuses bool) {
	if site.GateConfig == nil {
		return "", true
	}
	cfg, err := site.GateConfig()
	if err != nil {
		logger.Warn("landingshed: could not read the gate config, so the batch gate runs", "producer", finalizeName, "command", command, "cause", err)
		return "", false
	}
	return cfg.VerifyFingerprint(command)
}

// rememberedTree returns the tree of commit when a skip may stand for a run of command with fingerprint there.
// That takes a remembered pass on that tree and a clean worktree.
// It returns "" otherwise.
func (fz *Finalize) rememberedTree(commit, command, fingerprint string) (string, error) {
	if len(fz.batchPasses) == 0 || fz.deps.Detach.Tree == nil {
		return "", nil
	}
	tree, err := fz.deps.Detach.Tree(commit)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the tree of %s: %w", finalizeName, commit, err)
	}
	if !fz.batchPasses[batchPass{tree: tree, command: command, fingerprint: fingerprint}] {
		return "", nil
	}
	dirty, err := fz.gate.dirtyPaths(finalizeName, "before the batch gate is skipped")
	if err != nil || len(dirty) > 0 {
		return "", err
	}
	return tree, nil
}

// discardGateChanges puts back the tracked files that a gate run over commit changed in the detached task worktree.
func (fz *Finalize) discardGateChanges(commit string) error {
	discarded, err := fz.deps.Detach.Discard()
	if err != nil {
		return fmt.Errorf("landingshed: %s: discard what the batch gate changed in tracked files: %w", finalizeName, err)
	}
	if len(discarded) > 0 {
		logger.Info("landingshed: discarded what the batch gate changed in tracked files", "producer", finalizeName, "commit", commit, "paths", listShown(discarded))
	}
	return nil
}

// removeDetachMarker removes the detach marker once the task worktree is back on a branch.
// A worktree still detached keeps it, so the resume that follows can restore it.
// A failure is logged.
func (fz *Finalize) removeDetachMarker() {
	if fz.deps.Detach.RemoveMarker == nil {
		return
	}
	if fz.deps.DetachState != nil {
		state, err := fz.deps.DetachState()
		if err != nil {
			logger.Warn("landingshed: read whether the task worktree is detached failed, so the detach marker stays", "producer", finalizeName, "cause", err)
			return
		}
		if state.Detached {
			return
		}
	}
	if err := fz.deps.Detach.RemoveMarker(); err != nil {
		logger.Warn("landingshed: remove the detach marker failed", "producer", finalizeName, "cause", err)
	}
}

// landPrefix moves the parent from base onto the last commit of prefix and records the landing of each of its runs.
// The first commit of prefix is the caller's own, and members holds the runs of every commit.
// It marks a run that no longer lands left out.
// It reports false with a nil ending when it moved nothing and the chain must be built again:
// for a run left out and for a parent that moved from base.
// A true answer with a nil ending freed the lock for a hold on the caller's own landing.
// Any other true answer, or a non-nil ending, ends the call with that ending.
func (fz *Finalize) landPrefix(ctx context.Context, parent parentMerger, base string, prefix []fabricengine.ChainCommit, members []batchMember, notice string) (bool, *ending) {
	failed := func(what string, err error) (bool, *ending) {
		return true, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	if end := fz.ownerChecks(ctx, false); end != nil {
		return true, end
	}
	if end := fz.recheckLock(ctx); end != nil {
		return true, end
	}

	index := make([]int, len(prefix))
	for i, link := range prefix {
		index[i] = slices.IndexFunc(members, func(m batchMember) bool { return m.entry.Slug == link.Slug })
	}
	for _, at := range index[1:] {
		ok, err := fz.judgeMember(ctx, members[at])
		if err != nil {
			if cerr := cancelErr(ctx, finalizeName); cerr != nil {
				return true, &ending{err: cerr}
			}
			logger.Warn("landingshed: a queued run could not be judged, so the batch leaves it out", "producer", finalizeName, "slug", members[at].entry.Slug, "cause", err)
		}
		if !ok {
			members[at].leftOut = true
		}
	}
	leftOut := false
	for i, at := range index {
		if i == 0 {
			if !members[at].atEntryHead() {
				members[at].leftOut = true
			}
		} else if !members[at].leftOut && !members[at].stands(fz.deps.Queue) {
			members[at].leftOut = true
		}
		leftOut = leftOut || members[at].leftOut
	}
	if leftOut {
		return false, nil
	}

	// A sibling run's uncommitted status record would trip the guard of the move below.
	if end := fz.commitParentRecords(ctx); end != nil {
		return true, end
	}
	head, err := parent.HeadSHA()
	if err != nil {
		return failed("read the parent head", err)
	}
	if head != base {
		return false, nil
	}
	if stopped, end := fz.stopForHold(ctx); stopped {
		return true, end
	}

	marked := make([]landingqueue.MarkMember, 0, len(prefix))
	for i, link := range prefix {
		member := members[index[i]]
		records, err := member.deps.RecordsHead()
		if err == nil {
			records, err = member.deps.RecordsToHold(records)
		}
		if err != nil {
			logger.Warn("landingshed: read the records commit to hold failed, so the landing holds the one its entry names", "producer", finalizeName, "slug", link.Slug, "cause", err)
		}
		records = markRecords(records, err != nil, member.entry.RecordsHead)
		marked = append(marked, landingqueue.MarkMember{Slug: link.Slug, Commit: link.Commit, TaskHead: member.entry.TaskHead, Records: records})
	}
	fz.removeDetachMarker()
	tip := prefix[len(prefix)-1].Commit
	moved, end, err := fz.moveParent(ctx, parent, base, tip, marked)
	if !moved {
		fz.removeMoveMark()
	}
	var guardErr *fabricengine.MergeGuardError
	switch {
	case errors.As(err, &guardErr):
		return true, stuck(ctx, finalizeName, fz.dirtyParentReason(guardErr))
	case err != nil:
		return failed("move the parent onto the chain", err)
	case !moved:
		return end != nil, end
	}

	// A hub with pushes skipped records no landing: each run's own call commits its records and marks its task done.
	ledger := decideHandOff(fz.deps.PushSkipped, true).ledger
	for _, member := range marked {
		if ledger {
			if err := fz.deps.WriteLedgerLanding(member.Slug, member.Commit, member.Records); err != nil {
				return failed("write the landing of "+member.Slug, err)
			}
		}
		if err := fz.deps.Queue.SetLanded(member.Slug, member.TaskHead, member.Commit); err != nil {
			return failed("set the landed outcome of "+member.Slug, err)
		}
	}
	fz.removeMoveMark()

	own := prefix[0].Commit
	diffBase, err := fz.deps.FirstParent(own)
	if err != nil {
		logger.Warn("landingshed: read the first parent of the landing commit failed", "producer", finalizeName, "cause", err)
		diffBase = ""
	}
	batch := landedBatch{tip: tip, slugs: chainSlugs(prefix)}
	return true, fz.finishLanding(ctx, landedWork{made: own, head: own, judged: diffBase, batch: batch}, notice)
}
