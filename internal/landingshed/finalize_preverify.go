// finalize_preverify.go implements Finalize's pre-verify.
// While another run holds the parent lock, a run gates its merge with the parent's tip before it waits for that lock,
// so a failure is fixed with no lock held.
// A pass that neither the parent nor the task head outran lands with no gate under the lock.

package landingshed

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// preVerified names the merged tree a pre-verify passed: the task head it gated and the parent tip merged into that head.
// The zero value names no pass.
type preVerified struct {
	taskHead  string
	parentTip string
}

// preVerifyState is what one pass of Finalize knows of its pre-verify.
type preVerifyState struct {
	// preVerified is the merged tree the pass's pre-verify passed, zero when none passed.
	preVerified preVerified
	// preVerifyOvertaken reports that a lock holder's batch landed the run while its pre-verify gated,
	// so the fixer the pre-verify's failure would call was skipped.
	preVerifyOvertaken bool
	// preVerifying reports that the gate running now is the lock-free pre-verify's.
	preVerifying bool
	// preVerifyDropped reports that the pre-verify's gate failed with no failed run, so it judged nothing.
	preVerifyDropped bool
}

// preVerify gates the tree the lock-free merge left in the task worktree while another live run holds the parent lock.
// It runs the landing gate and the merge fixer as the locked pass does, with the same narrowing, and holds no lock.
// Its gate calls therefore take their slots behind every lock holder's,
// and their tier runs go to the farm when they finish there sooner.
// A failure runs the merge fixer at once, and the run's queue entry gets the failed outcome first.
// A gate that failed with no failed run judged no code: it runs no fixer, halts nothing and keeps no pass.
// again is true when the fixer changed the task branch; the caller then runs its passes again from the lock-free merge.
// It is also true when a lock holder's batch landed the run during the gate, which runs no fixer and keeps no pass.
// A pass keeps the task head and the parent tip it gated, which the locked pass may land on.
// It gates nothing when no lock store is wired, or when the lock is free or the run's own.
// Nor does it when the parent holds the run's work or the run's entry is landed at the task head.
// Nor when the holder's batch gates the run or its young gate can still take a run that joins:
// the holder's batch then lands the run with no gate of its own.
// A merge record that names no merged tip gates nothing too.
// A failed read of any of these gates nothing either, and is logged.
// It returns the call's ending when the gate or its fixer ends the call.
func (fz *Finalize) preVerify(ctx context.Context) (end *ending, again bool) {
	fz.preVerified = preVerified{}
	holder, waits := fz.otherLockHolder()
	if !waits {
		return nil, false
	}
	before, err := fz.deps.TaskHead()
	if err != nil {
		logger.Warn("landingshed: could not read the task head, so the run does not pre-verify", "producer", finalizeName, "cause", err)
		return nil, false
	}
	parentTip, gates := fz.preVerifyTip(before)
	if !gates || landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreReadLeader, LeftToLeader: fz.leftToLeader(holder)}) != landingcore.PreGate {
		return nil, false
	}
	logger.Info("landingshed: another run holds the parent lock, so the run gates its merge with the parent before it waits",
		"producer", finalizeName, "holder", holder, "head", before, "parentTip", parentTip)
	fz.preVerifyOvertaken, fz.preVerifying = false, true
	end = fz.gateAndFix(ctx)
	dropped := fz.preVerifyDropped
	fz.preVerifying, fz.preVerifyDropped = false, false
	switch landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreGate, Ended: end != nil, Overtaken: fz.preVerifyOvertaken}) {
	case landingcore.PreEnd:
		return end, false
	case landingcore.PreAgain:
		return nil, true
	}
	if dropped {
		return nil, false
	}
	after, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head after the pre-verify: %w", finalizeName, err)), false
	}
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreReadHeadAfter, HeadUnchanged: after == before}) == landingcore.PreAgain {
		logger.Info("landingshed: the pre-verify's fixer changed the task branch, so the run merges the parent again", "producer", finalizeName, "from", before, "to", after)
		return nil, true
	}
	fz.preVerified = preVerified{taskHead: before, parentTip: parentTip}
	return nil, false
}

// landedWhilePreVerifying reports whether a lock holder's batch landed the run during its pre-verify's gate.
// A fixer or fix review then has nothing to judge: its commits would be dropped behind the landing and an attempt spent.
// It records the answer in preVerifyOvertaken.
// On true it also clears the failed gate's landing failure record, which judges nothing once the run is landed.
// A held lock or no queue answers false, and so does a failed read, which the caller's own read then reports.
func (fz *Finalize) landedWhilePreVerifying() bool {
	start := landingcore.PreVerifyFacts{Last: landingcore.PreStartOvertaken, LockHeld: fz.lockHeld, QueueWired: fz.deps.Queue != nil}
	if landingcore.NextPreVerifyStep(start) != landingcore.PreReadOvertaken {
		return false
	}
	entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	read := landingcore.PreVerifyFacts{Last: landingcore.PreReadOvertaken, EntryReadFailed: err != nil, EntryFound: found, EntryLanded: entry.Outcome == landingqueue.OutcomeLanded}
	if landingcore.NextPreVerifyStep(read) != landingcore.PreOvertaken {
		return false
	}
	logger.Info("landingshed: a batch landed the run while its pre-verify gated, so no fixer runs and the run finishes its landing",
		"producer", finalizeName, "commit", entry.Commit)
	fz.gate.clearFailure()
	fz.preVerifyOvertaken = true
	return true
}

// otherLockHolder returns the slug of the live run other than this one that holds the parent lock, and true.
// It returns false when the lock is free, stale or the run's own, and when no lock store is wired.
// A failed read returns false too, and is logged.
func (fz *Finalize) otherLockHolder() (string, bool) {
	lock := fz.guard.lock
	start := landingcore.PreVerifyFacts{LockWired: lock.Store != nil && lock.Owner != nil}
	if landingcore.NextPreVerifyStep(start) != landingcore.PreReadLocks {
		return "", false
	}
	owner, err := lock.Owner()
	if err != nil {
		logger.Warn("landingshed: could not resolve the parent lock owner, so the run does not pre-verify", "producer", finalizeName, "cause", err)
		return "", false
	}
	entries, err := lock.Store.List()
	if err != nil {
		logger.Warn("landingshed: could not read the parent locks, so the run does not pre-verify", "producer", finalizeName, "cause", err)
		return "", false
	}
	for _, entry := range entries {
		judged := landingcore.PreVerifyFacts{
			Last:          landingcore.PreJudgeLock,
			EntryErrored:  entry.Err != "",
			EntryAlive:    entry.Alive,
			EntryOnParent: entry.Record.Branch == fz.deps.ParentBranch,
			EntrySameRun:  entry.Record.Owner.SameRun(owner),
		}
		if landingcore.NextPreVerifyStep(judged) == landingcore.PreHolder {
			return entry.Record.Owner.Slug, true
		}
	}
	return "", false
}

// preVerifyTip returns the parent tip the lock-free merge brought into the task worktree at head.
// It reports true when that merge is gated.
// A parent that holds the run's work, a queue entry landed at head and a merge record naming no merged tip are not gated.
// A failed read is logged and gates nothing.
func (fz *Finalize) preVerifyTip(head string) (string, bool) {
	skip := func(what string, err error) (string, bool) {
		logger.Warn("landingshed: could not read "+what+", so the run does not pre-verify", "producer", finalizeName, "cause", err)
		return "", false
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return skip("whether the parent holds the run's work", err)
	}
	step := landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreReadHeld, Held: held, QueueWired: fz.deps.Queue != nil})
	if step == landingcore.PreReadEntry {
		entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
		if err != nil {
			return skip("the queue entry", err)
		}
		step = landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{
			Last:          step,
			EntryFound:    found,
			EntryLanded:   entry.Outcome == landingqueue.OutcomeLanded,
			HeadUnchanged: entry.TaskHead == head,
		})
	}
	if step != landingcore.PreReadMergeRecord {
		return "", false
	}
	record, found, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		return skip("the merge record", err)
	}
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: step, MergeFound: found, MergedTip: record.MergedTip}) != landingcore.PreReadLeader {
		return "", false
	}
	return record.MergedTip, true
}

// preVerifiedStands reports whether this pass's pre-verify still judges the landing under the lock:
// the task head is the one it gated, and the parent pair's head is the tip merged into it.
// A failed read reports false, so the locked pass gates as it would with no pre-verify.
func (fz *Finalize) preVerifiedStands(parent parentMerger) bool {
	passed := fz.preVerified.taskHead != ""
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreStartStands, Passed: passed}) != landingcore.PreReadStandsHead {
		return false
	}
	head, err := fz.deps.TaskHead()
	unchanged := err == nil && head == fz.preVerified.taskHead
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreReadStandsHead, HeadUnchanged: unchanged}) != landingcore.PreReadParentHead {
		return false
	}
	parentHead, err := parent.HeadSHA()
	unmoved := err == nil && parentHead == fz.preVerified.parentTip
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreReadParentHead, ParentUnchanged: unmoved}) != landingcore.PreStands {
		return false
	}
	logger.Info("landingshed: the task head and the parent are those the run's pre-verify passed, so it lands on that pass unless other runs wait in the queue",
		"producer", finalizeName, "head", head, "parent", parentHead)
	return true
}

// preVerifiedAtTaskHead reports whether this pass's pre-verify passed at the task head as it stands.
// That gate pass judged every fixer change the head holds.
func (fz *Finalize) preVerifiedAtTaskHead() (bool, error) {
	passed := fz.preVerified.taskHead != ""
	if landingcore.NextPreVerifyStep(landingcore.PreVerifyFacts{Last: landingcore.PreStartAtHead, Passed: passed}) != landingcore.PreReadAtHead {
		return false, nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return false, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
	}
	read := landingcore.PreVerifyFacts{Last: landingcore.PreReadAtHead, HeadUnchanged: head == fz.preVerified.taskHead}
	return landingcore.NextPreVerifyStep(read) == landingcore.PreAtHead, nil
}

// checkGate runs gate over the merged tree and returns its verdict.
// A merge-in that brought no parent commits onto the head this pass's pre-verify passed runs nothing.
// That pass then stands for the gate.
// A run that joins while a watched gate is young stops it, and it then returns no verdict.
func (fz *Finalize) checkGate(ctx context.Context, gate verifyGate) (reason string, halting bool, result verifytree.Result, err error) {
	start := landingcore.PreVerifyFacts{Last: landingcore.PreStartGate, MergedUpToDate: fz.mergedUpToDate, Passed: fz.preVerified.taskHead != ""}
	if landingcore.NextPreVerifyStep(start) == landingcore.PreReadGateHead {
		head, headErr := fz.deps.TaskHead()
		read := landingcore.PreVerifyFacts{Last: landingcore.PreReadGateHead, HeadUnchanged: headErr == nil && head == fz.preVerified.taskHead}
		if landingcore.NextPreVerifyStep(read) == landingcore.PreGatePassed {
			logger.Info("landingshed: the merge-in brought no parent commits onto the head the pre-verify passed, so the gate stands on that pass", "producer", finalizeName, "head", head)
			return "", false, verifytree.Result{}, nil
		}
	}
	if fz.gateWatched(ctx, func(gateCtx context.Context) error {
		reason, halting, result, err = gate.checkResult(gateCtx, finalizeName, fz.deps.ParentBranch)
		return err
	}) {
		return "", false, verifytree.Result{}, nil
	}
	return reason, halting, result, err
}
