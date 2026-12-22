// finalize_dirtyparent.go reads the parent pair Finalize is about to merge into, and syncs it.
// It also reads what the refusals of a parent with uncommitted paths or a parked merge are worded from.

package landingshed

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
)

// maxListedDirtyPaths caps how many dirty paths a refusal lists before it counts the rest.
const maxListedDirtyPaths = 20

// dirtyPathList renders the first maxListedDirtyPaths paths, Go-quoted and joined by ", ".
// It ends the list with ", and N more" when there are more paths.
// Quoting keeps a path holding a space or a comma one item, and the form holds no line break.
func dirtyPathList(paths []string) string {
	shown := paths
	if len(shown) > maxListedDirtyPaths {
		shown = shown[:maxListedDirtyPaths]
	}
	quoted := make([]string, len(shown))
	for i, p := range shown {
		quoted[i] = strconv.Quote(p)
	}
	list := strings.Join(quoted, ", ")
	if more := len(paths) - len(shown); more > 0 {
		list += fmt.Sprintf(", and %d more", more)
	}
	return list
}

// DirtyParentRefusal words the refusal for a parent whose code checkout holds uncommitted tracked paths.
// It names the checkout, the paths (capped and quoted), and the way forward when the dirt is the only obstacle.
func DirtyParentRefusal(checkout string, paths []string) string {
	return landingcore.DirtyParentReason(landingcore.DirtyParentFacts{Checkout: checkout, PathList: dirtyPathList(paths), ResumeStep: gotoResumeStep(finalizeName)})
}

// dirtyParentReason words the Stuck reason for a parent-side merge that the dirty guard refused.
// A merge already in progress is described by the parked merge read from the parent pair.
func (fz *Finalize) dirtyParentReason(parentHandle parentMerger, guardErr *fabricengine.MergeGuardError) string {
	facts := landingcore.DirtyParentFacts{
		Checkout:     guardErr.Checkout,
		PathList:     dirtyPathList(guardErr.DirtyPaths),
		ResumeStep:   gotoResumeStep(finalizeName),
		Branch:       fz.deps.ParentBranch,
		GuardText:    guardErr.Error(),
		InProgress:   guardErr.AlreadyInProgress(),
		DetachedHead: guardErr.DetachedHead(),
		NotSynced:    guardErr.NotSynced(),
	}
	if facts.InProgress {
		state, err := parentHandle.MidMerge()
		switch {
		case err != nil:
			logger.Warn("landingshed: read the parent pair's parked merge failed", "producer", finalizeName, "cause", err)
			facts.MergeReadFailed = true
		case state.Kind == fabriclayout.MidMergeParked:
			facts.Parked, facts.ParkedVerb, facts.ParkedSource = true, state.Verb, state.Source
		}
	}
	return landingcore.DirtyParentReason(facts)
}

// syncParent probes the opened parent pair and, with a push, brings its local branch level with its upstream;
// it returns a Stuck reason, or "" when Finalize may go on.
// A pair mid-merge or holding tracked dirt in its code checkout is Stuck.
// That holds whether the parent is behind, equal, without an upstream, or under the push skip.
// Under the push skip, syncParent then neither fetches nor fast-forwards.
// A parent ahead of its upstream by landing tips whose push is owed reads as level, so the landing adds its own on top.
// Any other parent branch ahead of or diverged from its upstream is Stuck, since Finalize never rewrites the parent.
// A fetch that fails on transport is a transient error.
// A parent behind its upstream is fast-forwarded in its own pair.
// The fast-forward moves it to the upstream tip and touches no local commit.
// An upstream that is no longer a fast-forward of the pair is Stuck.
// A parent already holding the task's work, as held reports, is past its parent-side merge and is left as it is.
func (fz *Finalize) syncParent(parent parentMerger, held bool) (string, error) {
	branch := fz.deps.ParentBranch
	facts := landingcore.ParentSyncFacts{
		Producer:         finalizeName,
		Branch:           branch,
		ResumeStep:       gotoResumeStep(finalizeName),
		Held:             held,
		PushSkipped:      fz.deps.PushSkipped,
		AheadByOwedWired: fz.deps.ParentAheadByOwed != nil,
	}
	for {
		verdict := landingcore.ParentSync(facts)
		switch verdict.Kind {
		case landingcore.StopStuck:
			return verdict.Reason, nil
		case landingcore.StopFail:
			return "", errors.New(verdict.Reason)
		}

		switch verdict.Next {
		case landingcore.StepReadParentMidMerge:
			state, err := parent.MidMerge()
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: read the merge state of the parent pair of %q: %w", finalizeName, branch, err)
			}
			facts.MidMerge = state.Kind != fabriclayout.MidMergeNone
		case landingcore.StepReadParentDirty:
			checkout, dirty, err := parent.CodeDirtyPaths()
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: read the dirty paths of the parent pair of %q: %w", finalizeName, branch, err)
			}
			facts.Checkout, facts.PathList = checkout, dirtyPathList(dirty)
		case landingcore.StepReadParentTips:
			tips, err := fz.deps.ReadParentTips(true)
			if err != nil {
				err = fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", finalizeName, branch, err)
				if shedtransient.Class(err) == shedengine.TransientGitTransport {
					err = shedengine.MarkTransient(shedengine.TransientGitTransport, err)
				}
				return "", err
			}
			facts.NoUpstream = tips.Relation == fabriclayout.ParentNoUpstream
			facts.Equal = tips.Relation == fabriclayout.ParentEqual
			facts.Ahead = tips.Relation == fabriclayout.ParentAhead
			facts.Behind = tips.Relation == fabriclayout.ParentBehind
			facts.Diverged = tips.Relation == fabriclayout.ParentDiverged
			facts.Relation = string(tips.Relation)
		case landingcore.StepReadAheadByOwed:
			owed, err := fz.deps.ParentAheadByOwed()
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", finalizeName, branch, err)
			}
			facts.AheadByOwed = owed
		case landingcore.StepFastForwardParent:
			result, err := parent.FastForwardPair(fabricengine.SyncOptions{SkipPush: fz.deps.PushSkipped})
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: fast-forward the parent pair of %q: %w", finalizeName, branch, err)
			}
			facts.Refusal = string(result.Refusal)
			facts.RefusedDirty = result.Refusal == fabriclayout.FastForwardDirty
			facts.RefusedMerge = result.Refusal == fabriclayout.FastForwardMergeInProgress
			facts.RefusedNotFastForward = result.Refusal == fabriclayout.FastForwardNotFastForward
		default:
			return "", nil
		}
		facts.Last = verdict.Next
	}
}
