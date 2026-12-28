// action.go holds the actions a rule lists, their closed set of kinds and the outcome each one ends in.

package fabriccore

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ActionKind is the kind of one action;
// the set is closed.
type ActionKind string

// Each kind's comment names the fields of an action that the kind reads,
// and it reads no other.
const (
	// ActionRefCreate creates the branch Ref at SHA on origin from Store's repository of the verb's pair:
	// Store, Origin, Ref and SHA.
	ActionRefCreate ActionKind = "ref_create"
	// ActionRefMove moves origin's branch Ref to SHA from the code worktree of the verb's pair, leased on Expect.
	// It goes through the engine's gate: Store, Origin, Ref, SHA and Expect.
	ActionRefMove ActionKind = "ref_move"
	// ActionRefDelete deletes the branch Ref of Store, on origin when Origin is set, through the engine's gate:
	// Store, Origin, Ref, Expect (the lease on origin), Owner, Parent, Dirt, LandedOn, MergedHead and Tag.
	// It produces Reached, and on origin Deleted and LeaseLost;
	// a refusal of the gate produces Refusal.
	// With Tracking it deletes only the local tracking ref of the branch Ref in the checkout at Path:
	// Store, Path, Ref and Tracking.
	ActionRefDelete ActionKind = "ref_delete"
	// ActionOwnerArchive archives the local tip of the checkout at Path under an owner archive tag.
	// It reads Path, Ref (the slug), Message (the side) and CommitUncommitted.
	// CommitUncommitted also archives uncommitted files at a commit of them made off the tip.
	// It produces Tag, empty when there was nothing to archive.
	ActionOwnerArchive ActionKind = "owner_archive"
	// ActionDropLocal moves the local branches of a pair onto origin's tips: Ref, the slug.
	ActionDropLocal ActionKind = "drop_local"
	// ActionTakeoverLand lands the takeover entry Entry of the run Ref on the records worktree at Path of the pair Slug:
	// Path, Slug, Ref and Entry.
	// It produces Landing.
	ActionTakeoverLand ActionKind = "takeover_land"
	// ActionTakeoverEntryCommit writes the takeover entry Entry into the status record Paths[0] under the lock Lock.
	// It commits the entry in the records worktree at Path: Path, Paths, Message, Lock and Entry.
	ActionTakeoverEntryCommit ActionKind = "takeover_entry_commit"
	// ActionTakeoverPush pushes the takeover entry's commit: Path.
	ActionTakeoverPush ActionKind = "takeover_push"
	// ActionTakeoverReplay drops the entry commit and replays the other local commits onto origin's tip:
	// Path, SHA (the tip the entry was committed onto), Ref (origin's tip), Commits and Paths.
	// Paths are those that differ from origin's tip,
	// and the replay refuses to overwrite them while they hold changes.
	ActionTakeoverReplay ActionKind = "takeover_replay"
	// ActionTakeoverEntryDrop moves the branch back to the tip it held before the entry commit: Path and SHA.
	ActionTakeoverEntryDrop ActionKind = "takeover_entry_drop"
	// ActionUpstreamFastForward moves the checkout at Path to SHA, or to its upstream tip when SHA is empty and it has one:
	// Path, SHA and Unrecorded.
	ActionUpstreamFastForward ActionKind = "upstream_fast_forward"
	// ActionHandOverMarkDrop removes this machine's hand-over mark: Ref, the slug.
	ActionHandOverMarkDrop ActionKind = "hand_over_mark_drop"
	// ActionOwnerTag tags a commit in the repository at Path and pushes the tag to origin:
	// Path, Ref (the tag), SHA and Message (the side).
	ActionOwnerTag ActionKind = "owner_tag"
	// ActionParentReset resets the parent branch checked out at Path under an archive tag, through the engine's gate:
	// Path, SHA (the upstream) and Ref (the tag).
	ActionParentReset ActionKind = "parent_reset"
	// ActionNoticePost posts a notice about the run Slug: Message (the line), Ref (the topic) and Slug.
	ActionNoticePost ActionKind = "notice_post"
	// ActionHandOverMarkWrite writes this machine's hand-over mark of the run Slug:
	// Slug, Ref (the machine) and Message (the entry's time).
	ActionHandOverMarkWrite ActionKind = "hand_over_mark_write"
	// ActionTag tags SHA as the archive tag Ref in Store's repository, touching no remote: Store, Ref and SHA.
	// A Local tag is the set-aside tag of SHA for the run Slug instead, made in the repository at Path when it is set:
	// Store, Path, Slug and SHA.
	// It produces that tag's name in Tag.
	ActionTag ActionKind = "tag"
	// ActionPush pushes a refspec to origin: Store, Refspec and Expect.
	// With Path it runs the rebase-free push of the checkout there instead: Store, Path, Ref and SHA.
	// A set SHA sends the branch Ref nothing past that commit.
	ActionPush ActionKind = "push"
	// ActionWorktreeAdd adds a worktree over the branch Ref: Store, Path, Ref, NewBranch, Origin and SHA.
	// A records worktree goes over an existing branch and gets its lock directory.
	// A code worktree creates its branch under NewBranch:
	// tracking origin's copy with Origin, at SHA when set, and else at the checkout's HEAD.
	ActionWorktreeAdd ActionKind = "worktree_add"
	// ActionWorktreeRemove removes the worktree at Path from Store's repository through the engine's gate:
	// Store, Path, Owner, Dirt, Force and Fallback.
	// Fallback removes the directory itself when git declines and the repository still registers the worktree,
	// or when git dropped the registration and the directory still stands.
	// With Slug it tears down that pair's worktree in Store instead: Store, Path, Ref, Slug and Force.
	// The code worktree loses its links first and produces LinksRemoved and PathLeft;
	// the records worktree goes with its local branch Ref.
	ActionWorktreeRemove ActionKind = "worktree_remove"
	// ActionLeftoverRemove removes the directory at Path that a late writer refilled after the worktree there was removed:
	// Store, Path and Slug.
	// An absent path, and one its repository registers as a worktree, are left alone.
	ActionLeftoverRemove ActionKind = "leftover_remove"
	// ActionAnchorWrite writes the anchor marker of the worktree at Path: Path and Paths.
	ActionAnchorWrite ActionKind = "anchor_write"
	// ActionExcludeWrite seeds the exclude entries of the records artifacts in the worktree at Path: Path.
	ActionExcludeWrite ActionKind = "exclude_write"
	// ActionCommit commits Paths in the records worktree at Path, scoped to the anchor of the layout of Fork at Anchor:
	// Store, Path, Paths, Message, Fork and Anchor.
	// With no Fork it commits Paths in the records worktree of the verb's own pair, scoped to that pair's anchor:
	// Store, Paths and Message.
	// With Slug it commits that pair's pending records instead: Slug, Ref, the pair's task branch, and Local.
	// Local makes one attempt at the records write lock.
	// Of StoreCode it stages and commits Paths in the code worktree of the verb's pair instead: Store, Paths and Message.
	// Of StoreBolt it commits Paths in the board checkout at Path, whose board write lock the verb holds:
	// Store, Path, Paths and Message.
	// A commit with Slug or with no Fork produces Committed, and one of StoreCode or StoreBolt produces Commit too.
	ActionCommit ActionKind = "commit"
	// ActionPendingWrite writes the pending record at Path: Path and Message, the record's content.
	ActionPendingWrite ActionKind = "pending_write"
	// ActionPendingClear removes the pending record at Path: Path.
	ActionPendingClear ActionKind = "pending_clear"
	// ActionWait waits: Delay.
	ActionWait ActionKind = "wait"
	// ActionSeamCall calls the seam named Seam with what that seam takes: Seam, Store, Job, Teardown, Ref and Path.
	// The rejection retry seam retries the rejected push of the checkout at Path.
	// The push side seam pushes the side Store of the checkout at Path once.
	// The teardown seam produces Report.
	// The teardown child and pair hand-over seams produce RemoteRan, RemoteHandedOff, Remote and RemoteErr.
	// The discard origin seam produces Discard.
	// The worktree made seam is told of the code worktree at Path.
	ActionSeamCall ActionKind = "seam_call"
	// ActionMergeRecordWrite writes the merge record: Record and Ref.
	// A Ref is the conclude commit that the record now holds,
	// and writing it reports that commit.
	ActionMergeRecordWrite ActionKind = "merge_record_write"
	// ActionMergeRecordDelete removes the merge record and reads no field.
	ActionMergeRecordDelete ActionKind = "merge_record_delete"
	// ActionMergeStart starts the merge of the record's code source, squashing as the record says: Record.
	// It produces Attempt.
	ActionMergeStart ActionKind = "merge_start"
	// ActionMergeConclude commits the started merge on the code side: Record, and Message, empty for git's own.
	// It produces Commit.
	ActionMergeConclude ActionKind = "merge_conclude"
	// ActionMergeReset resets the code checkout to its commit before the merge, through the engine's gate: SHA.
	// It goes over tracked changes, since those are the merge's own, and tells no worktree seam of the move.
	ActionMergeReset ActionKind = "merge_reset"
	// ActionCorrespondenceWrite records which two commits belong together: SHA, the code one, and RecordsSHA.
	ActionCorrespondenceWrite ActionKind = "correspondence_write"
	// ActionCorrespondenceCommit commits an empty records commit that names a code commit: SHA.
	// It records the two as belonging together, and leaves staged records paths staged and out of the commit.
	// The verb must hold the records write lock.
	// It produces Commit.
	ActionCorrespondenceCommit ActionKind = "correspondence_commit"
	// ActionStageResolved stages resolved conflict paths in one side's checkout: Store and Paths.
	ActionStageResolved ActionKind = "stage_resolved"
	// ActionStageTracked stages every tracked change in the code checkout and reads no field.
	ActionStageTracked ActionKind = "stage_tracked"
)

// Action is one step of an action list.
type Action struct {
	Kind  ActionKind
	Store Store
	// Origin reports that the ref change is made on origin and not locally.
	Origin bool
	Ref    string
	SHA    string
	// Expect is the tip a lease expects the ref to hold.
	Expect  string
	Refspec string
	Path    string
	Paths   []string
	Message string
	Delay   time.Duration
	Seam    string
	// CommitUncommitted asks an archive to take a worktree's uncommitted files too.
	CommitUncommitted bool
	Record            *MergeRecord
	// AllowEmpty asks a weft commit for an empty commit when nothing is staged.
	AllowEmpty bool
	RecordsSHA string
	// Owner is the proof of ownership a destructive action presents to the engine's gate.
	Owner Ownership
	// Dirt is the check of work to lose that the gate runs before a destructive action.
	Dirt Dirtiness
	// Force lets a destructive action through the gate's check of work to lose, and through no other check.
	Force bool
	// Fallback asks a worktree removal to remove the directory itself when git declines it or leaves it behind.
	Fallback bool
	// Slug is the pair a commit, tag or removal acts on as a whole:
	// a commit of its pending records, a set-aside tag of its records tip, a teardown of its worktree,
	// or the removal of a directory refilled at its task worktree's path.
	Slug string
	// Local marks a pair's commit or tag of a run that waits on no other writer and keeps its records tip under a local tag.
	// On an ActionWeftBranchResolve it leaves origin unconsulted.
	Local bool
	// Undo marks an action that undoes what an earlier action of the same run did, after a failure.
	// Its own failure is reported plainly and a refusal of it is logged, since the run returns the first failure.
	Undo bool
	// Unrecorded marks an action whose runner makes its effect without a mutation entry.
	Unrecorded bool
	// Parent is the branch a pair lands on, which a branch delete owned as the pair's code branch never takes.
	Parent string
	// LandedOn is the ref a branch delete's check of unlanded work compares the branch against.
	// When it is empty, the check compares against no ref and passes no branch as landed.
	LandedOn string
	// MergedHead is the head commit of a merged pull request from the branch, empty for none.
	// The check of unlanded work on origin passes a tip equal to it.
	MergedHead string
	// Tag is the archive tag that a branch delete's check of work to lose finds covering the branch's tip.
	Tag string
	// Job is the remote job a teardown seam call runs or hands over.
	Job *TeardownJob
	// Teardown is what the seam call that removes an ended run's local pair is asked.
	Teardown *fabriclayout.EndedTeardown
	// Entry is the takeover entry a landing writes.
	Entry *fabriclayout.TakeoverEntry
	// Lock is the lock file a write of a status record takes.
	Lock string
	// Commits are the commits a replay puts back, oldest first.
	Commits []string
	// NewBranch asks a code worktree add to create its branch.
	NewBranch bool
	// Fork is the worktree at whose layout a step building or undoing a new pair runs.
	// Anchor is the anchor it takes there, empty for that worktree's own.
	// With no Fork, Anchor is the anchor of the verb's worktree that a wiring step or a workspace regeneration acts at.
	// A change of anchor also moves records content to it.
	Fork   string
	Anchor string
	// FromAnchor is the anchor a change of anchor moves records content from.
	FromAnchor string
	// MoveRecord is the record a move record write puts down.
	MoveRecord *fabriclayout.MoveRecord
	// Tracking asks a branch delete to delete the local tracking ref alone.
	Tracking bool
	// LookErr is the failed look for the directory a move relocates, which the move then fails with.
	LookErr error
	// OriginRecord is the origin record a new pair gets.
	OriginRecord *fabriclayout.Origin
	// CodeBranch is the code branch whose records branch a delete owned as a pair's records branch must be.
	CodeBranch string
	// Clone is the request of the clone a step on the hub belongs to, which that step's refusals spell.
	Clone *fabriclayout.CloneOptions
	// OneRepository marks a clone step on a records store that shares one repository with the code.
	OneRepository bool
	// Ended are the runs origin ended, as EndedSetNext returns them.
	// A records replay keeps their commits under a local tag instead of replaying them.
	Ended map[string]string
	// Content is the bytes a write puts down.
	Content []byte
	// Guarded asks a records pull to check the stops a pull checks before it moves, and to log a failure instead of failing.
	// It asks a replay's release to keep the tag of a starting tip that nothing else holds.
	Guarded bool
	// Before is the commit a by-entry apply reads each file's earlier side at,
	// and the tip a replay's pick moves the branch from.
	// Base is the merge base such an apply reads its base at, which the tag of a replay's starting tip also names.
	// On a board records replay it is the commit a realign counts and applies the local commits from.
	Before string
	Base   string
	// Chain is the commits an ActionBoltSquashImport writes, oldest first, each with its tree, identities and message.
	Chain []ChainCommit
	// KeptTip is the commit the first of Chain's commits goes on top of, empty for a chain that starts a history.
	KeptTip string
}

// Ownership names the proof of ownership a destructive action presents to the engine's gate.
// The zero value is no proof, which the gate refuses.
type Ownership string

const (
	// OwnedRegistered is a worktree that the store's repository registers as a linked worktree.
	OwnedRegistered Ownership = "registered"
	// OwnedCreated is what this verb call created itself, named by the action's Path or Ref.
	OwnedCreated Ownership = "created"
	// OwnedManaged is a pair's records branch: never the primary records branch, and checked out nowhere.
	OwnedManaged Ownership = "managed"
	// OwnedPairCode is exactly the pair's code branch Ref, which is never Parent.
	OwnedPairCode Ownership = "pair_code"
	// OwnedPairRecords is exactly the records branch of the pair's code branch CodeBranch.
	// The records scheme constructs that name,
	// and it is never the primary records branch.
	OwnedPairRecords Ownership = "pair_records"
)

// Dirtiness names the check of work to lose that the engine's gate runs before a destructive action.
// The zero value is no check, which the gate refuses.
type Dirtiness string

const (
	// DirtyTracked refuses uncommitted changes to tracked files of the target worktree.
	DirtyTracked Dirtiness = "tracked"
	// DirtyNone checks nothing, for a target that is this verb call's own creation and holds no work.
	DirtyNone Dirtiness = "none"
	// DirtyCheckedOut refuses a branch that a worktree has checked out.
	DirtyCheckedOut Dirtiness = "checked_out"
	// DirtyUnlandedRemoteTip refuses origin's tip, leased by Expect, when three things are true of it:
	// it holds work no other ref holds, it is not MergedHead, and it has not landed on LandedOn.
	// It has landed when LandedOn is not empty and merging the tip into it would change nothing.
	DirtyUnlandedRemoteTip Dirtiness = "unlanded_remote_tip"
	// DirtyUnlandedWork refuses a local branch that a worktree has checked out,
	// or that holds commits no other ref holds unless merging it into a non-empty LandedOn changes nothing.
	DirtyUnlandedWork Dirtiness = "unlanded_work"
	// DirtyArchived refuses a branch whose tip the archive tag Tag does not cover:
	// locally the tip must be the tag's commit or an ancestor of it,
	// and on origin the delete is leased by Expect.
	DirtyArchived Dirtiness = "archived"
)

// groupOutcomes splits outcomes over groups, action lists run one after another, each until its first failure.
// It returns the outcomes of each group that ran, and the index of the first group that has not run.
func groupOutcomes(outcomes []Outcome, groups [][]Action) (ran [][]Outcome, next int) {
	rest := outcomes
	for next < len(groups) && len(rest) > 0 {
		n := 0
		for n < len(groups[next]) && n < len(rest) {
			n++
			if rest[n-1].Class != OutcomeDone {
				break
			}
		}
		ran = append(ran, rest[:n])
		rest = rest[n:]
		next++
	}
	return ran, next
}

// lastFailed reports whether the action run last did not succeed.
func lastFailed(snapshot Snapshot) bool {
	n := len(snapshot.Outcomes)
	return n > 0 && snapshot.Outcomes[n-1].Class != OutcomeDone
}

// countRun returns how many of the actions run so far match.
func countRun(snapshot Snapshot, match func(Action) bool) int {
	count := 0
	for _, outcome := range snapshot.Outcomes {
		if match(outcome.Action) {
			count++
		}
	}
	return count
}

// OutcomeClass is the class an action's result falls in.
type OutcomeClass string

const (
	// OutcomeDone is an action that succeeded.
	OutcomeDone OutcomeClass = "done"
	// OutcomeRejected is a ref change or push that the receiving side rejected.
	OutcomeRejected OutcomeClass = "rejected"
	// OutcomeAuthRefused is a refusal to authenticate or authorize.
	OutcomeAuthRefused OutcomeClass = "auth_refused"
	// OutcomeTransportFailure is a failure to reach or finish talking to the other side.
	OutcomeTransportFailure OutcomeClass = "transport_failure"
	// OutcomeDestructiveRefusal is a destructive step that its guard refused.
	OutcomeDestructiveRefusal OutcomeClass = "destructive_refusal"
	// OutcomeAnchorStop is a stop on an anchor marker that does not allow the step.
	OutcomeAnchorStop OutcomeClass = "anchor_stop"
	// OutcomeFailed is any other failure.
	OutcomeFailed OutcomeClass = "failed"
)

// Outcome is what one action ended in.
type Outcome struct {
	Action Action
	Class  OutcomeClass
	// Detail is the error text of a failed action.
	Detail string
	// Err is the error a failed action ended in, nil for one that succeeded.
	// A verb that fails on an action returns it unchanged, so its caller can test it with errors.Is or errors.As.
	Err error
	// Produced holds the facts the action's runner produced, in the fields its kind sets.
	Produced Produced
}

// Produced holds the facts a runner produces beside its outcome.
// Each field's comment names the kinds that set it,
// and a kind sets no other.
type Produced struct {
	// Reached reports that an ActionRefDelete found its store's repository, so a failure is the delete's own.
	Reached bool
	// Deleted reports that an ActionRefDelete on origin deleted the branch;
	// a branch origin did not hold is not deleted.
	Deleted bool
	// Refusal is the reason the gate refused an ActionRefDelete, empty when it did not refuse.
	Refusal string
	// LeaseLost reports that an ActionRefDelete on origin failed because origin's tip moved off Expect.
	LeaseLost bool
	// Discard is the snapshot the ActionSeamCall of SeamDiscardOrigin ended its flow on.
	Discard *Snapshot
	// Created reports that a forward ActionRecordsSwitch forked or adopted the records branch.
	// It holds even when the switch then failed.
	Created bool
	// Committed reports that an ActionCommit with Slug or with no Fork, or an ActionWeftCommit, made a commit.
	Committed bool
	// Tag is the set-aside tag a Local ActionTag made, or the owner archive tag an ActionOwnerArchive pushed.
	Tag string
	// WithheldTag is the owner archive tag an ActionOwnerArchive kept on this machine over a secret.
	WithheldTag string
	// Landing is the snapshot the landing flow of an ActionTakeoverLand ended on.
	Landing *Snapshot
	// LinksRemoved counts the links an ActionWorktreeRemove of a pair's code worktree swept.
	// PathLeft reports that the worktree's path was present right after its removal.
	LinksRemoved int
	PathLeft     bool
	// BranchExists reports that an ActionWeftBranchResolve found the records branch.
	// BranchFromOrigin reports that it adopted the branch from origin.
	BranchExists     bool
	BranchFromOrigin bool
	// RestoredLockDir is the lock directory an ActionLockDirRestore created, empty when one stood.
	RestoredLockDir string
	// Anchor is the anchor an ActionAnchorRecord left the adopted records branch recording.
	Anchor string
	// Tracked reports that the start point of an ActionRecordsFork tracks run records.
	Tracked bool
	// RepointedDetail names the junctions an ActionJunctionWire of a pair re-pointed.
	// ScratchDetail is the note an ActionScratchLink left.
	RepointedDetail string
	ScratchDetail   string
	// Report is what the ActionSeamCall of SeamTeardown reported;
	// its Error is the error the teardown ended in.
	Report *fabriclayout.TeardownReport
	// RemoteRan reports that the ActionSeamCall of SeamTeardownChild ran the remote steps in process.
	// RemoteHandedOff reports that it handed them to a detached child.
	RemoteRan       bool
	RemoteHandedOff bool
	// Remote is what the remote steps that ran in process reported, and RemoteErr the failure that stopped them.
	Remote    TeardownOutcome
	RemoteErr error
	// RemoteThen is what the remote steps of the handed job's follow-up reported, when they ran in process.
	RemoteThen TeardownOutcome
	// Pulled is what an ActionBoardPull or an ActionPairPull returned.
	Pulled *HubSidePull
	// Paths are the conflicting paths an ActionRecordsReplay or an ActionReplayPick stopped on,
	// or the uncommitted paths that refused an ActionRecordsReplay.
	// PathsErr is the failure of the read of those uncommitted paths.
	Paths    []string
	PathsErr error
	// Warning is the worktree event that an ActionResetHard failed to deliver, empty when none failed.
	Warning string
	// Commit is the new commit of an ActionReanchorCommit, ActionWeftCommit, StoreCode ActionCommit or ActionMergeConclude.
	Commit string
	// Attempt is the MergeOutcome string an ActionMergeStart ended in.
	Attempt string
	// Dropped are the picks an ActionReplayPick dropped because they became empty.
	Dropped []string
	// MoveFailed reports that git failed to move the branch of an ActionReplayPick,
	// and that files of the move may lie in the checkout.
	MoveFailed bool
	// Applied is what each replayer answered an ActionByEntryApply, in the order they ran;
	// a failed apply holds the answers of the replayers that ran before the failure.
	Applied []ReplayApplied
}

// FirstFailure returns the first outcome that did not succeed, and whether there is one.
func FirstFailure(snapshot Snapshot) (Outcome, bool) {
	for _, outcome := range snapshot.Outcomes {
		if outcome.Class != OutcomeDone {
			return outcome, true
		}
	}
	return Outcome{}, false
}

// LastFailure returns the outcome of the action run last when it did not succeed, and whether it failed.
func LastFailure(snapshot Snapshot) (Outcome, bool) {
	if !lastFailed(snapshot) {
		return Outcome{}, false
	}
	return snapshot.Outcomes[len(snapshot.Outcomes)-1], true
}
