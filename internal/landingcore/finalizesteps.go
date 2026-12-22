// finalizesteps.go holds Finalize's step choices, from the order of a landing pass to the merges of the parent.
// Among them are the parent pair's sync, the dirty-parent refusals and the origin reconcile's verdict.
// The config-change notice and the land check are here too.

package landingcore

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// PassStep names a step of a landing: one the caller has made, or the one it is to make next.
type PassStep int

// The steps of a landing.
const (
	// StepStart is the start of a choice, before any step.
	StepStart PassStep = iota
	// StepSettled leaves nothing more to read or do.
	StepSettled

	// The steps of one pass, in order.
	StepMergeUnlocked
	StepChangeStop
	StepJoinQueue
	StepPreVerify
	StepGather
	StepLandUnderLock

	// The read of whether the task worktree is detached and its answers.
	StepReadDetach
	StepHaltDetachedDirty
	StepHaltDetachedUnmarked
	StepFailDetachedMarked

	// The steps of the merge with no lock held.
	StepStartUnlockedMerge
	StepReadEntry
	StepReadTaskHead
	StepReadEntryOnParent
	StepReadHeld
	StepSkipUnlockedMerge
	StepOwnerChecks
	StepReadNeedsGitHub
	StepMergeTipTakingOwed
	StepMergeTipUpstream
	StepReadMergeTip
	StepMarkTransient
	StepEndOnLock
	StepMergeParent

	// The rebase of the fixer's baseline after a merge of the parent.
	StepReadAttempts
	StepRebaseBaseline
	StepReadMergeRecord
	StepMoveBaseline
	StepKeepBaseline

	// The overlap of a merge of the parent.
	StepJudgeMerge
	StepNoOverlap
	StepReadOverlapHeld
	StepReadOverlapPaths

	// Whether the landed diff is empty.
	StepRecordLanding
	StepReadLandedPaths
	StepWarnPathsFailed
	StepLandedEmpty
	StepLandedNotEmpty

	// The steps from before the parent lock to the parent pair.
	StepStartLock
	StepReadNeedsGitHubForPush
	StepWaitParentPush
	StepTakeLock
	StepPullRequestLanding
	StepTentedHalt
	StepActOnEntry
	StepLandHeld
	StepFreeForConflict
	StepReadHeldLocked

	// The steps from a gated tree to the parent-side merge.
	StepGatedTree
	StepCommitParentRecords
	StepRecheckLock
	StepMergeOnGitHub
	StepMergeParentSide

	// The reads of the parent pair's sync.
	StepReadParentMidMerge
	StepReadParentDirty
	StepReadParentTips
	StepReadAheadByOwed
	StepFastForwardParent

	// The reads of the origin reconcile.
	StepRunReconcile
	StepWarnOriginUnreachable
	StepReadRemoveFollowUp

	// The read of the land check.
	StepReadBlockers

	// The steps of the two merges of the parent.
	StepResolveMergeIn
	StepJudgedMergeIn
	StepReadMergeCommit
	StepWriteMergeRecord
	StepSettleLanding
	StepRetryMerge
	StepReasonDirtyParent
	StepReadLandedHead
)

// PassFacts is what has been read by the time a landing step is picked.
// A field not yet read holds its zero value.
type PassFacts struct {
	// Last is the step the caller has just made.
	Last PassStep

	// Front marks a pass that queues at the front.
	// Again marks a pre-verify that sends the run back to the merge.
	// PreVerified marks a pass whose pre-verify stands.
	Front, Again, PreVerified bool

	// Detached, DetachedDirty and DetachMarker are the task worktree's detached state.
	Detached, DetachedDirty, DetachMarker bool

	// QueueWired marks a run with a landing queue.
	QueueWired bool
	// EntryLanded marks a queue entry holding the landed outcome.
	EntryLanded bool
	// TaskHeadIsEntry marks a task head equal to the one the entry names.
	TaskHeadIsEntry bool
	// OnParent marks that the parent branch holds the entry's commit.
	OnParent bool
	// TipRead marks that the parent tip to merge was already picked.
	TipRead bool
	// Held marks that the parent branch already holds the task's work.
	Held bool
	// NeedsGitHub is whether the landing needs GitHub, and NeedsGitHubFailed marks a failed read of it.
	NeedsGitHub, NeedsGitHubFailed bool
	// TransportError marks a parent tip read that failed on git transport.
	TransportError bool

	// AttemptsRead marks a fixer attempt record that was read and decoded.
	AttemptsRead bool
	// Judged marks an attempt record with a fixer change already let through.
	Judged bool
	// MergeFound, MergeUpToDate and MergeAtJudged describe the last merge record:
	// whether one exists, whether it brought nothing, and whether it merged onto the let-through head.
	MergeFound, MergeUpToDate, MergeAtJudged bool

	// UpToDate marks a merge of the parent that found nothing to bring.
	UpToDate bool
	// PathsWired marks a run that can list the changed paths between two commits.
	PathsWired bool
	// TaskBaseKnown, ParentFromKnown and ParentUnchanged describe the commits the overlap is measured between.
	TaskBaseKnown, ParentFromKnown, ParentUnchanged bool

	// LandedBaseKnown marks a known base of the landed diff.
	LandedBaseKnown bool
	// PathsFailed and PathsEmpty describe the read of the landed diff's paths.
	PathsFailed, PathsEmpty bool

	// PushStateWired marks a run that can read the parent branch's push state.
	PushStateWired bool
	// GitHubLanding marks a landing that merges on GitHub.
	GitHubLanding bool
	// EntryHeld and EntryMergeFirst are what the run's queue entry asks for.
	EntryHeld, EntryMergeFirst bool
	// MergedForConflict marks a call that already freed the lock to merge for its conflict outcome.
	MergedForConflict bool
	// LockHeld marks that this process holds the parent lock.
	LockHeld bool
	// Retried marks the second parent-side merge.
	Retried bool
}

// NextPassStep returns the step of a landing that follows f.Last, given what has been read.
// It returns StepSettled for a step it decides nothing after.
func NextPassStep(f PassFacts) PassStep {
	// A landed run's work is not merged back into its branch while the task head is unchanged,
	// so each read of that ends at the next step of the merge when the run has not landed.
	notLanded := StepReadHeld
	if f.TipRead {
		notLanded = StepMergeParent
	}

	switch f.Last {
	case StepStart, StepLandUnderLock:
		return StepMergeUnlocked
	case StepMergeUnlocked:
		return StepChangeStop
	case StepChangeStop:
		return StepJoinQueue
	case StepJoinQueue:
		return StepPreVerify
	case StepPreVerify:
		switch {
		case f.Again:
			return StepMergeUnlocked
		// A pass back from a fixer lands at the front of the queue, so only a first pass waits for a batch.
		// A pass whose pre-verify stands leads no batch, so it waits for none.
		case !f.Front && !f.PreVerified:
			return StepGather
		}
		return StepLandUnderLock
	case StepGather:
		return StepLandUnderLock

	case StepReadDetach:
		switch {
		case !f.Detached:
			return StepMergeUnlocked
		case f.DetachedDirty:
			return StepHaltDetachedDirty
		case !f.DetachMarker:
			return StepHaltDetachedUnmarked
		}
		return StepFailDetachedMarked

	case StepStartUnlockedMerge:
		if f.QueueWired {
			return StepReadEntry
		}
		return notLanded
	case StepReadEntry:
		if f.EntryLanded {
			return StepReadTaskHead
		}
		return notLanded
	case StepReadTaskHead:
		if f.TaskHeadIsEntry {
			return StepReadEntryOnParent
		}
		return notLanded
	case StepReadEntryOnParent:
		if f.OnParent {
			return StepSkipUnlockedMerge
		}
		return notLanded
	case StepReadHeld:
		if f.Held {
			return StepSkipUnlockedMerge
		}
		return StepOwnerChecks
	case StepReadNeedsGitHub:
		// The decision under the lock ends the call on a failed read, so that read only keeps the owed tips out here.
		if !f.NeedsGitHubFailed && !f.NeedsGitHub {
			return StepMergeTipTakingOwed
		}
		return StepMergeTipUpstream
	case StepReadMergeTip:
		if f.TransportError {
			return StepMarkTransient
		}
		return StepEndOnLock

	case StepReadAttempts:
		if f.AttemptsRead {
			return StepRebaseBaseline
		}
		return StepKeepBaseline
	case StepRebaseBaseline:
		if f.Judged {
			return StepReadMergeRecord
		}
		return StepKeepBaseline
	case StepReadMergeRecord:
		if f.MergeFound && !f.MergeUpToDate && f.MergeAtJudged {
			return StepMoveBaseline
		}
		return StepKeepBaseline

	case StepJudgeMerge:
		if f.UpToDate || !f.PathsWired || !f.TaskBaseKnown || !f.ParentFromKnown || f.ParentUnchanged {
			return StepNoOverlap
		}
		return StepReadOverlapHeld
	case StepReadOverlapHeld:
		if f.Held {
			return StepNoOverlap
		}
		return StepReadOverlapPaths

	case StepRecordLanding:
		if f.LandedBaseKnown && f.PathsWired {
			return StepReadLandedPaths
		}
		return StepLandedNotEmpty
	case StepReadLandedPaths:
		switch {
		case f.PathsFailed:
			return StepWarnPathsFailed
		case f.PathsEmpty:
			return StepLandedEmpty
		}
		return StepLandedNotEmpty

	case StepStartLock:
		if f.PushStateWired {
			return StepReadNeedsGitHubForPush
		}
		return StepTakeLock
	case StepReadNeedsGitHubForPush:
		// A landing already known to need GitHub waits for the parent's push without holding the lock.
		if f.NeedsGitHub {
			return StepWaitParentPush
		}
		return StepTakeLock
	case StepPullRequestLanding:
		if f.GitHubLanding {
			return StepTentedHalt
		}
		return StepActOnEntry
	case StepActOnEntry:
		switch {
		case f.EntryHeld:
			return StepLandHeld
		// The conflict session never runs under the lock, so the caller merges unlocked and queues again.
		case f.EntryMergeFirst && !f.MergedForConflict && f.LockHeld:
			return StepFreeForConflict
		}
		return StepReadHeldLocked

	case StepGatedTree:
		return StepCommitParentRecords
	case StepCommitParentRecords:
		return StepRecheckLock
	case StepRecheckLock:
		// The GitHub merge is done by the time of a retry.
		if f.GitHubLanding && !f.Retried {
			return StepMergeOnGitHub
		}
		return StepMergeParentSide
	case StepMergeOnGitHub:
		return StepMergeParentSide
	}
	return StepSettled
}

// DirtyParentFacts is what a refusal of a parent with uncommitted paths is worded from.
// A field not read holds its zero value.
type DirtyParentFacts struct {
	// Checkout is the parent's code checkout.
	Checkout string
	// PathList is the dirty tracked paths, rendered for a reader.
	PathList string
	// ResumeStep is the step that runs the landing again.
	ResumeStep string
	// Branch is the parent branch.
	Branch string
	// GuardText is the text of the merge guard that refused, empty when no merge was refused.
	GuardText string
	// InProgress, DetachedHead and NotSynced are the other reasons that guard carries.
	InProgress, DetachedHead, NotSynced bool
	// MergeReadFailed marks a failed read of the parent pair's parked merge.
	MergeReadFailed bool
	// Parked marks a fabric merge parked in the parent pair, of ParkedSource by ParkedVerb.
	Parked                   bool
	ParkedVerb, ParkedSource string
}

// DirtyParentReason words the refusal of a parent whose code checkout holds uncommitted tracked paths.
// With no GuardText it names the checkout, the paths and the way forward when the dirt is the only obstacle.
// A refused parent-side merge takes one of four forms, set by the guard's other reasons:
// a merge already in progress, a detached HEAD, a branch not synced to its upstream, or dirt alone.
func DirtyParentReason(f DirtyParentFacts) string {
	subject := fmt.Sprintf("the parent's code checkout %s has uncommitted tracked paths: %s", f.Checkout, f.PathList)
	plain := fmt.Sprintf("%s; way forward: commit or discard them in %s with plain git, then %s", subject, f.Checkout, f.ResumeStep)
	switch {
	case f.GuardText == "":
		return plain
	case f.InProgress:
		reason := fmt.Sprintf("%s; the parent's code checkout is %s", f.GuardText, f.Checkout)
		wayForward := f.ResumeStep
		if f.Parked {
			reason += fmt.Sprintf("; the parked fabric merge is a %s of %s in the parent pair", f.ParkedVerb, f.ParkedSource)
		}
		// "--abort" hard-resets the parent's code checkout,
		// and a plain git commit or stash there would take the staged merge with it,
		// so the operator saves a copy of their own change outside the checkout first.
		if f.Parked || f.MergeReadFailed {
			wayForward = fmt.Sprintf(`the party that started that merge, or the orch or the operator when that party is gone, concludes it with "lym fabric merge --continue" or discards it with "lym fabric merge --abort" in the parent pair, then %s; "--abort" hard-resets the parent's code checkout to the merge's start, so the operator first saves a copy of any change of their own in %s outside it, since a plain git commit or stash there would take the staged merge with it; a session lym refuses the verb from reports status: FAILED and the orch runs it`,
				f.ResumeStep, f.Checkout)
		}
		return reason + "; way forward: " + wayForward
	case f.DetachedHead:
		return fmt.Sprintf("%s: %s; way forward: check out the parent branch %q in %s with plain git, and when the checkout refuses to carry the changes, set them aside first with plain git and restore them on the branch after it; then commit them on the parent branch or discard them in %s with plain git; then %s",
			f.GuardText, subject, f.Branch, f.Checkout, f.Checkout, f.ResumeStep)
	case f.NotSynced:
		return fmt.Sprintf("%s: %s; way forward: commit them on the parent branch or discard them in %s with plain git; then push or reconcile the parent branch %q in its own pair; then %s",
			f.GuardText, subject, f.Checkout, f.Branch, f.ResumeStep)
	}
	return f.GuardText + ": " + plain
}

// ParentSyncFacts is what has been read about a parent pair before the merge under the parent lock.
// A field not yet read holds its zero value.
type ParentSyncFacts struct {
	// Last is the read the caller has just made.
	Last PassStep
	// Producer is the calling row's name, which an error carries.
	Producer string
	// Branch is the parent branch.
	Branch string
	// ResumeStep is the step that runs the landing again.
	ResumeStep string
	// Held marks that the parent already holds the task's work.
	Held bool
	// PushSkipped marks a hub whose pushes are skipped.
	PushSkipped bool
	// MidMerge marks a merge in progress in the parent pair.
	MidMerge bool
	// Checkout is the parent's code checkout, and PathList its dirty tracked paths rendered, empty when clean.
	Checkout, PathList string
	// NoUpstream, Equal, Ahead, Behind and Diverged are how the parent branch stands to its upstream.
	// Relation is that standing's name.
	NoUpstream, Equal, Ahead, Behind, Diverged bool
	Relation                                   string
	// AheadByOwedWired marks a run that can read whether owed landings alone put the parent ahead.
	// AheadByOwed is that read.
	AheadByOwedWired, AheadByOwed bool
	// Refusal is the name of the fast-forward's refusal, empty when it moved,
	// and the three flags name the refusals that have a way forward.
	Refusal                                           string
	RefusedDirty, RefusedMerge, RefusedNotFastForward bool
}

// ParentSync judges a parent pair from the reads made so far.
// It returns a Stuck or an error, or the next read in Next, which is StepSettled once the pair may be merged into.
// A parent already holding the task's work is past its parent-side merge and is left as it is.
func ParentSync(f ParentSyncFacts) Stop {
	const resume = `then run "lym loom resume"`
	next := func(step PassStep) Stop { return Stop{Next: step} }
	stuck := func(format string, args ...any) Stop {
		return Stop{Kind: StopStuck, Reason: fmt.Sprintf(format, args...)}
	}
	fail := func(format string, args ...any) Stop {
		return Stop{Kind: StopFail, Reason: fmt.Sprintf(format, args...)}
	}
	mergeInProgress := func() Stop {
		return stuck("a merge is in progress in the parent pair of %q; way forward: finish or abort that merge in the parent pair, %s", f.Branch, resume)
	}
	ahead := func() Stop {
		return stuck("the local parent branch %q is ahead of its upstream; way forward: push or reconcile %q in its own pair, %s", f.Branch, f.Branch, resume)
	}

	if f.Held {
		return next(StepSettled)
	}
	switch f.Last {
	case StepStart:
		return next(StepReadParentMidMerge)
	case StepReadParentMidMerge:
		if f.MidMerge {
			return mergeInProgress()
		}
		return next(StepReadParentDirty)
	case StepReadParentDirty:
		if f.PathList != "" {
			return Stop{Kind: StopStuck, Reason: DirtyParentReason(DirtyParentFacts{Checkout: f.Checkout, PathList: f.PathList, ResumeStep: f.ResumeStep})}
		}
		if f.PushSkipped {
			return next(StepSettled)
		}
		return next(StepReadParentTips)
	case StepReadParentTips:
		switch {
		case f.NoUpstream, f.Equal:
			return next(StepSettled)
		case f.Ahead:
			if f.AheadByOwedWired {
				return next(StepReadAheadByOwed)
			}
			return ahead()
		case f.Diverged:
			return stuck("the local parent branch %q has diverged from its upstream; way forward: push or reconcile %q in its own pair, %s", f.Branch, f.Branch, resume)
		case f.Behind:
			return next(StepFastForwardParent)
		}
		return fail("landingshed: %s: unknown relation %q of parent branch %q to its upstream", f.Producer, f.Relation, f.Branch)
	case StepReadAheadByOwed:
		if f.AheadByOwed {
			return next(StepSettled)
		}
		return ahead()
	}
	switch {
	case f.Refusal == "":
		return next(StepSettled)
	case f.RefusedDirty:
		return stuck("the parent pair of %q has uncommitted changes; way forward: commit or stash them in the parent pair, %s", f.Branch, resume)
	case f.RefusedMerge:
		return mergeInProgress()
	case f.RefusedNotFastForward:
		return stuck("the upstream of %q is no longer a fast-forward of the parent pair; way forward: reconcile %q with its upstream in its own pair, %s", f.Branch, f.Branch, resume)
	}
	return fail("landingshed: %s: unknown fast-forward refusal %q for parent branch %q", f.Producer, f.Refusal, f.Branch)
}

// OriginEntry is one entry, or one branch, of an origin reconcile's report.
type OriginEntry struct {
	// Ended marks an entry whose run origin ended, How naming the way it ended.
	Ended bool
	How   string
	// Stopped marks an entry that may not carry on.
	Stopped bool
	// WayForward is what clears the stop, empty on a branch that stops nothing.
	WayForward string
	// Branch and BranchState name a branch and how it stands against origin.
	Branch, BranchState string
}

// ReconcileFacts is what has been read of the origin reconcile.
// A field not yet read holds its zero value.
type ReconcileFacts struct {
	// Last is the read the caller has just made.
	Last PassStep
	// Wired marks a run with a reconcile.
	Wired bool
	// Unreachable marks a reconcile that could not reach origin.
	Unreachable bool
	// Entries and Branches are the report's entry and branch outcomes.
	Entries, Branches []OriginEntry
	// FollowUpWired marks a run that can word the step after a pair's removal.
	// FollowUpRead marks that it has, and FollowUp is that wording.
	FollowUpWired, FollowUpRead bool
	FollowUp                    string
}

// ReconcileStop judges a run from the origin reconcile's report.
// The first ended entry halts and the first stopped entry is Stuck, naming its way forward and the re-entry.
// Otherwise it returns the next read in Next.
// That is StepSettled when the run goes on, and StepWarnOriginUnreachable when it goes on unjudged.
func ReconcileStop(f ReconcileFacts) Stop {
	switch {
	case !f.Wired:
		return Stop{Next: StepSettled}
	case f.Last == StepStart:
		return Stop{Next: StepRunReconcile}
	case f.Unreachable:
		return Stop{Next: StepWarnOriginUnreachable}
	}
	for _, entry := range f.Entries {
		if entry.Ended {
			ended := "its board entry was removed from the board"
			if entry.How == "done" {
				ended = "its landing is done and its board entry is done"
			}
			return Stop{Kind: StopHalt, Reason: fmt.Sprintf(`origin ended this run: %s; way forward: pause the run, then run "lym cleanup --apply" from the prime, whose hub reconcile tears this pair down`, ended)}
		}
		if !entry.Stopped {
			continue
		}
		opening := "origin reconcile stopped this run"
		for _, branch := range f.Branches {
			if branch.WayForward != "" && branch.WayForward == entry.WayForward {
				opening += fmt.Sprintf(": branch %s is %s against origin", branch.Branch, branch.BranchState)
				break
			}
		}
		// A removal of the pair deletes the task worktree the resume runs in, so it takes its own follow-up.
		reentry := `then run "lym loom resume" in the task worktree`
		if f.FollowUpWired && strings.Contains(entry.WayForward, "lym fabric remove") {
			if !f.FollowUpRead {
				return Stop{Next: StepReadRemoveFollowUp}
			}
			if f.FollowUp != "" {
				reentry = f.FollowUp
			}
		}
		return Stop{Kind: StopStuck, Reason: fmt.Sprintf("%s; way forward: %s; %s", opening, entry.WayForward, reentry)}
	}
	return Stop{Next: StepSettled}
}

// ConfigNoticeFacts is what has been read about the task's per-worktree config changes.
type ConfigNoticeFacts struct {
	// TaskBranch and ParentBranch name the two branches.
	TaskBranch, ParentBranch string
	// ReadError is the failed read of the changes, nil when they were read.
	ReadError error
	// BeamLanding marks the landing of a beam.
	BeamLanding bool
	// BeamModule is the config module whose own keys are left out.
	BeamModule string
	// OwnKeys are the module's keys that are each worktree's own.
	// AccountKeys are those a beam's landing leaves out too.
	// CellsKey is the key whose whole subtree is the worktree's own.
	OwnKeys, AccountKeys []string
	CellsKey             string
	// Absent is the value a key holds where a revision does not hold it.
	Absent string
	// Files are the changed config files whose parent content was read.
	Files []ConfigFile
}

// ConfigFile is one changed config file, compared key by key.
type ConfigFile struct {
	// Path is the file's path.
	Path string
	// Keys are the keys the task changed away from both its fork point and its parent.
	Keys []ConfigKey
	// CompareError is the failed comparison, nil when the keys were compared.
	CompareError error
}

// ConfigKey is one changed key with its value at the fork point, the task tip and the parent.
type ConfigKey struct {
	Key, Base, Tip, Parent string
}

// ConfigChangeNotice composes the one-line notice about the task's per-worktree config changes.
// It returns "" when there is nothing to report.
// It leaves out the keys that are the worktree's own setting, whose values are never meant for the parent.
// A beam's landing also leaves out the account keys and every key neither the fork point nor the parent holds.
// A failed read or comparison is reported in the notice.
func ConfigChangeNotice(f ConfigNoticeFacts) string {
	oneLine := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	if f.ReadError != nil {
		return oneLine(fmt.Sprintf("loom: the config changes of task branch %q could not be read: %v; diff its config files against the parent branch %q by hand",
			f.TaskBranch, f.ReadError, f.ParentBranch))
	}

	var keyed, unread []string
	for _, file := range f.Files {
		module := strings.TrimSuffix(path.Base(file.Path), path.Ext(file.Path))
		if file.CompareError != nil {
			unread = append(unread, fmt.Sprintf("%s (module %s): %v", file.Path, module, file.CompareError))
			continue
		}
		var named []string
		for _, key := range file.Keys {
			ownKey := module == f.BeamModule && (slices.Contains(f.OwnKeys, key.Key) ||
				f.BeamLanding && slices.Contains(f.AccountKeys, key.Key) ||
				key.Key == f.CellsKey || strings.HasPrefix(key.Key, f.CellsKey+"."))
			if ownKey || f.BeamLanding && key.Base == f.Absent && key.Parent == f.Absent {
				continue
			}
			named = append(named, fmt.Sprintf("%s.%s: base %s, tip %s, parent %s", module, key.Key, key.Base, key.Tip, key.Parent))
		}
		if len(named) > 0 {
			keyed = append(keyed, fmt.Sprintf("%s (module %s): %s", file.Path, module, strings.Join(named, "; ")))
		}
	}

	var parts []string
	if len(keyed) > 0 {
		parts = append(parts, fmt.Sprintf("task branch %q changed per-worktree config keys since it forked from %q: %s; landing does not carry them to the parent branch, so re-apply each change meant for the parent on the parent's copy of the same file",
			f.TaskBranch, f.ParentBranch, strings.Join(keyed, "; ")))
	}
	if len(unread) > 0 {
		parts = append(parts, fmt.Sprintf("the config files of task branch %q changed since it forked from %q could not be compared key by key: %s; diff them against the parent branch by hand",
			f.TaskBranch, f.ParentBranch, strings.Join(unread, "; ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return oneLine("loom: " + strings.Join(parts, "; also, "))
}

// Blocker is one thing that still works under a beam: a local pair forked from it, or an open member entry.
// Pair marks a forked pair; for a member, HasPair marks a pair on this machine and Running a run in flight.
type Blocker struct {
	Slug    string
	Pair    bool
	HasPair bool
	Running bool
}

// LandFacts is what has been read for the land check of a beam.
type LandFacts struct {
	// Last is the read the caller has just made.
	Last PassStep
	// Wired marks a run that can read what works under it.
	Wired bool
	// Held marks that the parent already holds the task's work.
	Held bool
	// ReadError is the failed read of the blockers.
	ReadError error
	// Blockers are what still works under the beam.
	Blockers []Blocker
	// Beam is the beam's slug and ParentWorktree its parent's worktree.
	Beam, ParentWorktree string
	// Prefix opens the reason of a land halt.
	Prefix string
}

// LandHalt halts the landing of a beam while a blocker remains, naming each blocker's way forward,
// or the re-run when the blockers could not be read.
// It returns the next read in Next otherwise, which is StepSettled when the landing goes on.
// A landing already past its parent-side merge finishes whatever remains under the beam.
// No way forward names the landing of a member with `lym batten run`, which the landing hold refuses.
func LandHalt(f LandFacts) Stop {
	rerun := fmt.Sprintf("run `lym loom resume` in the beam's worktree %s", f.Beam)
	switch {
	case !f.Wired || f.Held:
		return Stop{Next: StepSettled}
	case f.Last == StepStart:
		return Stop{Next: StepReadBlockers}
	case f.ReadError != nil:
		return Stop{Kind: StopHalt, Reason: f.Prefix + fmt.Sprintf("could not read what still works under the beam %s: %v; %s", f.Beam, f.ReadError, rerun)}
	case len(f.Blockers) == 0:
		return Stop{Next: StepSettled}
	}

	// A cancel leaves a `draft` member, which still blocks the landing, so a member is then moved off the beam.
	moveOff := "move its `project` off the beam with `lym board upsert`"
	var ways []string
	for _, blocker := range f.Blockers {
		switch {
		case blocker.Pair:
			ways = append(ways, fmt.Sprintf("the pair %s was forked from the beam: end it with `lym batten cancel %s --remove`, run in the parent worktree %s", blocker.Slug, blocker.Slug, f.ParentWorktree))
		case blocker.HasPair:
			ways = append(ways, fmt.Sprintf("the open entry %s is a member of the beam: end it with `lym batten cancel %s --remove`, run in the parent worktree %s, then %s, since the cancel leaves a `draft` member, which still blocks the landing", blocker.Slug, blocker.Slug, f.ParentWorktree, moveOff))
		case blocker.Running:
			ways = append(ways, fmt.Sprintf("the open entry %s is a member of the beam with a run in flight and no pair on this machine: end it with `lym batten cancel %s --remove` on the machine holding its pair, which `lym batten status %s` there shows, then %s, since the cancel leaves a `draft` member, which still blocks the landing", blocker.Slug, blocker.Slug, blocker.Slug, moveOff))
		default:
			ways = append(ways, fmt.Sprintf("the open entry %s is a member of the beam with no run status: %s", blocker.Slug, moveOff))
		}
	}
	return Stop{Kind: StopHalt, Reason: f.Prefix + fmt.Sprintf("the beam %s cannot land while work remains under it; way forward: %s; then %s", f.Beam, strings.Join(ways, "; "), rerun)}
}

// ParentMergeFacts is what is known of a merge of the parent: the merge into the task, or the parent-side merge.
type ParentMergeFacts struct {
	// Last is the step the caller has just made; StepStart is before the parent-side merge.
	Last PassStep
	// ConfigSquash is the configured squash.
	// AtOnce marks a pull request the parent takes at once.
	// TrueMerge marks a landing that keeps the task's merge commits.
	ConfigSquash, AtOnce, TrueMerge bool
	// MergeError is the parent-side merge's failure, nil when it merged.
	MergeError error
	// MergeInRequired marks a failure asking for the parent to be merged in again, and Retried that it was.
	MergeInRequired, Retried bool
	// GuardDirty marks a merge guard refusing a dirty worktree.
	GuardDirty bool
	// UpToDate marks a merge that made no commit.
	UpToDate bool
	// HeadFailed marks a failed read of the parent's head after the merge.
	HeadFailed bool
	// ResolverStuck marks a merge into the task its resolver could not finish, with ResolverReason.
	ResolverStuck  bool
	ResolverReason string
}

// ParentMergeChoice is what a merge of the parent calls for.
type ParentMergeChoice struct {
	// Squash has the parent-side merge squash.
	Squash bool
	// MadeCommit marks that the parent's head is the run's own landing commit.
	MadeCommit bool
	// Next is the step that follows.
	Next PassStep
	// Stop ends the call when its Kind is not StopNone.
	Stop Stop
}

// ParentMergeOutcome picks what a merge of the parent calls for after f.Last.
func ParentMergeOutcome(f ParentMergeFacts) ParentMergeChoice {
	switch f.Last {
	case StepResolveMergeIn:
		if f.ResolverStuck {
			return ParentMergeChoice{Stop: Stop{Kind: StopStuck, Reason: f.ResolverReason}}
		}
		return ParentMergeChoice{Next: StepJudgedMergeIn}
	case StepJudgedMergeIn:
		if !f.UpToDate {
			return ParentMergeChoice{Next: StepReadMergeCommit}
		}
		return ParentMergeChoice{Next: StepWriteMergeRecord}
	case StepMergeParentSide:
		switch {
		case f.MergeError == nil:
			return ParentMergeChoice{Next: StepSettleLanding}
		case f.MergeInRequired && !f.Retried:
			return ParentMergeChoice{Next: StepRetryMerge}
		case f.GuardDirty:
			return ParentMergeChoice{Next: StepReasonDirtyParent}
		}
		return ParentMergeChoice{Stop: Stop{Kind: StopStuck, Reason: fmt.Sprintf("parent-side merge failed: %v", f.MergeError)}}
	case StepReadLandedHead:
		// A merge that was up to date made no commit, so its landing commit is found in the parent's history.
		return ParentMergeChoice{MadeCommit: !f.UpToDate && !f.HeadFailed}
	}
	// A parent that takes its pull request at once always squashes on GitHub,
	// so the parent-side merge squashes too, whatever the config says.
	// A true merge never squashes, since a squash would drop the merged commit from the parent's history.
	return ParentMergeChoice{Squash: (f.ConfigSquash || f.AtOnce) && !f.TrueMerge}
}
