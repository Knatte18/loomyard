// parentmerge.go exports Parent-Align's merge step alone, with neither the landing gate nor the merge fixer.
// It serves a row outside Parent-Align that merges the parent into a task branch holding no work of its own.
// It also holds the merge record's aligned-tip write and the branch point rule the drift capture readers share.

package landingshed

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
)

// MergeParent runs Parent-Align's merge step alone for the row producer, over deps.
// It commits the status file, then takes the parent's upstream tip after a fetch, never an owed local tip.
// It refuses to merge when the task head is not an ancestor of that tip.
// The refusal's reason names the commits the head holds and the tip lacks, with one way forward per kind of commit.
// Otherwise it clears the row's own parked merge-in.
// It then refuses a task worktree with uncommitted changes, naming the paths.
// Otherwise it merges the tip in and writes the merge record.
// That record keeps the earlier record's aligned tip.
// It returns the tip merged, or the reason it did not merge.
// That reason is a refusal above, a paused parent lock wait or the merge's Stuck.
func MergeParent(ctx context.Context, deps Deps, producer string) (mergedTip, stuckReason string, err error) {
	if deps.CommitStatus != nil {
		if err := deps.CommitStatus(); err != nil {
			return "", "", fmt.Errorf("landingshed: %s: commit status file: %w", producer, err)
		}
	}
	tip, lockReason, err := parentMergeTip(ctx, deps, newParentGuard(deps), producer, false, false)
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

	before, err := readMergeBefore(deps, producer)
	if err != nil {
		return "", "", err
	}
	if reason, err := newPreMerge(deps).clear(producer, deps.ParentBranch); err != nil || reason != "" {
		return "", reason, err
	}
	dirty, err := newVerifyGate(deps).dirtyPaths(producer, "before the merge-in")
	if err != nil {
		return "", "", err
	}
	if len(dirty) > 0 {
		// A commit would make the head hold work of its own, which is refused, so the way forward is removal.
		return "", fmt.Sprintf("the task worktree has uncommitted changes before the merge-in: %s; way forward: remove them from the task worktree, keeping them elsewhere, then run \"lym loom resume\" in the task worktree", listShown(dirty)), nil
	}
	res, err := newResolver(deps, producer, producer)
	if err != nil {
		return "", "", err
	}
	merge, err := res.Resolve(ctx, deps.ParentBranch, tip)
	if err != nil {
		return "", "", fmt.Errorf("landingshed: %s: merge-in against parent branch %q: %w", producer, deps.ParentBranch, err)
	}
	if merge.Outcome == mergeresolve.OutcomeStuck {
		return "", merge.Reason, nil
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
// An absent record is an error.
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
// The merge takes the parent's upstream tip and moves no local parent ref, so that merge base can lag the task's head.
// An unreadable record is logged and read as absent, so it fails no read of the branch point.
// The merge base answered then can lag the task's head, as it does for a lost record.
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
