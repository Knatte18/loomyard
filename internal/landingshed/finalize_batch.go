// finalize_batch.go implements Finalize's lead of a landing batch over the queued runs.
// The leader builds their chain of landing commits and gates it in its own task worktree.
// It lands the chain with one guarded move.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pullrequest"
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
	// headRead marks taskHead as read: the head the run's task branch is at.
	headRead bool
	taskHead string
}

// memberStands reports whether the queued run of entry still stands, from the facts read about it.
// A run does not stand when its owner process is gone or a pause covers it.
// It does not stand either when its task branch is off the head its entry names.
func memberStands(entry landingqueue.Entry, facts standFacts) bool {
	if facts.gone || facts.paused {
		return false
	}
	return !facts.headRead || facts.taskHead == entry.TaskHead
}

// stands reports whether the run's owner process lives, no pause covers it and its task branch is where its entry says.
// The reads end at the first fact that leaves the run out.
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
	return m.atEntryHead()
}

// atEntryHead reports whether the run's task branch is at the head its entry names; a failed read answers false.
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
// stands is asked of each such entry in turn until the batch is full;
// one that does not stand is passed over and costs the others nothing.
// An error from stands is returned.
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
	memberDeps := map[string]Deps{}
	stands := func(entry landingqueue.Entry) (bool, error) {
		if err := cancelErr(ctx, finalizeName); err != nil {
			return false, err
		}
		// A run whose owner is gone has seams not worth building.
		if !fz.deps.Queue.Live(entry) {
			return false, nil
		}
		deps, err := fz.deps.MemberDeps(entry.Pair)
		if err != nil {
			logger.Warn("landingshed: a queued run's seams cannot be built, so the batch skips it", "producer", finalizeName, "slug", entry.Slug, "cause", err)
			return false, nil
		}
		if !(batchMember{entry: entry, deps: deps}).stands(fz.deps.Queue) {
			return false, nil
		}
		memberDeps[entry.Slug] = deps
		return true, nil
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
		members = append(members, batchMember{entry: entry, deps: memberDeps[entry.Slug]})
	}
	return members, nil
}

// prefixVerdictFacts returns the facts of a bisection's choice on the gate verdict v of one prefix.
func prefixVerdictFacts(v batchGateVerdict) landingcore.BisectionFacts {
	return landingcore.BisectionFacts{Passed: v == batchGatePassed, Unjudged: v == batchGateUnjudged, BudgetOnly: v == batchGateBudgetOnly}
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
// With leaderFirst it gates the prefix of the first commit alone before it halves the chain.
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
// A field not yet read holds its zero value, which is never a reason to lead.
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
// A run whose entry holds a fixer change leads one only when this pass's pre-verify passed at the task head.
// That gate pass judged the change, and the run's entry then has its outcome cleared;
// the outcome is restored when the lead frees the lock without landing.
// No run leads with no member seams or no lock held, nor for a landing that takes or drops a pull request.
// A run whose pre-verify still stands leads one only while another live run with no outcome waits in the queue,
// so its landing never leaves that run to merge and gate again; otherwise it lands alone on that pass.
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
		facts.othersWait = fz.othersQueued()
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

// batchStep is what leadBatch does once a bisection of a failed chain has returned.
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
// It reads whether the bisection gave the batch up, whether it ended the call and whether it freed the parent lock.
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
// It returns nil once the lock is freed, or the ending of a failed outcome write with the lock still held.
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

// leadBatch lands members, the caller's own run first, under the parent lock the caller holds.
// It builds a chain of one landing commit per run on the parent's head, gates the chain commit and lands it.
// A run whose work does not merge onto the chain gets the conflict outcome, and one whose work it holds is left out.
// A run left out later, or a parent that moved, rebuilds and gates again, at most landing.batch_max times.
// A failed gate is bisected to the run that fails it.
// A chain gate whose call failed with no failed run blames no run and sets no outcome:
// the leader gates the same chain again under the batch's gate mark, up to `chainGateReruns` more times.
// One that still fails so halts the row, and each run of the batch keeps its place in the queue.
// A gate failing only on test packages over their time budget, cost baseline or test count gives up the batch.
// That holds at the chain and in the bisection.
// Each run then lands alone, and its own Finalize judges its own touched set.
// A run that joins while the chain's gate is young stops it; the pass's join state says so, with a false answer.
// It reports whether it settled the pass.
// A false answer leaves the caller to land alone.
// A true one with a nil ending is a pass that freed the lock.
func (fz *Finalize) leadBatch(ctx context.Context, parent parentMerger, members []batchMember, notice string) (bool, *ending) {
	defer fz.removeDetachMarker()
	failed := func(what string, err error) (bool, *ending) {
		return true, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	leader := members[0].entry.Slug
	for builds := 0; mayBuildChain(builds, fz.deps.Config.BatchSize()); builds++ {
		members = slices.DeleteFunc(members, func(m batchMember) bool { return m.leftOut })
		if len(members) < 2 || members[0].entry.Slug != leader {
			return false, nil
		}
		base, err := parent.HeadSHA()
		if err != nil {
			return failed("read the parent head", err)
		}
		links := make([]fabricengine.ChainLink, len(members))
		for i, m := range members {
			links[i] = fabricengine.ChainLink{Slug: m.entry.Slug, TaskHead: m.entry.TaskHead, Message: m.entry.Message, TrueMerge: m.entry.TrueMerge}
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

		tip, batch := chain.Commits[len(chain.Commits)-1].Commit, chainSlugs(chain.Commits)
		result, reason, chainFailures, end := fz.gateChainCommit(ctx, tip, testsProbe{})
		verdict := judgeBatchGate(result, reason, failedWithNoFailingRun(result))
		// A gate no run failed blames none, so the same chain is gated again under the batch's gate mark.
		for reruns := 0; end == nil && !fz.join.joined && verdict == batchGateNoFailingRun && reruns < chainGateReruns; reruns++ {
			logger.Warn("landingshed: the batch gate failed with no failed run, so the leader gates the same chain again", "producer", finalizeName, "commit", tip, "batch", batch, "log", result.Log)
			if waited := fz.waitToGateChainAgain(ctx); waited != nil {
				return true, waited
			}
			fz.join.watch = batch
			result, reason, chainFailures, end = fz.gateChainCommit(ctx, tip, testsProbe{})
			verdict = judgeBatchGate(result, reason, failedWithNoFailingRun(result))
		}
		if end != nil {
			return true, end
		}
		if fz.join.joined {
			return false, nil
		}
		switch verdict {
		case batchGateNoFailingRun:
			return true, fz.haltNoFailingRun(ctx, noFailingRunReason(batch, result))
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

// bisectBatch finds the run that fails the batch gate by gating prefixes of chain, whose whole failed with failed.
// Each prefix first runs the failed tests of failed alone, when its log names them so they can:
// a prefix where they fail again fails without its whole gate.
// One where they pass passes without it when they are every failure the chain's gate had before any rerun.
// chainFailures names those when that gate ran its failed tests once more.
// That gate then already passed every other test over each prefix's work.
// Otherwise the prefix runs its whole gate.
// The run whose commit first fails gets the failed outcome with that commit, and the runs after it get none.
// The runs before it are landed.
// A failing run that is the caller's own lands nothing, and goes on to its fixer.
// A nil ending with no lock freed is a prefix that was not landed, whose chain must be built again.
// The runs from the failing one on are marked left out.
// A prefix failing only on test packages over time budget, cost baseline or test count gives up the batch, landing none.
// givenUp reports that.
// A prefix whose call failed with no failed run halts the row, landing none and setting no outcome.
// A leader that holds a fixer change is the first suspect, so its own commit is gated alone first.
func (fz *Finalize) bisectBatch(ctx context.Context, parent parentMerger, base string, chain []fabricengine.ChainCommit, members []batchMember, failed verifytree.Result, chainFailures gateFailures, notice string) (end *ending, givenUp bool) {
	suspect, err := fz.holdsFixerChange()
	if err != nil {
		return fail(ctx, finalizeName, err), false
	}
	bisection := newChainBisection(len(chain), suspect)
	probe := failedTestsProbe(finalizeName, failed, chainFailures)
	for prefix, more := bisection.next(); more; prefix, more = bisection.next() {
		result, reason, _, end := fz.gateChainCommit(ctx, chain[prefix-1].Commit, probe)
		if end != nil {
			return end, false
		}
		verdict := judgeBatchGate(result, reason, failedWithNoFailingRun(result))
		if verdict == batchGateNoFailingRun {
			return fz.haltNoFailingRun(ctx, noFailingRunReason(chainSlugs(chain), result)), false
		}
		switch landingcore.BisectionStep(prefixVerdictFacts(verdict)).Action {
		case landingcore.BisectPassed:
			bisection.record(prefix, true)
		case landingcore.BisectHaltUnjudged:
			return landingHalt(ctx, finalizeName, gateHaltKind(result), reason), false
		case landingcore.BisectGiveUp:
			logBatchGivenUp(result)
			return nil, true
		case landingcore.BisectFailed:
			bisection.record(prefix, false)
			failed = result
		}
	}

	passing := bisection.landable()
	culprit := chain[bisection.culprit()]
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
	settled := landingcore.BisectionFacts{Stage: landingcore.BisectionSettled, Passing: passing}
	if landingcore.BisectionStep(settled).Action == landingcore.BisectFailLeader {
		fz.removeDetachMarker()
		return fz.failAsCulprit(ctx, base, failed), false
	}
	_, end = fz.landPrefix(ctx, parent, base, chain[:passing], members, notice)
	return end, false
}

// logBatchGivenUp logs that the batch gate gives up the batch on a budget-only result.
// A budget is judged over one run's own touched set, so the chain's result blames no run.
func logBatchGivenUp(result verifytree.Result) {
	logger.Info("landingshed: the batch gate's only failures are test packages over their time budget, cost baseline or test count,so the batch is given up and each run lands alone", "producer", finalizeName, "packages", result.BudgetFindings, "log", result.Log)
}

// failAsCulprit takes a run whose own work fails the batch gate on base to its fixer, without gating again.
// It merges base into the task worktree under the lock, which gives the tree that failed.
// It then writes the landing failure record from result and runs the fixer as after a failing gate.
// It returns nil when the fixer's change was let through.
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
	if rec, err = fz.rebaseAfterParentMerge(rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	culprit := landingcore.BisectionFacts{Stage: landingcore.BisectionCulprit, Spent: rec.Spent, FixAttempts: fz.deps.Config.FinalizeFixAttempts}
	if landingcore.BisectionStep(culprit).Action == landingcore.BisectEndSpent {
		gate := spentGateOf(result, "")
		gate.repairedEarlier = landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixGate, Spent: rec.Spent, Cap: fz.deps.Config.FinalizeFixAttempts,
			Judged: rec.Judged != "", ChargedSinceJudged: rec.Spent != rec.JudgedSpent}) == landingcore.FixEndSpentRepaired
		return fz.endSpent(ctx, rec, gate)
	}
	return fz.runFixer(ctx, rec)
}

// gateChainCommit runs the batch gate over commit, checked out with a detached HEAD in the caller's task worktree.
// A probe, a run of failed tests alone, runs first when probe holds one.
// When its failure report names a probed test again, its result and reason stand for the gate's,
// and the whole gate does not run.
// When it passes and probe covers the gate it stands in for, its result stands for the gate's as a pass,
// and the whole gate does not run either.
// Any other probe result, a failure that names no probed test included, leaves the whole gate to run.
// It puts the worktree back on the task branch on every way out.
// A run that joins while a watched gate is young stops it, and it then returns no verdict.
// The detach marker is written before the checkout and left standing.
// It returns the gate's result and the reason it failed, empty for a pass.
// When the gate ran its failed tests once more, firstRun names what its first run failed, and is zero otherwise.
// A non-nil ending ends the call.
// A worktree that cannot be put back is a halting Stuck naming its dirty paths.
func (fz *Finalize) gateChainCommit(ctx context.Context, commit string, probe testsProbe) (result verifytree.Result, reason string, firstRun gateFailures, end *ending) {
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	if err := fz.deps.Detach.WriteMarker(); err != nil {
		return result, "", gateFailures{}, failed("write the detach marker", err)
	}
	left, err := fz.deps.TaskHead()
	if err != nil {
		return result, "", gateFailures{}, failed("read the task head", err)
	}
	if err := fz.keepMergeInBase(left); err != nil {
		return result, "", gateFailures{}, &ending{err: err}
	}

	defer func() {
		// The base file is only an aid to the cleanup, so a failed write of it never stops the restore.
		keepErr := fz.keepMergeInBase(commit)
		if err := fz.deps.Detach.Restore(); err != nil {
			dirty, dirtyErr := fz.gate.dirtyPaths(finalizeName, "after the batch gate")
			if dirtyErr != nil {
				logger.Warn("landingshed: read the dirty paths after a failed restore failed", "producer", finalizeName, "cause", dirtyErr)
			}
			end = halt(ctx, finalizeName, fmt.Sprintf("the task worktree could not be put back on its branch from the chain commit %s: %v; dirty paths: %s; way forward: clean them in the task worktree, then `lym loom resume`", commit, err, dirtyPathList(dirty)))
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
		cleanReason, err := fz.gate.clean(finalizeName, "after the batch gate")
		if cleaned := gateEnding(ctx, finalizeName, cleanReason, err); cleaned != nil {
			end = cleaned
		}
	}()

	if err := fz.deps.Detach.Checkout(commit); err != nil {
		return result, "", gateFailures{}, failed("check the chain commit out", err)
	}
	if end := fz.removeLeftovers(ctx); end != nil {
		return result, "", gateFailures{}, end
	}
	cleanReason, err := fz.gate.clean(finalizeName, "at the chain commit")
	if end := gateEnding(ctx, finalizeName, cleanReason, err); end != nil {
		return result, "", gateFailures{}, end
	}
	gate := newBatchGate(fz.deps)
	// The batch gate runs its calls through the landing gate's verify, so a test that fakes that verify fakes both.
	if fz.gate.verify != nil {
		gate.verify = fz.gate.verify
	}
	if probe.call != "" {
		probed, repeated, err := gate.repeatsFailure(ctx, finalizeName, probe)
		if err != nil {
			return probed, "", gateFailures{}, fail(ctx, finalizeName, err)
		}
		if repeated {
			logger.Info("landingshed: the chain's failed tests fail again at this commit, so its whole batch gate does not run", "producer", finalizeName, "commit", commit, "log", probed.Log)
			reason, err = gate.verdict(probed, "landing gate", finalizeName, fz.deps.ParentBranch)
			if err != nil {
				return probed, "", gateFailures{}, fail(ctx, finalizeName, err)
			}
			return probed, reason, gateFailures{}, nil
		}
		if probe.coversGate && (probed.Status == verifytree.StatusPassed || probed.Status == verifytree.StatusSkipped) {
			logger.Info("landingshed: the chain's failed tests pass at this commit, and the chain's whole gate passed every other test, so its whole batch gate does not run", "producer", finalizeName, "commit", commit, "log", probed.Log)
			return probed, "", gateFailures{}, nil
		}
	}
	gate.onRerun = func(failures gateFailures) { firstRun = failures }
	gate.onFlakyPass = func(pass flakyPass) {
		for _, failure := range pass.failures {
			logger.Warn("landingshed: a failure of the batch gate did not repeat", "producer", finalizeName, "commit", commit, "failure", failure, "log", pass.log)
		}
	}
	if fz.gateWatched(ctx, func(gateCtx context.Context) error {
		reason, _, result, err = gate.checkResult(gateCtx, finalizeName, fz.deps.ParentBranch)
		return err
	}) {
		return result, "", gateFailures{}, nil
	}
	if err != nil {
		return result, "", gateFailures{}, fail(ctx, finalizeName, err)
	}
	return result, reason, firstRun, nil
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

// memberFacts is what has been read about one queued run to decide whether a batch may land it.
// A field not yet read holds its zero value, which is never a reason to leave the run out.
type memberFacts struct {
	slug        string
	fixerChange bool
	// origin is the report of the run's origin reconcile.
	origin          fabriclayout.OriginReport
	parentElsewhere bool
	landBlockers    int
	ownedElsewhere  bool
	needsGitHub     bool
	pullRequest     PullRequestDecision
}

// memberMayLand reports whether a batch may land the run the facts describe.
// It may not land a run that holds a fixer change, or whose origin is unreachable.
// Nor one with an entry that ended, stopped or is owned by another machine, or a task branch behind origin.
// Nor one whose parent or own run another machine owns, whose landing is blocked, or whose landing goes through GitHub.
// A pull request decision that halts leaves the run out too.
func memberMayLand(facts memberFacts) bool {
	if facts.fixerChange || facts.origin.Unreachable {
		return false
	}
	for _, entry := range facts.origin.Entries {
		switch entry.State {
		case fabriclayout.EntryEnded, fabriclayout.EntryStopped, fabriclayout.EntryOwnedElsewhere:
			return false
		}
	}
	// A task branch behind origin would be fast-forwarded by the run's own reconcile first.
	for _, branch := range facts.origin.Branches {
		if branch.Slug == facts.slug && branch.Repo == fabriclayout.RepoCode && branch.State == fabriclayout.BranchFastForward {
			return false
		}
	}
	if facts.parentElsewhere || facts.landBlockers > 0 || facts.ownedElsewhere || facts.needsGitHub {
		return false
	}
	return !facts.pullRequest.Open && facts.pullRequest.Halt == ""
}

// judgeMember reports whether the caller may land member's run, from reads over that run's own seams alone.
// The reads run in a fixed order and end at the first fact that leaves the run out,
// so no later seam is called for such a run.
// A failed read is returned as the error, with false.
func (fz *Finalize) judgeMember(ctx context.Context, member batchMember) (bool, error) {
	deps := member.deps
	run := &Finalize{deps: deps}
	facts := memberFacts{slug: member.entry.Slug}
	reads := []func() error{
		func() (err error) {
			facts.fixerChange, err = run.holdsFixerChange()
			return err
		},
		func() (err error) {
			if deps.Reconcile != nil {
				facts.origin, err = reconcileReport(ctx, finalizeName, deps.Reconcile)
			}
			return err
		},
		func() error {
			if deps.ParentOwner == nil {
				return nil
			}
			parent, err := deps.ParentOwner()
			facts.parentElsewhere = !parent.Here
			return err
		},
		func() error {
			if deps.LandBlockers == nil {
				return nil
			}
			blockers, err := deps.LandBlockers()
			facts.landBlockers = len(blockers)
			return err
		},
		func() (err error) {
			if deps.OwnedElsewhere != nil && !deps.PushSkipped {
				_, _, facts.ownedElsewhere, err = deps.OwnedElsewhere()
			}
			return err
		},
		func() (err error) {
			facts.needsGitHub, err = run.needsGitHubOnDisk()
			return err
		},
		func() (err error) {
			facts.pullRequest, err = run.memberPullRequest(ctx)
			return err
		},
	}
	for _, read := range reads {
		if err := read(); err != nil {
			return false, err
		}
		if !memberMayLand(facts) {
			return false, nil
		}
	}
	return true, nil
}

// memberPullRequest decides whether the run's landing goes through a pull request.
// The decision includes GitHub's rules for the parent branch.
// With no mode seam wired it decides on none.
func (fz *Finalize) memberPullRequest(ctx context.Context) (PullRequestDecision, error) {
	pr := fz.deps.PullRequest
	if pr.Mode == nil {
		return PullRequestDecision{}, nil
	}
	mode, err := pr.Mode()
	if err != nil {
		return PullRequestDecision{}, err
	}
	origin, err := pr.Origin()
	if err != nil {
		return PullRequestDecision{}, err
	}
	hasCommits, err := pr.TaskHasCommits()
	if err != nil {
		return PullRequestDecision{}, err
	}
	_, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return PullRequestDecision{}, err
	}
	beam := NotABeam
	if pr.BeamRecord != nil {
		beam = BeamWithoutPullRequest
	}
	return resolveWithParentRule(ctx, finalizeName, fz.deps, mode, beam, origin, hasCommits, found)
}

// landPrefix moves the parent from base onto the last commit of prefix and records the landing of each of its runs.
// The first commit of prefix is the caller's own, and members holds the runs of every commit.
// It first runs the caller's owner checks and judges the other runs; it marks one that no longer lands left out.
// It reports false with a nil ending when it moved nothing and the chain must be built again:
// for a run left out and for a parent that moved from base.
// A true answer, or a non-nil ending, ends the call with that ending.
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
		member := landingcore.PrefixFacts{Stage: landingcore.PrefixMember, Leader: i == 0, LeftOut: members[at].leftOut}
		switch landingcore.PrefixLanding(member).Action {
		case landingcore.PrefixReadAtHead:
			member.StandsRead, member.Stands = true, members[at].atEntryHead()
		case landingcore.PrefixReadStands:
			member.StandsRead, member.Stands = true, members[at].stands(fz.deps.Queue)
		}
		members[at].leftOut = landingcore.PrefixLanding(member).Action == landingcore.PrefixLeaveOut
		leftOut = leftOut || members[at].leftOut
	}
	if landingcore.PrefixLanding(landingcore.PrefixFacts{Stage: landingcore.PrefixMembers, AnyLeftOut: leftOut}).Action == landingcore.PrefixRebuild {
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
	if landingcore.PrefixLanding(landingcore.PrefixFacts{Stage: landingcore.PrefixHead, Head: head, Base: base}).Action == landingcore.PrefixRebuild {
		return false, nil
	}

	mark := landingqueue.MoveMark{Base: base}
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
		mark.Members = append(mark.Members, landingqueue.MarkMember{Slug: link.Slug, Commit: link.Commit, TaskHead: member.entry.TaskHead, Records: records})
	}
	if err := fz.deps.Queue.WriteMark(mark); err != nil {
		return failed("mark the move", err)
	}
	removeMark := func() {
		if err := fz.deps.Queue.RemoveMark(); err != nil {
			logger.Warn("landingshed: remove the move mark failed; the next holder of the lock finishes it", "producer", finalizeName, "cause", err)
		}
	}
	fz.removeDetachMarker()
	moved, err := parent.MoveCodeTo(base, prefix[len(prefix)-1].Commit)
	var guardErr *fabricengine.MergeGuardError
	refused := errors.As(err, &guardErr)
	move := landingcore.PrefixLanding(landingcore.PrefixFacts{Stage: landingcore.PrefixMove, Refused: refused, Failed: err != nil, Moved: moved}).Action
	if move != landingcore.PrefixProceed {
		removeMark()
	}
	switch move {
	case landingcore.PrefixStuckDirtyParent:
		return true, stuck(ctx, finalizeName, fz.dirtyParentReason(parent, guardErr))
	case landingcore.PrefixFail:
		return failed("move the parent onto the chain", err)
	case landingcore.PrefixRebuild:
		return false, nil
	}

	// A hub with pushes skipped records no landing: each run's own call commits its records and marks its task done.
	handOff := landingcore.PrefixFacts{Stage: landingcore.PrefixLedger, HandOffLedger: decideHandOff(fz.deps.PushSkipped, true).ledger}
	ledger := landingcore.PrefixLanding(handOff).Action == landingcore.PrefixWriteLedger
	for _, member := range mark.Members {
		if ledger {
			if err := fz.deps.WriteLedgerLanding(member.Slug, member.Commit, member.Records); err != nil {
				return failed("write the landing of "+member.Slug, err)
			}
		}
		if err := fz.deps.Queue.SetLanded(member.Slug, member.TaskHead, member.Commit); err != nil {
			return failed("set the landed outcome of "+member.Slug, err)
		}
	}
	removeMark()

	own := prefix[0].Commit
	if err := fz.settleLanding(own); err != nil {
		return true, fz.keptRecordFailure(ctx, "keep the run's own chain commit as the landing commit", err)
	}
	diffBase, err := fz.deps.FirstParent(own)
	if err != nil {
		logger.Warn("landingshed: read the first parent of the landing commit failed", "producer", finalizeName, "cause", err)
		diffBase = ""
	}
	landed := make([]string, len(mark.Members))
	for i, member := range mark.Members {
		landed[i] = member.Slug
	}
	fz.recordLanding(own, diffBase, nil, landed...)
	return true, fz.pushParent(ctx, own, nil, notice)
}
