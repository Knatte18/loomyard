// parentmerge.go implements the parent merge step alone, with neither the landing gate nor the merge fixer,
// for a task branch with or without work of its own.
// It also holds the parent tip choice, the pre-merge reads, the merge record's aligned-tip write and the branch point rule.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// mergeBefore is what is read before the parent is merged into the task, for the merge record to carry.
type mergeBefore struct {
	// taskBase is the parent tip last merged into the task, empty when no merge-base read is wired.
	taskBase string
	// taskHead is the task head before the merge.
	taskHead string
	// earlier is the merge record the last merge wrote, zero when none is readable.
	// An absent aligned tip in it reads as the task's fork point from the parent.
	earlier MergeRecord
}

// readMergeBefore reads, for producer, the task's head and merge base and the merge record the last merge wrote.
// An unreadable earlier record is logged and read as absent, so a damaged record cannot block every later merge.
func readMergeBefore(deps Deps, producer string) (mergeBefore, error) {
	var before mergeBefore
	var err error
	if before.taskHead, err = deps.TaskHead(); err != nil {
		return before, fmt.Errorf("landingshed: %s: read the task head: %w", producer, err)
	}
	if deps.MergeBase != nil {
		if before.taskBase, err = deps.MergeBase(deps.ParentBranch); err != nil {
			return before, fmt.Errorf("landingshed: %s: find the parent tip last merged into the task: %w", producer, err)
		}
	}
	if earlier, found, err := ReadMergeRecord(deps.MergeRecordPath); err != nil {
		logger.Warn("landingshed: earlier merge record unreadable, reading it as absent", "producer", producer, "cause", err)
	} else if found {
		before.earlier = earlier
	}
	return before, nil
}

// parentMergeTip picks the parent tip producer merges with no parent lock held across the merge.
// It returns that tip, or a Stuck reason of the parent lock wait.
// With an upstream and no push skip, it fetches and takes the upstream tip,
// so a commit on the local parent that origin lacks is not merged in, except the owed landing tips below.
// With the push skipped (Deps.PushSkipped) or no upstream, it takes the local tip.
// When takeOwedLocal is set, it also takes the local tip of a parent ahead of its upstream by owed landing tips alone.
// Deps.ParentAheadByOwed reports that state.
// A landing lands on top of those tips, so the local tip is the head it compares with.
// It takes the parent lock through guard only to read the local tip.
// When a queue is wired, it first finishes, under that lock, the records of a landing whose mover did not.
// It takes the upstream tip of an owed-ahead parent after all
// when a commit that is no owed landing has arrived by the time the lock is held.
// When front is set, the read waits for the lock at the front of the queue.
// A paused lock wait and an unreadable lock record come back as the reason, for a halting Stuck.
// A paused lock wait's reason comes with parentlock.ErrPaused.
// A wait that guard ends for a run that has landed returns parentlock.ErrNotNeeded and no tip.
func parentMergeTip(ctx context.Context, deps Deps, guard parentGuard, producer string, front, takeOwedLocal bool) (string, string, error) {
	branch := deps.ParentBranch
	readAheadByOwed := func() (bool, error) {
		owed, err := deps.ParentAheadByOwed()
		if err != nil {
			return false, fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", producer, branch, err)
		}
		return owed, nil
	}
	// owedUpstream is the upstream tip of a parent first read as ahead by owed landing tips alone, else empty.
	owedUpstream := ""
	if !deps.PushSkipped {
		tips, err := deps.ReadParentTips(true)
		if err != nil {
			return "", "", fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", producer, branch, err)
		}
		switch tips.Relation {
		case fabriclayout.ParentNoUpstream:
		case fabriclayout.ParentAhead:
			if !takeOwedLocal || deps.ParentAheadByOwed == nil {
				return tips.Upstream, "", nil
			}
			owed, err := readAheadByOwed()
			if err != nil {
				return "", "", err
			}
			if !owed {
				return tips.Upstream, "", nil
			}
			owedUpstream = tips.Upstream
		case fabriclayout.ParentEqual, fabriclayout.ParentBehind, fabriclayout.ParentDiverged:
			return tips.Upstream, "", nil
		default:
			return "", "", fmt.Errorf("landingshed: %s: unknown relation %q of parent branch %q to its upstream", producer, tips.Relation, branch)
		}
	}

	reason, err := guard.ensure(ctx, producer, front)
	if err != nil || reason != "" {
		return "", reason, err
	}
	defer guard.release(producer)
	// A move whose mover did not finish its records is finished before the tip is read.
	if deps.Queue != nil {
		if _, err := deps.Queue.Backstop(deps.Backstop); err != nil {
			return "", "", fmt.Errorf("landingshed: %s: finish an earlier landing's records: %w", producer, err)
		}
	}
	tips, err := deps.ReadParentTips(false)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", producer, branch, err)
	}
	// The first answer was read with no lock, and a commit may have reached the parent before the tip just read.
	if owedUpstream != "" {
		owed, err := readAheadByOwed()
		if err != nil {
			return "", "", err
		}
		if !owed {
			return owedUpstream, "", nil
		}
	}
	return tips.Local, "", nil
}

// MergeParent runs the parent merge step alone for the row producer, over deps.
// It commits the status file, then takes the parent's upstream tip after a fetch, never an owed local tip.
// It refuses to merge when the task head is not an ancestor of that tip.
// The refusal's reason names the commits the head holds and the tip lacks, with one way forward per kind of commit.
// When the head is an ancestor, it clears the row's own parked merge-in
// and refuses a task worktree with uncommitted changes, naming the paths.
// A merge writes the merge record, which keeps the earlier record's aligned tip.
// It returns the tip merged, or the reason it did not merge.
// That reason is a refusal above, a paused parent lock wait or the merge's Stuck.
// A paused parent lock wait's reason comes with parentlock.ErrPaused.
func MergeParent(ctx context.Context, deps Deps, producer string) (mergedTip, stuckReason string, err error) {
	tip, lockReason, err := commitStatusAndPickTip(ctx, deps, producer)
	if err != nil || lockReason != "" {
		return "", lockReason, err
	}
	head, err := deps.TaskHead()
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: read the task head: %w", producer, err)
	}
	ancestor, err := deps.IsAncestor(head, tip)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: test whether the task head %s is an ancestor of %s: %w", producer, head, tip, err)
	}
	if !ancestor {
		reason, err := headAheadReason(deps, producer, tip)
		return "", reason, err
	}
	return mergeTipIn(ctx, deps, producer, tip, false)
}

// MergeParentIntoWork merges the parent into a task branch that holds work of its own, for the row producer.
// It is for a branch whose cost findings name landings the branch lacks.
// It commits the status file, then takes the parent's upstream tip after a fetch, never an owed local tip.
// It clears the row's own parked merge-in and refuses a task worktree with uncommitted changes, naming the paths.
// A conflict-resolution session resolves each conflict or hands it back for a decision.
// A merge writes the merge record, which keeps the earlier record's aligned tip.
// It returns the tip merged, or the reason it did not merge.
// That reason is a refusal above, a paused parent lock wait or the merge's Stuck, which aborts the merge.
// A paused parent lock wait comes back as its reason alone, with no error, to be halted on like a refusal.
// That reason says the pause still stands and names the step that clears it.
func MergeParentIntoWork(ctx context.Context, deps Deps, producer string) (mergedTip, stuckReason string, err error) {
	return mergeIntoWork(ctx, deps, producer, false)
}

// MergeParentCleanIntoWork makes a conflict-free merge of the parent into a task branch holding work of its own,
// for the row producer.
// It is for use where commit checks accept a parent merge only when it is the conflict-free one.
// A conflicting merge is aborted and comes back as its reason, and no session runs.
// Every other outcome is as for a merge that resolves its conflicts.
func MergeParentCleanIntoWork(ctx context.Context, deps Deps, producer string) (mergedTip, stuckReason string, err error) {
	return mergeIntoWork(ctx, deps, producer, true)
}

// mergeIntoWork merges the parent into a task branch holding work of its own.
func mergeIntoWork(ctx context.Context, deps Deps, producer string, refuseConflicts bool) (mergedTip, stuckReason string, err error) {
	tip, lockReason, err := commitStatusAndPickTip(ctx, deps, producer)
	if errors.Is(err, parentlock.ErrPaused) {
		return "", fmt.Sprintf("halted while waiting for the parent lock on %q, as \"lym loom pause --after %s\" asked, and that pause still stands; way forward: run \"lym loom pause --clear\", then \"lym loom resume\", which waits in the queue again; --clear also removes a \"--before\" pause, so record that one again if it should stand", deps.ParentBranch, producer), nil
	}
	if err != nil || lockReason != "" {
		return "", lockReason, err
	}
	return mergeTipIn(ctx, deps, producer, tip, refuseConflicts)
}

// commitStatusAndPickTip commits the status file, then picks the parent's upstream tip after a fetch.
// It returns that tip, or a Stuck reason of the parent lock wait.
func commitStatusAndPickTip(ctx context.Context, deps Deps, producer string) (tip, lockReason string, err error) {
	if deps.CommitStatus != nil {
		if err := deps.CommitStatus(); err != nil {
			return "", "", fmt.Errorf("landingshed: %s: commit status file: %w", producer, err)
		}
	}
	return parentMergeTip(ctx, deps, newParentGuard(deps), producer, false, false)
}

// mergeTipIn merges tip into the task for producer and writes the merge record.
// It first clears the row's own parked merge-in, then refuses a task worktree with uncommitted changes.
// It removes the ignored leftovers of directories the merge deleted.
// Leftovers of a merge that stopped before that are removed first.
// With refuseConflicts set, a conflicting merge is aborted rather than resolved.
// It returns tip once merged, or the reason it did not merge.
func mergeTipIn(ctx context.Context, deps Deps, producer, tip string, refuseConflicts bool) (mergedTip, stuckReason string, err error) {
	if reason, err := newPreMerge(deps).clear(producer, deps.ParentBranch); err != nil || reason != "" {
		return "", reason, err
	}
	// A parked merge-in can have moved the task head already, so the head is read only once it is cleared.
	before, err := readMergeBefore(deps, producer)
	if err != nil {
		return "", "", err
	}
	leftovers := newMergeLeftovers(deps)
	if err := leftovers.clear(producer); err != nil {
		return "", "", err
	}
	dirty, err := newVerifyGate(deps).dirtyPaths(producer, "before the merge-in")
	if err != nil {
		return "", "", err
	}
	if len(dirty) > 0 {
		// Uncommitted changes block the merge, and a commit made here would mix them into the merge,
		// so the way forward is removal.
		return "", fmt.Sprintf("the task worktree has uncommitted changes before the merge-in: %s; way forward: remove them from the task worktree, keeping them elsewhere, then run \"lym loom resume\" in the task worktree", listShown(dirty)), nil
	}
	res, err := newResolver(deps, producer, producer, refuseConflicts)
	if err != nil {
		return "", "", err
	}
	if err := leftovers.keepBase(producer, before.taskHead); err != nil {
		return "", "", err
	}
	merge, err := res.Resolve(ctx, deps.ParentBranch, tip)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: merge-in against parent branch %q: %w", producer, deps.ParentBranch, err)
	}
	if merge.Outcome == mergeresolve.OutcomeStuck {
		leftovers.dropBase(producer)
		if merge.HandedBack {
			// The caller puts its own full stop after the reason.
			return "", merge.Reason + "; way forward: record which result holds with `lym loom decision add` in the task worktree, or with `lym loom decision rule --by parent` once the task's scope is closed, then `lym loom resume`, whose conflict session reads it in the decision record; when the result needs content the task worktree lacks, such as the parent branch's version of a binary file, settle the conflict on the task branch, then `lym loom resume`", nil
		}
		return "", merge.Reason, nil
	}
	if err := leftovers.clear(producer); err != nil {
		return "", "", err
	}
	mergeCommit := ""
	if !merge.AlreadyUpToDate {
		if mergeCommit, err = deps.TaskHead(); err != nil {
			return "", "", fmt.Errorf("landingshed: %s: read the merge commit: %w", producer, err)
		}
	}
	record := MergeRecord{
		ParentBranch: deps.ParentBranch,
		MergedTip:    tip,
		AlignedTip:   before.earlier.AlignedTip,
		TaskBase:     before.taskBase,
		TaskHead:     before.taskHead,
		MergeCommit:  mergeCommit,
		UpToDate:     merge.AlreadyUpToDate,
	}
	if err := WriteMergeRecord(deps.MergeRecordPath, record); err != nil {
		return "", "", fmt.Errorf("landingshed: %s: %w", producer, err)
	}
	return tip, "", nil
}

// headAheadReason words the refusal of a merge whose task head holds commits that tip lacks.
// It groups those commits by kind, each with its way forward.
// Commits the local parent lacks are the task branch's own.
// A commit the local parent holds is an owed landing when two conditions hold.
// The parent is ahead of its upstream by owed landings alone, and a failed push record words that push's way forward.
// Any other commit the local parent holds is a kind of its own.
func headAheadReason(deps Deps, producer, tip string) (string, error) {
	fabric, err := deps.OpenFabric()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: open pair: %w", producer, err)
	}
	commits, err := fabric.CommitLog(tip, "HEAD")
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: list the commits the task head holds and %s lacks: %w", producer, tip, err)
	}
	owedWayForward, err := owedLandingWayForward(deps, producer)
	if err != nil {
		return "", err
	}
	parentRef := "refs/heads/" + deps.ParentBranch
	ahead := make([]AheadCommit, len(commits))
	for i, commit := range commits {
		sha, _, _ := strings.Cut(commit, " ")
		inParent, err := deps.IsAncestor(sha, parentRef)
		if err != nil {
			return "", fmt.Errorf("landingshed: %s: test whether parent branch %q holds %s: %w", producer, deps.ParentBranch, sha, err)
		}
		ahead[i] = AheadCommit{Line: commit, InParent: inParent}
	}
	return HeadAheadWording(deps.TaskBranch, deps.ParentBranch, tip, ahead, owedWayForward), nil
}

// AheadCommit is a commit the task head holds and the parent's upstream tip lacks.
type AheadCommit struct {
	// Line names the commit by its sha and subject.
	Line string
	// InParent reports whether the local parent branch holds the commit.
	InParent bool
}

// HeadAheadWording words the refusal of a merge of the parent's upstream tip into a task whose head is not its ancestor.
// It groups commits by kind, each with its way forward.
// A commit the local parent lacks is the task branch's own.
// A commit the local parent holds is an owed landing when owedWayForward is not empty, and its own kind otherwise.
func HeadAheadWording(taskBranch, parentBranch, tip string, commits []AheadCommit, owedWayForward string) string {
	var own, owed, other []string
	for _, commit := range commits {
		switch {
		case !commit.InParent:
			own = append(own, commit.Line)
		case owedWayForward != "":
			owed = append(owed, commit.Line)
		default:
			other = append(other, commit.Line)
		}
	}

	parts := []string{fmt.Sprintf("the task head is not an ancestor of the parent's upstream tip %s, so the parent cannot be merged in without a merge of the task's own work", tip)}
	if len(own) > 0 {
		parts = append(parts, fmt.Sprintf("the task branch %s holds %s, which parent branch %s lacks; way forward: move them off the task branch, keeping them on another branch, then run \"lym loom resume\" in the task worktree",
			taskBranch, strings.Join(own, "; "), parentBranch))
	}
	if len(owed) > 0 {
		parts = append(parts, fmt.Sprintf("the task forked from the owed landing %s, which parent branch %s holds and its upstream lacks; way forward: %s, then run \"lym loom resume\" in the task worktree",
			strings.Join(owed, "; "), parentBranch, owedWayForward))
	}
	if len(other) > 0 {
		parts = append(parts, fmt.Sprintf("parent branch %s holds %s, which its upstream lacks; way forward: push those commits of parent branch %s to its upstream, or move them off it, then run \"lym loom resume\" in the task worktree",
			parentBranch, strings.Join(other, "; "), parentBranch))
	}
	return strings.Join(parts, "; ")
}

// owedLandingWayForward returns the way forward of the parent's owed landing push, as its failed push record words it.
// It is empty unless the parent is ahead of its upstream by owed landings alone and such a record stands.
func owedLandingWayForward(deps Deps, producer string) (string, error) {
	if deps.ParentAheadByOwed == nil || deps.OwedPushWayForward == nil {
		return "", nil
	}
	owed, err := deps.ParentAheadByOwed()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", producer, deps.ParentBranch, err)
	}
	if !owed {
		return "", nil
	}
	wayForward, err := deps.OwedPushWayForward()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the failed push record of parent branch %q: %w", producer, deps.ParentBranch, err)
	}
	return wayForward, nil
}

// SetAlignedTip sets the aligned tip of the merge record at path to tip.
func SetAlignedTip(path, tip string) error {
	record, found, err := ReadMergeRecord(path)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("landingshed: set the aligned tip: no merge record at %s", path)
	}
	if record.AlignedTip == tip {
		return nil
	}
	record.AlignedTip = tip
	return WriteMergeRecord(path, record)
}

// BranchPoint returns the commit a task's drift capture is taken on.
// It is the merged tip of the merge record at recordPath when that record names one.
// Otherwise it is the answer of mergeBase, the merge base of the task with its local parent branch.
// That merge base can lag the task's head after a merge of the parent's upstream tip, which moves no local parent ref.
// An unreadable record is logged and read as absent, so it fails no read of the branch point.
func BranchPoint(recordPath string, mergeBase func() (string, error)) (string, error) {
	record, found, err := ReadMergeRecord(recordPath)
	if err != nil {
		logger.Warn("landingshed: merge record unreadable, reading it as absent", "record", recordPath, "cause", err)
		return mergeBase()
	}
	if found && record.MergedTip != "" {
		return record.MergedTip, nil
	}
	return mergeBase()
}
