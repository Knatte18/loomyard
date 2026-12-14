// hostrun.go holds the rules of the git runs made on the host for a confined session:
// the checks of a merge record, the reset floor, the merge's choices and the refusals.

package fabriccore

import (
	"fmt"
	"strings"
)

// HostMergeFacts is what the host reads itself to check a merge record that the confined session can write.
type HostMergeFacts struct {
	// OwnTip is the own branch's tip, read by ref name.
	OwnTip string
	// SourceOnParent reports whether the record's WarpSource lies on the parent branch being merged in.
	// It does when it is a tip of that branch, local or origin's, or an ancestor of one.
	SourceOnParent bool
}

// HostMergeRecordRefusal returns "" when the record may be acted on by verb, and otherwise the refusal.
// An abort needs a WarpStart that is the own tip.
// A continue needs a WarpSource on the parent branch, since it becomes the conclusion's second parent.
func HostMergeRecordRefusal(verb string, record MergeRecord, facts HostMergeFacts) string {
	switch {
	case verb == MergeVerbAbort && record.WarpStart != facts.OwnTip:
		return fmt.Sprintf("the merge record's start %q is not the own branch's tip %q, the only target an abort restores; %s",
			record.WarpStart, facts.OwnTip, hostMergeRecovery(facts.OwnTip))
	case verb == MergeVerbContinue && !facts.SourceOnParent:
		return fmt.Sprintf("the merge record's source %q is not on the parent branch, so it cannot be a merge parent; %s",
			record.WarpSource, hostMergeRecovery(facts.OwnTip))
	}
	return ""
}

// hostMergeRecovery is the way forward of a refused merge record, which takes nothing from the record.
func hostMergeRecovery(ownTip string) string {
	return fmt.Sprintf("way forward: from a host shell, run `git reset --hard %s` in the worktree "+
		"and remove fabric-merge.json from the records worktree's git dir, "+
		"after which the merge task runs `lym fabric merge-in` again", ownTip)
}

// HostConcludeRefusal returns "" when mergeHeads is exactly the record's WarpSource.
// Otherwise it refuses, because the recorded merge is no longer in progress.
// A commit made by plumbing succeeds with no merge in progress, so this check is what stops it.
func HostConcludeRefusal(record MergeRecord, mergeHeads []string, ownTip string) string {
	if len(mergeHeads) == 1 && mergeHeads[0] == record.WarpSource {
		return ""
	}
	return fmt.Sprintf("the recorded merge of %q is no longer in progress; %s", record.WarpSource, hostMergeRecovery(ownTip))
}

// ResetFloorFacts is what is read for judging a ref-moving reset against its floor.
type ResetFloorFacts struct {
	Target string
	// Floor is the commit the target must contain, empty when the caller supplies none.
	Floor string
	// OriginTip is origin's tip of the branch, empty when origin holds no such branch or was not read.
	OriginTip         string
	TargetHoldsFloor  bool
	TargetHoldsOrigin bool
	// OriginReadErr is why reading origin failed, empty when it did not.
	OriginReadErr string
}

// ResetFloorRefusal returns "" when the reset may move the ref, and otherwise the refusal.
// With no floor it refuses nothing.
// With one, a failed read of origin refuses, as does a floor or an origin tip that the target does not contain.
func ResetFloorRefusal(facts ResetFloorFacts) string {
	const operatorReset = "the operator's reset from a host shell"
	switch {
	case facts.Floor == "":
		return ""
	case facts.OriginReadErr != "":
		return fmt.Sprintf("origin could not be read: %s; way forward: retry, or while origin stays unreachable, %s",
			facts.OriginReadErr, operatorReset)
	case !facts.TargetHoldsFloor:
		return fmt.Sprintf("the reset target %s does not contain %s, below which this reset may not move; way forward: %s",
			facts.Target, facts.Floor, operatorReset)
	case facts.OriginTip != "" && !facts.TargetHoldsOrigin:
		return fmt.Sprintf("the reset target %s does not contain origin's tip %s; way forward: %s",
			facts.Target, facts.OriginTip, operatorReset)
	}
	return ""
}

// HostStageRefusal returns "" when a stage's pathspecs hold no gitlink, and otherwise the refusal naming them.
func HostStageRefusal(gitlinks []string) string {
	if len(gitlinks) == 0 {
		return ""
	}
	return fmt.Sprintf("the stage reaches the submodules %s, which cannot be staged here; "+
		"way forward: stage the other paths by name, "+
		"or for a conflicted submodule the merge must stage, have the operator merge from a host shell",
		strings.Join(gitlinks, ", "))
}

// HostParentRefusal returns "" when a merge-in's parent branch is known from the origin records.
// Otherwise it refuses, since the task's parent cannot be learned.
// beam is the beam the task's origin record names, and parentBranch the one that beam's record names.
func HostParentRefusal(beam, parentBranch string) string {
	if beam != "" && parentBranch != "" {
		return ""
	}
	return "the origin records name no parent branch for this task, which `lym beam merge-parent` did not file; " +
		"way forward: the operator merges the parent branch from a host shell"
}

// HostMergeHeadRefusal returns "" when the worktree's HEAD resolves to the own branch's tip, and otherwise the refusal.
// A merge-in moves the index from that tip, so an index left at another commit would be committed with it.
func HostMergeHeadRefusal(head, ownTip, ownName string) string {
	if head == ownTip {
		return ""
	}
	return fmt.Sprintf("the worktree's HEAD is at %s, not at the tip %s of the pair's own branch %s; "+
		"way forward: run `git switch %s` in the worktree", head, ownTip, ownName, ownName)
}

// HostResetHeadRefusal returns "" when the worktree's HEAD names the branch ownName, and otherwise the refusal.
// headBranch is the branch HEAD names, empty for a detached HEAD.
func HostResetHeadRefusal(headBranch, ownName string) string {
	if headBranch == ownName {
		return ""
	}
	return fmt.Sprintf("HEAD is not on the pair's own branch %s; way forward: run `git switch %s` in the worktree",
		ownName, ownName)
}

// HostResetFacts is what is read for judging the target of a reset of the own branch.
type HostResetFacts struct {
	Target  string
	OwnName string
	// TargetOnOwn is whether Target is the own branch's tip or an ancestor of it.
	TargetOnOwn bool
	// OriginOnly holds the commits origin's branch holds that the own tip lacks.
	OriginOnly []string
}

// HostResetRefusal returns "" when the reset may run, and otherwise the refusal:
// a target off the own branch refuses, and so does an origin branch with commits of its own.
func HostResetRefusal(facts HostResetFacts) string {
	const reset = "`lym webster reset --to report-head`"
	if !facts.TargetOnOwn {
		return fmt.Sprintf("the reset target %s is not on the branch %s; way forward: the operator runs %s from a host shell",
			facts.Target, facts.OwnName, reset)
	}
	if len(facts.OriginOnly) > 0 {
		return fmt.Sprintf("origin's %s holds commits the local branch lacks: %s; "+
			"way forward: from a host shell, unless those commits may be another session's, the operator runs "+
			"`git merge --strategy ours origin/%s` in the worktree and then %s",
			facts.OwnName, strings.Join(facts.OriginOnly, ", "), facts.OwnName, reset)
	}
	return ""
}

// HostRecordsPushRefusal returns "" when head equals recordsBranch, and otherwise the refusal.
// head is the branch the records worktree's HEAD names, empty for a detached HEAD.
func HostRecordsPushRefusal(head, recordsBranch string) string {
	if head == recordsBranch {
		return ""
	}
	on := "on a detached HEAD"
	if head != "" {
		on = "on " + head
	}
	return fmt.Sprintf("the records worktree is %s, not on its records branch %s; "+
		"way forward: the pair's next push from a host shell", on, recordsBranch)
}

// HostMergeFastForwards reports whether a merge moves the own branch to the source with no merge commit:
// the source descends from the own tip and no merge commit was asked for.
func HostMergeFastForwards(noFastForward, sourceDescendsFromTip bool) bool {
	return !noFastForward && sourceDescendsFromTip
}

// HostMergeMessage returns the first non-empty of the caller's message, the merge record's and the prepared one.
// With all three empty, it returns the default message of merging parent into own.
func HostMergeMessage(told, recorded, prepared, parent, own string) string {
	for _, message := range []string{told, recorded, prepared} {
		if message != "" {
			return message
		}
	}
	return fmt.Sprintf("Merge branch '%s' into %s", parent, own)
}

// HostLinkedGitFileRefusal returns "" when no git file is a link, and otherwise the refusal naming the links.
func HostLinkedGitFileRefusal(links []string) string {
	if len(links) == 0 {
		return ""
	}
	return fmt.Sprintf("these git files are links, which are not followed: %s; "+
		"way forward: remove them from a host shell, then retry", strings.Join(links, ", "))
}
