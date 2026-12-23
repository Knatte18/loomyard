// finalize_queue.go implements Finalize's part in the landing queue of the parent branch:
// it joins the queue and acts on the run's entry under the parent lock, after the queue upkeep a lock holder makes.
// It also lands a run whose work the parent already holds.

package landingshed

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// queueUpkeep is a write to the whole landing queue that a parent lock holder makes before it acts on its own entry.
type queueUpkeep int

const (
	// upkeepBackstop finishes the records of a move whose mover did not.
	upkeepBackstop queueUpkeep = iota
	// upkeepPrune drops the entries of dead runs that hold no outcome and are not held.
	upkeepPrune
)

// queueUpkeepOrder returns the queue upkeep a parent lock holder makes, in the order it makes it.
// The backstop comes first: it gives the runs a dead mover had landed their landed outcome,
// and the prune drops a dead run's entry only when it holds no outcome and is not held.
func queueUpkeepOrder() []queueUpkeep {
	return []queueUpkeep{upkeepBackstop, upkeepPrune}
}

// runQueueUpkeep makes the queue upkeep writes in their order, and makes none when the run has no landing queue.
// It is called under the parent lock.
func (fz *Finalize) runQueueUpkeep() error {
	if fz.deps.Queue == nil {
		return nil
	}
	for _, step := range queueUpkeepOrder() {
		switch step {
		case upkeepBackstop:
			if _, err := fz.deps.Queue.Backstop(fz.deps.Backstop); err != nil {
				return fmt.Errorf("landingshed: %s: finish an earlier landing's records: %w", finalizeName, err)
			}
		case upkeepPrune:
			if _, err := fz.deps.Queue.Prune(); err != nil {
				return fmt.Errorf("landingshed: %s: prune the landing queue: %w", finalizeName, err)
			}
		}
	}
	return nil
}

// queueAction is what the run does under the parent lock with its landing queue entry.
type queueAction int

const (
	// queueOff is a run with no entry in the queue, which lands alone.
	queueOff queueAction = iota
	// queueLead is an entry with no outcome.
	queueLead
	// queueAlone is an entry whose run merges, gates and lands by itself under the lock.
	queueAlone
	// queueMergeFirst is an entry whose run merges with the lock freed before it lands by itself.
	queueMergeFirst
	// queueHeld is a run whose work the parent branch already holds.
	queueHeld
)

// joinQueue writes the run's entry in the parent branch's landing queue, with what a landing of the run takes.
// A run whose landing needs GitHub writes no entry, and so does one whose need cannot be read.
// It returns nil when the call goes on, with an entry written or none, and how the call ends otherwise.
func (fz *Finalize) joinQueue(ctx context.Context, summary summaryparser.Summary, credit string) *ending {
	if fz.deps.Queue == nil {
		return nil
	}
	if needsGitHub, err := fz.needsGitHubOnDisk(); err != nil || needsGitHub {
		return nil
	}
	if end := fz.pushRecords(); end != nil {
		return end
	}
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	trueMerge := !fz.deps.Config.Squash
	mergeIn, err := fz.landsMergeIn()
	if err != nil {
		return failed("read the pull request mode", err)
	}
	trueMerge = trueMerge || mergeIn
	owner, err := fz.deps.Lock.Owner()
	if err != nil {
		return failed("resolve the parent lock owner", err)
	}
	taskHead, err := fz.deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	recordsHead, err := fz.deps.RecordsHead()
	if err != nil {
		return failed("read the records head", err)
	}
	_, _, message := fz.landingTexts(summary, credit)
	err = fz.deps.Queue.Join(landingqueue.Entry{
		Slug:        fz.deps.Slug,
		Pair:        fz.deps.WorktreeRoot,
		RunID:       owner.RunID,
		PID:         owner.PID,
		StartTime:   owner.StartTime,
		TaskHead:    taskHead,
		RecordsHead: recordsHead,
		Message:     message,
		TrueMerge:   trueMerge,
		MergeTask:   mergeIn,
		JoinedAt:    time.Now().UTC(),
	})
	if err != nil {
		return failed("write the queue entry", err)
	}
	return nil
}

// landsMergeIn reports whether the run's pull request mode is the one of a beam's merge task.
// With no mode seam wired it is not.
func (fz *Finalize) landsMergeIn() (bool, error) {
	if fz.deps.PullRequest.Mode == nil {
		return false, nil
	}
	mode, err := fz.deps.PullRequest.Mode()
	return mode == beamsetting.PullRequestMergeIn, err
}

// outcomeFacts is what has been read about a run's queue entry and the parent branch to pick what the run does.
// A field not yet read holds its zero value.
type outcomeFacts struct {
	// found marks a queue entry for the run.
	found bool
	// held marks that the parent branch already holds the run's work.
	held bool
	// outcome is the outcome the run's entry holds, empty for none.
	outcome landingqueue.Outcome
	// commitOnParent marks that the parent holds the commit a landed outcome names.
	commitOnParent bool
}

// asksCommitOnParent reports whether the pick needs commitOnParent read:
// only a landed outcome the parent's held work does not already settle depends on it.
func (f outcomeFacts) asksCommitOnParent() bool {
	return f.found && !f.held && f.outcome == landingqueue.OutcomeLanded
}

// decideQueueAction picks what a run does with its queue entry, from the facts read about the entry and the parent.
// clearOutcome reports that the entry's landed outcome names a commit the parent no longer holds,
// so the outcome is to be cleared and the run leads again.
func decideQueueAction(facts outcomeFacts) (action queueAction, clearOutcome bool) {
	switch {
	case !facts.found:
		return queueOff, false
	case facts.held:
		return queueHeld, false
	}
	switch facts.outcome {
	case landingqueue.OutcomeFailed:
		return queueAlone, false
	case landingqueue.OutcomeConflict:
		return queueMergeFirst, false
	case landingqueue.OutcomeLanded:
		if facts.commitOnParent {
			return queueHeld, false
		}
		return queueLead, true
	}
	return queueLead, false
}

// actOnOutcome reads whether the parent holds the run's work and the run's queue entry, and picks what the run does.
// It is called under the parent lock.
// A landed outcome whose commit the parent no longer holds is cleared from the entry.
func (fz *Finalize) actOnOutcome(ctx context.Context) (queueAction, *ending) {
	if fz.deps.Queue == nil {
		return queueOff, nil
	}
	failed := func(what string, err error) (queueAction, *ending) {
		return queueOff, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err != nil {
		return failed("read the queue entry", err)
	}
	facts := outcomeFacts{found: found, outcome: entry.Outcome}
	if found {
		held, err := fz.parentHoldsWork()
		if err != nil {
			return queueOff, halt(ctx, finalizeName, ownerHoldsReadReason(err))
		}
		facts.held = held
	}
	if facts.asksCommitOnParent() {
		onParent, err := fz.deps.IsAncestor(entry.Commit, "refs/heads/"+fz.deps.ParentBranch)
		if err != nil {
			return failed("test whether the parent holds the landing commit", err)
		}
		facts.commitOnParent = onParent
	}
	action, clearOutcome := decideQueueAction(facts)
	if clearOutcome {
		if err := fz.deps.Queue.SetOutcome(fz.deps.Slug, "", ""); err != nil {
			return failed("clear the queue outcome", err)
		}
	}
	return action, nil
}

// landHeld finishes the landing of a run whose work the parent branch already holds, under the parent lock.
// It merges nothing, runs no gate and writes no landing commit.
// notice is queued at Done.
func (fz *Finalize) landHeld(ctx context.Context, notice string) *ending {
	if end := fz.ownerChecks(ctx, true); end != nil {
		return end
	}
	if end := fz.handedOverStop(ctx); end != nil {
		return end
	}
	commit, own, err := fz.ownLandingCommit()
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	// The landed diff of the run's own landing commit starts at its first parent.
	// A head that is not that commit has no known base.
	base := ""
	if own {
		base = commit + "^1"
	}
	made, err := fz.ownCommitToSettle(commit, own)
	if err == nil {
		err = fz.settleLanding(made)
	}
	if err != nil {
		return fz.keptRecordFailure(ctx, "keep the landing commit", err)
	}
	fz.recordLanding(commit, base, nil)
	return fz.pushParent(ctx, commit, nil, notice)
}

// ownLandingCommit returns the commit that landed the run on the parent branch, and true.
// It is the queue entry's landed commit while the parent holds it.
// Otherwise it is the newest parent commit naming the run, unless the task's kept tip holds that commit:
// an earlier run of the same slug then made it, before this task forked.
// The kept tip is the task's tip from before its merge-ins, and the task branch's tip when none is kept.
// Once the task has committed after a merge-in, the next merge-in keeps a tip that holds what that one brought,
// and a landing among it reads as an earlier run's.
// With neither commit it returns the parent's head and false.
func (fz *Finalize) ownLandingCommit() (string, bool, error) {
	if fz.deps.Queue != nil {
		entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
		if err != nil {
			return "", false, fmt.Errorf("landingshed: %s: read the queue entry: %w", finalizeName, err)
		}
		if found && entry.Outcome == landingqueue.OutcomeLanded {
			onParent, err := fz.deps.IsAncestor(entry.Commit, "refs/heads/"+fz.deps.ParentBranch)
			if err != nil {
				return "", false, fmt.Errorf("landingshed: %s: test whether the parent holds the landing commit: %w", finalizeName, err)
			}
			if onParent {
				return entry.Commit, true, nil
			}
		}
	}
	if fz.deps.NewestLanding != nil {
		commit, found, err := fz.deps.NewestLanding()
		if err != nil {
			return "", false, fmt.Errorf("landingshed: %s: find the run's landing on the parent branch: %w", finalizeName, err)
		}
		if found {
			taskTip, err := fz.taskTipBeforeMergeIns()
			if err != nil {
				return "", false, err
			}
			earlier, err := fz.deps.IsAncestor(commit, taskTip)
			if err != nil {
				return "", false, fmt.Errorf("landingshed: %s: test whether the task's tip holds the landing commit: %w", finalizeName, err)
			}
			if !earlier {
				return commit, true, nil
			}
		}
	}
	parent, err := fz.parentOpener()
	if err != nil {
		return "", false, fmt.Errorf("landingshed: %s: open the parent pair: %w", finalizeName, err)
	}
	head, err := parent.HeadSHA()
	if err != nil {
		return "", false, fmt.Errorf("landingshed: %s: read the head of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	return head, false, nil
}

// holdsFixerChange reports whether the run's attempt record holds a fixer change in the current row entry.
// A record that does not decode counts as holding one.
func (fz *Finalize) holdsFixerChange() (bool, error) {
	rec, reason, err := fz.readAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName))
	if err != nil {
		return false, err
	}
	return reason != "" || rec.Baseline != "", nil
}

// keepOutOfBatches gives the run's queue entry the failed outcome at the task head when it has none,
// so no leader takes the run while a session works on its branch with the parent lock freed.
// It returns nil when the call goes on.
func (fz *Finalize) keepOutOfBatches(ctx context.Context) *ending {
	if fz.deps.Queue == nil {
		return nil
	}
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s: %w", finalizeName, what, err))
	}
	entry, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err != nil {
		return failed("read the queue entry", err)
	}
	if !found || entry.Outcome != "" {
		return nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	if err := fz.deps.Queue.SetOutcome(fz.deps.Slug, landingqueue.OutcomeFailed, head); err != nil {
		return failed("set the failed outcome", err)
	}
	return nil
}

// haltNoFailingRun halts the row for a landing gate that failed with no failed run.
// It first holds the run's queue entry, when one stands, so the run keeps its place until it is resumed.
func (fz *Finalize) haltNoFailingRun(ctx context.Context, reason string) *ending {
	if fz.deps.Queue != nil {
		_, found, err := fz.deps.Queue.Read(fz.deps.Slug)
		if err == nil && found {
			err = fz.deps.Queue.Hold(fz.deps.Slug)
		}
		if err != nil {
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: hold the run's place in the landing queue: %w", finalizeName, err))
		}
	}
	return landingHalt(ctx, finalizeName, HaltNoFailingRun, reason)
}

// othersQueued reports whether the landing queue holds an entry of another live run with no outcome.
// A failed read is logged and answers false.
func (fz *Finalize) othersQueued() bool {
	entries, err := fz.deps.Queue.Entries()
	if err != nil {
		logger.Warn("landingshed: could not read the landing queue, so the run lands alone on its pre-verify", "producer", finalizeName, "cause", err)
		return false
	}
	return slices.ContainsFunc(entries, func(entry landingqueue.Entry) bool {
		return entry.Slug != fz.deps.Slug && entry.Outcome == "" && fz.deps.Queue.Live(entry)
	})
}

// mergeNeedsSession reports whether merging the parent branch into the task branch would stop on a conflict.
func (fz *Finalize) mergeNeedsSession() (bool, error) {
	if fz.deps.MergesClean == nil {
		return false, nil
	}
	clean, err := fz.deps.MergesClean(fz.deps.ParentBranch)
	if err != nil {
		return false, fmt.Errorf("landingshed: %s: test whether parent branch %q merges cleanly: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	return !clean, nil
}
