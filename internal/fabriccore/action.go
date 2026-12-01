// action.go holds the actions a rule lists, their closed set of kinds and the outcome each one ends in.

package fabriccore

import "time"

// ActionKind is the kind of one action; the set is closed.
type ActionKind string

// Each kind's comment names the fields of an action that the kind reads, and it reads no other.
const (
	// ActionRefCreate creates a ref: Store, Origin, Ref and SHA.
	ActionRefCreate ActionKind = "ref_create"
	// ActionRefMove moves a ref: Store, Origin, Ref, SHA and Expect.
	ActionRefMove ActionKind = "ref_move"
	// ActionRefDelete deletes a ref: Store, Origin, Ref and Expect.
	// A side's push deletes its own branch's tracking ref with Store alone.
	ActionRefDelete ActionKind = "ref_delete"
	// ActionOwnerArchive archives the local tip of the checkout at Path under an owner archive tag.
	// It reads Path, Ref (the slug), Message (the side) and CommitUncommitted.
	// CommitUncommitted also archives uncommitted files at a commit of them made off the tip.
	ActionOwnerArchive ActionKind = "owner_archive"
	// ActionDropLocal moves the local branches of a pair onto origin's tips: Ref, the slug.
	ActionDropLocal ActionKind = "drop_local"
	// ActionTakeoverLand writes and pushes the takeover entry on the records worktree at Path: Path.
	ActionTakeoverLand ActionKind = "takeover_land"
	// ActionTakeoverEntryCommit writes the takeover entry and commits it: Path, Paths and Message.
	ActionTakeoverEntryCommit ActionKind = "takeover_entry_commit"
	// ActionTakeoverPush pushes the takeover entry's commit: Path.
	ActionTakeoverPush ActionKind = "takeover_push"
	// ActionTakeoverReplay drops the entry commit and replays the other local commits onto origin's tip:
	// Path, SHA (the tip the entry was committed onto) and Ref (origin's tip).
	ActionTakeoverReplay ActionKind = "takeover_replay"
	// ActionTakeoverEntryDrop moves the branch back to the tip it held before the entry commit: Path and SHA.
	ActionTakeoverEntryDrop ActionKind = "takeover_entry_drop"
	// ActionUpstreamFastForward moves the checkout at Path to its upstream tip, when it has one: Path.
	ActionUpstreamFastForward ActionKind = "upstream_fast_forward"
	// ActionHandOverMarkDrop removes this machine's hand-over mark: Ref, the slug.
	ActionHandOverMarkDrop ActionKind = "hand_over_mark_drop"
	// ActionOwnerTag tags a commit in the repository at Path and pushes the tag to origin:
	// Path, Ref (the tag), SHA and Message (the side).
	ActionOwnerTag ActionKind = "owner_tag"
	// ActionParentReset resets the parent branch checked out at Path under an archive tag:
	// Path, SHA (the upstream) and Ref (the tag).
	ActionParentReset ActionKind = "parent_reset"
	// ActionNoticePost posts a notice: Message (the line) and Ref (the topic).
	ActionNoticePost ActionKind = "notice_post"
	// ActionHandOverMarkWrite writes this machine's hand-over mark: Ref (the machine) and Message (the entry's time).
	ActionHandOverMarkWrite ActionKind = "hand_over_mark_write"
	// ActionTag tags a commit: Store, Origin, Ref and SHA.
	ActionTag ActionKind = "tag"
	// ActionPush pushes a refspec to origin: Store, Refspec and Expect.
	ActionPush ActionKind = "push"
	// ActionWorktreeAdd adds a worktree: Store, Path, Ref and SHA, the start point of a branch the add creates.
	ActionWorktreeAdd ActionKind = "worktree_add"
	// ActionWorktreeRemove removes a worktree: Store and Path.
	ActionWorktreeRemove ActionKind = "worktree_remove"
	// ActionAnchorWrite writes the anchor marker of the worktree at Path: Path and Paths.
	ActionAnchorWrite ActionKind = "anchor_write"
	// ActionExcludeWrite writes the exclude entries of the worktree at Path: Path and Paths.
	ActionExcludeWrite ActionKind = "exclude_write"
	// ActionCommit commits the scoped pathspec Paths in the worktree at Path: Store, Path, Paths, Message and SHA.
	// A set SHA is the code tip the commit's Warp-SHA trailer names.
	ActionCommit ActionKind = "commit"
	// ActionPendingWrite writes the pending record at Path: Path and Message, the record's content.
	ActionPendingWrite ActionKind = "pending_write"
	// ActionPendingClear removes the pending record at Path: Path.
	ActionPendingClear ActionKind = "pending_clear"
	// ActionWait waits: Delay.
	ActionWait ActionKind = "wait"
	// ActionSeamCall calls the seam named Seam: Seam.
	ActionSeamCall ActionKind = "seam_call"
	// ActionMergeRecordWrite writes the merge record: Record and Ref.
	// A Ref is the conclude commit that the record now holds, and writing it reports that commit.
	ActionMergeRecordWrite ActionKind = "merge_record_write"
	// ActionMergeRecordDelete removes the merge record and reads no field.
	ActionMergeRecordDelete ActionKind = "merge_record_delete"
	// ActionMergeStart starts the merge of the record's code source, squashing as the record says:
	// Record and NoFastForward.
	ActionMergeStart ActionKind = "merge_start"
	// ActionMergeConclude commits the started merge on the code side: Message, empty for git's own.
	ActionMergeConclude ActionKind = "merge_conclude"
	// ActionMergeReset resets the code checkout to its commit before the merge: SHA.
	ActionMergeReset ActionKind = "merge_reset"
	// ActionFastForward fast-forwards the code checkout: SHA.
	ActionFastForward ActionKind = "fast_forward"
	// ActionCorrespondenceWrite records which two commits belong together: SHA, the code one, and RecordsSHA.
	ActionCorrespondenceWrite ActionKind = "correspondence_write"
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
	// NoFastForward asks a merge start for a merge commit where a fast-forward would do.
	NoFastForward bool
	// AllowEmpty asks a weft commit for an empty commit when nothing is staged.
	AllowEmpty bool
	RecordsSHA string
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

// OutcomeClass is the class an action's result falls in, which a rule decides on.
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
}
