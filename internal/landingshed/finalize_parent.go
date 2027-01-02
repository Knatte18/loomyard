// finalize_parent.go declares the seam through which Finalize reads and moves the parent pair.
// It syncs that pair with its upstream before a landing.
// It also words the halts over a parent branch that is not level with its upstream.

package landingshed

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
)

// parentMerger is the narrow seam that holds the opened parent pair's handle, so that a fake can stand in for it.
// Production opens the pair only through `deps.OpenParentFabric`.
type parentMerger interface {
	// HeadSHA reads the parent pair's own current head commit.
	HeadSHA() (string, error)
	// MidMerge reads the merge the parent pair has parked, if any.
	MidMerge() (fabriclayout.MidMergeState, error)
	// FastForwardPair moves the parent pair to its upstream as a fast-forward only.
	FastForwardPair(opts fabricengine.SyncOptions) (fabriclayout.FastForwardResult, error)
	// CodeDirtyPaths reads the parent pair's code checkout and its tracked uncommitted paths.
	CodeDirtyPaths() (checkout string, paths []string, err error)
	// MoveCodeTo fast-forwards the parent pair's code branch from base to tip, and reports whether it did.
	MoveCodeTo(base, tip string) (bool, error)
	// CurrentBranch reads the branch the parent pair's code checkout is on; a detached HEAD is an error.
	CurrentBranch() (string, error)
	// CodeDivergedWayForward words the steps that settle branch, the parent pair's, once its upstream moved past it.
	CodeDivergedWayForward(branch string) (string, error)
	// CodePushStep words the push that sends the parent pair's code branch to origin.
	CodePushStep() (string, error)
}

var _ parentMerger = (*fabricengine.Fabric)(nil)

// syncParent probes the opened parent pair and, with a push, brings its local branch level with its upstream;
// it returns a Stuck reason, or "" when Finalize may go on.
// Under the push skip, syncParent neither fetches nor fast-forwards.
// A parent ahead of its upstream by landing tips whose push is owed reads as level, so the landing adds its own on top.
// Finalize never rewrites the parent:
// a parent behind its upstream is fast-forwarded in its own pair, to the upstream tip, and no local commit is touched.
// A parent already holding the task's work, as held reports, is past its parent-side merge and is left as it is.
func (fz *Finalize) syncParent(parent parentMerger, held bool) (string, error) {
	branch := fz.deps.ParentBranch
	const resume = `then run "lym loom resume"`
	if held {
		return "", nil
	}

	state, err := parent.MidMerge()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the merge state of the parent pair of %q: %w", finalizeName, branch, err)
	}
	if state.Kind != fabriclayout.MidMergeNone {
		return fmt.Sprintf("a merge is in progress in the parent pair of %q; way forward: finish or abort that merge in the parent pair, %s", branch, resume), nil
	}
	checkout, dirty, err := parent.CodeDirtyPaths()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the dirty paths of the parent pair of %q: %w", finalizeName, branch, err)
	}
	if len(dirty) > 0 {
		return DirtyParentRefusal(checkout, dirty), nil
	}
	if fz.deps.PushSkipped {
		return "", nil
	}

	tips, err := fz.deps.ReadParentTips(true)
	if err != nil {
		err = fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", finalizeName, branch, err)
		if shedtransient.Class(err) == shedengine.TransientGitTransport {
			err = shedengine.MarkTransient(shedengine.TransientGitTransport, err)
		}
		return "", err
	}
	switch tips.Relation {
	case fabriclayout.ParentNoUpstream, fabriclayout.ParentEqual:
		return "", nil
	case fabriclayout.ParentAhead:
		if fz.deps.ParentAheadByOwed != nil {
			owed, err := fz.deps.ParentAheadByOwed()
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", finalizeName, branch, err)
			}
			if owed {
				return "", nil
			}
		}
		return fz.aheadParentReason(parent)
	case fabriclayout.ParentDiverged:
		return fz.divergedParentReason(parent, fmt.Sprintf("the local parent branch %q has diverged from its upstream", branch))
	case fabriclayout.ParentBehind:
	default:
		return "", fmt.Errorf("landingshed: %s: unknown relation %q of parent branch %q to its upstream", finalizeName, tips.Relation, branch)
	}

	result, err := parent.FastForwardPair(fabricengine.SyncOptions{SkipPush: fz.deps.PushSkipped})
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: fast-forward the parent pair of %q: %w", finalizeName, branch, err)
	}
	switch result.Refusal {
	case "":
		return "", nil
	case fabriclayout.FastForwardDirty:
		return fmt.Sprintf("the parent pair of %q has uncommitted changes; way forward: commit or stash them in the parent pair, %s", branch, resume), nil
	case fabriclayout.FastForwardMergeInProgress:
		return fmt.Sprintf("a merge is in progress in the parent pair of %q; way forward: finish or abort that merge in the parent pair, %s", branch, resume), nil
	case fabriclayout.FastForwardNotFastForward:
		return fz.notFastForwardReason(parent)
	default:
		return "", fmt.Errorf("landingshed: %s: unknown fast-forward refusal %q for parent branch %q", finalizeName, result.Refusal, branch)
	}
}

// aheadParentReason returns the Stuck reason for a parent branch that holds commits its upstream lacks.
func (fz *Finalize) aheadParentReason(parent parentMerger) (string, error) {
	push, err := parent.CodePushStep()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the push of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	return fmt.Sprintf("the local parent branch %q is ahead of its upstream; way forward: run %s, then run \"lym loom resume\"", fz.deps.ParentBranch, push), nil
}

// notFastForwardReason returns the Stuck reason for a parent pair that its upstream would not fast-forward.
// It reads the tips again, since a parent that is now only ahead has nothing of its upstream to merge.
func (fz *Finalize) notFastForwardReason(parent parentMerger) (string, error) {
	tips, err := fz.deps.ReadParentTips(false)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	if tips.Relation == fabriclayout.ParentAhead {
		return fz.aheadParentReason(parent)
	}
	return fz.divergedParentReason(parent, fmt.Sprintf("the upstream of %q is no longer a fast-forward of the parent pair", fz.deps.ParentBranch))
}

// divergedParentReason returns the Stuck reason for a parent branch whose upstream holds commits it lacks,
// and that cannot be fast-forwarded to it.
// state opens the reason and says how the two stand.
func (fz *Finalize) divergedParentReason(parent parentMerger, state string) (string, error) {
	wayForward, err := parent.CodeDivergedWayForward(fz.deps.ParentBranch)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read how to settle parent branch %q with its upstream: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	return fmt.Sprintf("%s; way forward: %s, then run \"lym loom resume\"", state, wayForward), nil
}
