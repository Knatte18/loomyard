// merge.go decides which merges a run accepts above a commit it expects, and words the refusals of the rest.

package webstercore

import (
	"fmt"
	"strings"
)

// HeadWording is the wording of a head refusal's way forward for one verb.
type HeadWording struct {
	// ResetStep is the reset that moves HEAD back onto the commit the check expects.
	ResetStep string
	// Rerun is what to re-run once HEAD is back on it, such as "re-run this verb".
	Rerun string
	// RedoMerge is when to redo a parent merge-in that did not qualify, such as "after the batch is recorded".
	RedoMerge string
}

// BoolRead is the yes or no one git read answered, or the text of the error it failed with.
type BoolRead struct {
	Yes   bool
	Error string
}

// ParentMergeFacts is what is known so far of a merge commit under judgement.
// Each read is nil until it is made.
type ParentMergeFacts struct {
	// Parents is how many parents the commit has.
	Parents int
	// MergedParent is the second parent's SHA, which a rejection names.
	MergedParent string
	// OnParentTip says whether the second parent is reachable from a tip of the run's parent branch.
	OnParentTip *BoolRead
	// CleanMerge says whether the two parents merge without conflict.
	CleanMerge *BoolRead
	// SameTree says whether the commit's tree equals that clean merge.
	SameTree *BoolRead
}

// ParentMergeRead names the read a judgement of a merge commit needs next.
type ParentMergeRead int

const (
	// NoParentMergeRead means the verdict stands.
	NoParentMergeRead ParentMergeRead = iota
	// ReadMergedParent asks for ParentMergeFacts.OnParentTip.
	ReadMergedParent
	// ReadCleanMerge asks for ParentMergeFacts.CleanMerge.
	ReadCleanMerge
	// ReadMergeTree asks for ParentMergeFacts.SameTree.
	ReadMergeTree
)

// ParentMergeVerdict is either the next read due or the judgement itself.
// With no read due, an empty Rejection accepts the merge.
type ParentMergeVerdict struct {
	Read      ParentMergeRead
	Rejection string
}

// JudgeParentMerge judges whether a commit is a clean merge of the run's parent branch:
// exactly two parents, the second on the parent branch, and a tree equal to their conflict-free merge.
// The first parent is not judged, since a walk continues from it.
// A read that failed rejects the merge, so the check fails closed.
func JudgeParentMerge(f ParentMergeFacts) ParentMergeVerdict {
	reject := func(format string, args ...any) ParentMergeVerdict {
		return ParentMergeVerdict{Rejection: fmt.Sprintf(format, args...)}
	}
	switch {
	case f.Parents != 2:
		return reject("it has %d parents, and only a two-parent merge qualifies", f.Parents)
	case f.OnParentTip == nil:
		return ParentMergeVerdict{Read: ReadMergedParent}
	case f.OnParentTip.Error != "":
		return reject("checking its merged-in parent %s against the parent branch failed: %s", f.MergedParent, f.OnParentTip.Error)
	case !f.OnParentTip.Yes:
		return reject("it merged %s, which is not on the run's parent branch", f.MergedParent)
	case f.CleanMerge == nil:
		return ParentMergeVerdict{Read: ReadCleanMerge}
	case f.CleanMerge.Error != "":
		return reject("computing the clean merge of its parents failed: %s", f.CleanMerge.Error)
	case !f.CleanMerge.Yes:
		return reject("its parents do not merge cleanly, so it carries a hand-made conflict resolution")
	case f.SameTree == nil:
		return ParentMergeVerdict{Read: ReadMergeTree}
	case f.SameTree.Error != "":
		return reject("reading its tree failed: %s", f.SameTree.Error)
	case !f.SameTree.Yes:
		return reject("its tree differs from the clean merge of its parents, so it carries changes beyond a clean merge")
	}
	return ParentMergeVerdict{}
}

// ParentTipsFacts is what is known of the run's parent branch when its tips are resolved.
type ParentTipsFacts struct {
	// Wired says whether the run has a way to name its parent branch.
	Wired       bool
	Branch      string
	BranchError string
	// Resolved is how many of the branch's local and origin refs resolved, nil until they are read.
	Resolved *int
}

// ParentTipsRefusal returns why the run's parent branch yields no tip to merge from, or "" when nothing refuses yet.
func ParentTipsRefusal(f ParentTipsFacts) string {
	const unknown = "the run has no known parent branch"
	switch {
	case !f.Wired:
		return unknown
	case f.BranchError != "":
		return "resolve the run's parent branch: " + f.BranchError
	case f.Branch == "":
		return unknown
	case f.Resolved != nil && *f.Resolved == 0:
		return fmt.Sprintf("the run's parent branch %q resolves neither locally nor on origin", f.Branch)
	}
	return ""
}

// WalkStep is what one commit means to a walk from HEAD down to an expected commit.
type WalkStep int

const (
	// WalkOn passes the commit and continues with its first parent.
	WalkOn WalkStep = iota
	// WalkHeadMismatch ends the walk at a commit that is no merge.
	WalkHeadMismatch
	// WalkRejectedMerge ends the walk at a merge that does not qualify.
	WalkRejectedMerge
)

// StepParentWalk decides the walk's step over a commit with that many parents and that merge rejection.
// An empty rejection is a merge that qualifies, or one not yet judged.
func StepParentWalk(parents int, rejection string) WalkStep {
	switch {
	case parents < 2:
		return WalkHeadMismatch
	case rejection != "":
		return WalkRejectedMerge
	}
	return WalkOn
}

// HeadMismatchText words the refusal of a commit other than a merge between a reported head and HEAD.
func HeadMismatchText(subject, reportHead, tip string, w HeadWording) string {
	return fmt.Sprintf("webster: %s: head_sha %q does not match the worktree's actual HEAD %q; "+
		"only merge commits, such as a parent merge-in, may sit between a fork's reported head and HEAD; "+
		"%s",
		subject, reportHead, tip, WayForwardSteps(w.ResetStep, w.Rerun))
}

// ParentMergeRefusalText words the refusal of a merge commit, between a reported head and HEAD, that does not qualify.
func ParentMergeRefusalText(subject, reportHead, head, merge, reason string, w HeadWording) string {
	return fmt.Sprintf("webster: %s: head_sha %q does not match the worktree's actual HEAD %q; "+
		"only merge commits that cleanly merge the run's parent branch may sit between a fork's reported head and HEAD, "+
		"and merge commit %s does not qualify: %s; "+
		"%s",
		subject, reportHead, head, merge, reason,
		WayForwardSteps(w.ResetStep, w.Rerun, "redo the parent merge-in "+w.RedoMerge))
}

// ReconcileWarning words the warning for a HEAD that sits only the walked merges above the reported head.
// It returns "" when no merge was walked.
func ReconcileWarning(subject, reportHead, head string, merges []string) string {
	if len(merges) == 0 {
		return ""
	}
	return fmt.Sprintf("webster: %s: head_sha %q differs from the worktree's HEAD %q; only merge commits (%s) sit between them, so the batch is recorded at the report's head_sha %q",
		subject, reportHead, head, strings.Join(merges, ", "), reportHead)
}

// MidMergeRefusal returns the refusal of a worktree with a git merge in progress, or "" when none is.
func MidMergeRefusal(worktree string, inProgress bool) string {
	if !inProgress {
		return ""
	}
	return fmt.Sprintf("webster: worktree %s has a git merge in progress; conclude it first "+
		"(`lym fabric merge --continue` / `lym fabric merge --abort` in a hub, "+
		"`git merge --continue` / `git merge --abort` for a standalone run); "+
		"a session lym refuses the verb from reports status: FAILED and the orch runs it", worktree)
}

// FixCommitVerdict reports whether a commit a fixer made is rejected, and why.
// A commit that is no merge qualifies.
// A merge is rejected with tipsErr when the parent branch's tips could not be resolved, else with its own rejection.
func FixCommitVerdict(parents int, tipsErr, rejection string) (rejected bool, reason string) {
	switch {
	case parents < 2:
		return false, ""
	case tipsErr != "":
		return true, tipsErr
	}
	return rejection != "", rejection
}
