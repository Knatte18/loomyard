// finalize_gated.go lands a run alone on the parent branch.
// It lands only the parent commit and the task commit that the landing gate passed on together.
// It also holds the marked and guarded move of the parent branch.

package landingshed

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// gatedPair names the parent commit and the task commit whose merged tree the landing gate judges.
// The zero value names no commits, as before the first merge under the lock.
type gatedPair struct {
	parentHead string
	taskHead   string
}

// landingText is the text a landing writes on the parent branch and on GitHub.
type landingText struct {
	// title and body are the pull request's.
	title string
	body  string
	// message is the whole message of the landing commit, its trailer included.
	message string
}

// parentLanding is where the parent branch holds a landed run.
type parentLanding struct {
	// head is the parent's head once it holds the run's work.
	head string
	// made is the landing commit this landing wrote, empty when the parent already held the work.
	made string
}

// mergeAndGate merges the parent branch into the task worktree, judges the merge and gates the merged tree.
// It keeps the parent head and the task head the gate judges, for the landing to compare with.
// It returns nil when the tree passed, and also when the pass ended with the lock freed or a run joined.
// Otherwise it returns how the call ends, with nothing landed.
func (fz *Finalize) mergeAndGate(ctx context.Context, parent parentMerger) *ending {
	// The heads are read before the work that relies on them, so a commit made meanwhile differs from the kept pair.
	parentHead, err := fz.parentHead(parent)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if end := fz.mergeParent(ctx, ""); end != nil {
		return end
	}
	taskHead, err := fz.taskHead()
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	fz.gated = gatedPair{parentHead: parentHead, taskHead: taskHead}
	return fz.gateAndFix(ctx)
}

// landGated lands the gated pair on the parent branch and records the landing.
// A landing through a pull request merges it on GitHub first, unless landing says it is merged.
// notice is queued at Done.
// It returns what moved, with a nil ending, when the parent or the task branch is no longer at its gated commit.
// The parent branch is then to be merged and gated again.
// Otherwise it returns how the call ends.
func (fz *Finalize) landGated(ctx context.Context, parent parentMerger, landing *prLanding, text landingText, notice string) (string, *ending) {
	if landing.merge && !landing.merged {
		if moved, end := fz.mergeOnGitHub(ctx, parent, landing, text.title, text.body); moved != "" || end != nil {
			return moved, end
		}
	}

	// A parent that takes its pull request at once always squashes on GitHub, so the landing commit squashes too.
	// A true merge never squashes, since a squash would drop the merged commit from the parent's history.
	squash := (fz.deps.Config.Squash || landing.atOnce) && !landing.trueMerge
	landed, moved, end := fz.moveParentToGated(ctx, parent, fabricengine.ChainLink{
		Slug:      fz.deps.Slug,
		TaskHead:  fz.gated.taskHead,
		Message:   text.message,
		TrueMerge: !squash,
		MergeTask: landing.trueMerge,
	})
	if moved != "" || end != nil {
		return moved, end
	}

	end = fz.finishLanding(ctx, landedWork{
		made: landed.made,
		head: landed.head,
		// After a merge on GitHub and a second gate, the gated parent head already holds the pull request's work.
		judged:   cmp.Or(fz.mergedOnto, fz.gated.parentHead),
		onGitHub: fz.mergedOnto != "",
		batch:    landedBatch{tip: landed.head},
	}, notice)
	if end.err != nil || end.outcome != shedengine.Done {
		return "", end
	}
	fz.removeMoveMark()
	if landing.dropBeamRecord {
		fz.dropBeamRecord()
	}
	return "", end
}

// loneMarkMembers returns what a move of the parent onto commit, the run's own landing commit, is marked with.
// A run with no landing queue, or one that records no landing in the push ledger, has none.
func (fz *Finalize) loneMarkMembers(commit string) ([]landingqueue.MarkMember, error) {
	if fz.deps.Queue == nil || !decideHandOff(fz.deps.PushSkipped, fz.deps.LandLocally != nil).ledger {
		return nil, nil
	}
	records, err := fz.deps.RecordsHead()
	if err == nil {
		records, err = fz.deps.RecordsToHold(records)
	}
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: read the records commit the landing holds: %w", finalizeName, err)
	}
	return []landingqueue.MarkMember{{Slug: fz.deps.Slug, Commit: commit, TaskHead: fz.gated.taskHead, Records: records}}, nil
}

// moveParent moves the parent branch from base onto tip and reports whether it did.
// members are the runs the move lands, and a move with any is marked first and leaves its mark standing.
// The next holder of the parent lock then records those landings when this process ends before it does.
// A parent no longer at base is not moved.
// The ending is that of a failed mark or a dirty parent checkout, and the error that of any other failed move.
func (fz *Finalize) moveParent(ctx context.Context, parent parentMerger, base, tip string, members []landingqueue.MarkMember) (bool, *ending, error) {
	if len(members) > 0 {
		if err := fz.deps.Queue.WriteMark(landingqueue.MoveMark{Base: base, Members: members}); err != nil {
			return false, fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: mark the move: %w", finalizeName, err)), nil
		}
	}
	moved, err := parent.MoveCodeTo(base, tip)
	var guardErr *fabricengine.MergeGuardError
	if errors.As(err, &guardErr) && guardErr.WorktreeDirty() {
		return false, stuck(ctx, finalizeName, fz.dirtyParentReason(guardErr)), nil
	}
	return moved, nil, err
}

// removeMoveMark removes the mark of a move of the parent, when the run has a landing queue and one stands.
// A failure is logged.
func (fz *Finalize) removeMoveMark() {
	if fz.deps.Queue == nil {
		return
	}
	if err := fz.deps.Queue.RemoveMark(); err != nil {
		logger.Warn("landingshed: remove the move mark failed; the next holder of the lock finishes it", "producer", finalizeName, "cause", err)
	}
}

// moveParentToGated writes the landing commit of link on the parent head and moves the parent branch onto it.
// A parent that already holds the link's work is left where it is.
// It returns what moved, with nothing landed, when either head is no longer the gated one.
func (fz *Finalize) moveParentToGated(ctx context.Context, parent parentMerger, link fabricengine.ChainLink) (parentLanding, string, *ending) {
	failed := func(err error) (parentLanding, string, *ending) {
		return parentLanding{}, "", fail(ctx, finalizeName, err)
	}
	// A parent holding the gated work does not hold a later commit of the task.
	taskHead, err := fz.taskHead()
	if err != nil {
		return failed(err)
	}
	if taskHead != fz.gated.taskHead {
		return parentLanding{}, fz.taskMovedText(), nil
	}
	// The head read below is the parent branch's only while the checkout is on that branch.
	if end := fz.parentOffBranch(ctx, parent); end != nil {
		return parentLanding{}, "", end
	}
	base, err := fz.parentHead(parent)
	if err != nil {
		return failed(err)
	}
	chain, err := fz.deps.BuildChain(base, []fabricengine.ChainLink{link})
	if err != nil {
		return failed(fmt.Errorf("landingshed: %s: write the landing commit: %w", finalizeName, err))
	}
	if len(chain.Held) > 0 {
		return parentLanding{head: base}, "", nil
	}

	if moved, end := fz.gatedPairMoved(ctx, parent); moved != "" || end != nil {
		return parentLanding{}, moved, end
	}
	commit := chain.Commits[0].Commit
	members, err := fz.loneMarkMembers(commit)
	if err != nil {
		return failed(err)
	}
	// The mark stays on a move that is refused or fails, since one of a commit the parent lacks counts for nothing.
	moved, end, err := fz.moveParent(ctx, parent, base, commit, members)
	switch {
	case err != nil:
		return parentLanding{}, "", stuck(ctx, finalizeName, fmt.Sprintf("parent-side merge failed: %v", err), "error", err)
	case end != nil:
		return parentLanding{}, "", end
	case !moved:
		return parentLanding{}, fz.parentMovedText(), nil
	}
	return parentLanding{head: commit, made: commit}, "", nil
}

// parentOffBranch ends the call when the parent checkout is not on the parent branch.
// It returns nil while the checkout is on that branch.
func (fz *Finalize) parentOffBranch(ctx context.Context, parent parentMerger) *ending {
	branch, err := parent.CurrentBranch()
	if err != nil || branch != fz.deps.ParentBranch {
		reason := fmt.Sprintf("the parent pair is not on parent branch %q; way forward: check %q out in the parent pair, then run `lym loom resume`",
			fz.deps.ParentBranch, fz.deps.ParentBranch)
		return stuck(ctx, finalizeName, reason, "branch", branch, "error", err)
	}
	return nil
}

// gatedPairMoved brings the parent pair level with its upstream and compares both heads with the gated pair.
// It returns what moved, empty while both stand.
// A parent checkout off the parent branch ends the call, with the checkout neither moved nor compared.
func (fz *Finalize) gatedPairMoved(ctx context.Context, parent parentMerger) (string, *ending) {
	if end := fz.parentOffBranch(ctx, parent); end != nil {
		return "", end
	}
	reason, err := fz.syncParent(parent, false)
	if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
		return "", end
	}
	parentHead, err := fz.parentHead(parent)
	if err != nil {
		return "", fail(ctx, finalizeName, err)
	}
	if parentHead != fz.gated.parentHead {
		return fz.parentMovedText(), nil
	}
	taskHead, err := fz.taskHead()
	if err != nil {
		return "", fail(ctx, finalizeName, err)
	}
	if taskHead != fz.gated.taskHead {
		return fz.taskMovedText(), nil
	}
	return "", nil
}

// parentHead returns the parent pair's head commit.
func (fz *Finalize) parentHead(parent parentMerger) (string, error) {
	head, err := parent.HeadSHA()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the head of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	return head, nil
}

// taskHead returns the task branch's head commit.
func (fz *Finalize) taskHead() (string, error) {
	head, err := fz.deps.TaskHead()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
	}
	return head, nil
}

// parentMovedText says that the parent branch left its gated commit.
func (fz *Finalize) parentMovedText() string {
	return fmt.Sprintf("the parent branch %q moved", fz.deps.ParentBranch)
}

// taskMovedText says that the task branch left its gated commit.
func (fz *Finalize) taskMovedText() string {
	return fmt.Sprintf("the task branch %q moved", fz.deps.TaskBranch)
}

// movedAgainReason words the Stuck reason of a landing whose second gate was outrun too, where moved says by what.
func movedAgainReason(moved string) string {
	return moved + " during the landing gate, and so did one of the two branches during the gate before it, " +
		"so no gate passed on what would land; way forward: run `lym loom resume`, which merges the parent and gates again"
}
