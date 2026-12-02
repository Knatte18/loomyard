// removal.go holds the rules of removing a pair: its refusals, its action list, its remote job and its result.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The fields a removal reads.
const (
	// FieldPair is what is left of the pair locally and the hub's prime name.
	FieldPair Field = "pair"
	// FieldPairMerge is the pair's merge probes.
	FieldPairMerge Field = "pair_merge"
	// FieldRemoveDirtiness is the uncommitted changes of both worktrees.
	FieldRemoveDirtiness Field = "remove_dirtiness"
	// FieldPairOrigin is the name origin holds the pair under.
	FieldPairOrigin Field = "pair_origin"
	// FieldTaskBranchDelete is what the delete of the local task branch reported.
	FieldTaskBranchDelete Field = "task_branch_delete"
	// FieldRemovedPair is what is left once the worktrees were removed.
	FieldRemovedPair Field = "removed_pair"
)

// SeamTeardownChild names the seam call that hands a removal's remote job to its teardown child.
const SeamTeardownChild = "teardown_child"

// RemoveFacts is what is read for removing one pair.
type RemoveFacts struct {
	Slug   string
	Force  bool
	Remote bool
	// LocalMode is a removal that runs no origin step and waits on no other writer.
	LocalMode bool
	// PrimeName is the name of the hub's prime worktree, empty when it could not be read.
	PrimeName string
	// Worktree is the code worktree the removal runs from.
	Worktree string
	// TaskPath is where the pair's task worktree sits.
	TaskPath string
	// Rerun is the command that retries the removal, empty when its caller named none.
	Rerun        string
	OriginRemote string

	// PairRead reports that Pair was read.
	PairRead bool
	Pair     PairFacts
	// OriginRead reports that origin was asked for the pair; OnOrigin is the branch name origin holds, empty for none.
	OriginRead bool
	OnOrigin   string
	// MergeRead reports that the two merge probes were read.
	MergeRead bool
	// MergeBlocked reports a merge in progress in the pair, and MergeSourceInFlight one elsewhere that consumes it.
	MergeBlocked        bool
	MergeSourceInFlight bool
	// DirtinessRead reports that the two dirtiness facts were read.
	DirtinessRead bool
	TaskDirty     bool
	// SiblingDirtyPaths are the sibling worktree's uncommitted paths outside the record pathspec.
	SiblingDirtyPaths []string

	// ParentBranch is the pair's recorded parent, empty when no record could be read.
	ParentBranch string
	// RecordsHold is the records commit no push may carry, empty when none is held.
	RecordsHold string
	// RecordPaths are the record pathspec entries present in the sibling worktree.
	RecordPaths []string
	// RecordsHasOrigin and RecordsOriginError say whether the records store has an origin and why not.
	RecordsHasOrigin   bool
	RecordsOriginError string
	// RecordsTip is the local records branch's tip, empty when there is no local branch.
	RecordsTip string
	// HeldTip is the first parent of the held records commit, read once the pending records are committed.
	HeldTip string
	// RecordsCommitted reports that the pending records were committed.
	RecordsCommitted bool

	// LinksRemoved counts the junctions swept from the task worktree.
	LinksRemoved int
	// TaskPathLeft reports that the task worktree path was present right after the worktree's removal.
	TaskPathLeft bool
	// SiblingPathLeft and SiblingBranchLeft report what of the sibling is left after the removals.
	SiblingPathLeft   bool
	SiblingBranchLeft bool
	// SetAsideTag is the local tag a local removal kept the records tip under.
	SetAsideTag string
	// TaskBranchDeleted and TaskBranchKeptReason are what the delete of the local task branch reported.
	TaskBranchDeleted    bool
	TaskBranchKeptReason string
	// RefillKept reports that a directory refilled at the task worktree's path could not be deleted.
	RefillKept bool
}

// PairFacts is what of a pair is on disk or in the local refs.
type PairFacts struct {
	// TaskWorktree is a task worktree that is a registered linked worktree.
	TaskWorktree bool
	// StrayPath is something at the task worktree's location that is no registered linked worktree.
	StrayPath       bool
	SiblingWorktree bool
	TaskBranch      bool
	SiblingBranch   bool
	// WarpBranch is the pair's task branch as read from the pair.
	WarpBranch string
}

// Remains reports whether a worktree or local branch of the pair is left, the parts that name its task branch.
func (p PairFacts) Remains() bool {
	return p.TaskWorktree || p.SiblingWorktree || p.TaskBranch || p.SiblingBranch
}

// RemoveRefusalKind is why a removal is refused; the set is closed.
type RemoveRefusalKind string

// The kinds of removal refusal.
const (
	RemoveRefusalPrime        RemoveRefusalKind = "prime"
	RemoveRefusalNotFound     RemoveRefusalKind = "not_found"
	RemoveRefusalOriginUnread RemoveRefusalKind = "origin_unread"
	RemoveRefusalMerge        RemoveRefusalKind = "merge_in_progress"
	RemoveRefusalTaskDirty    RemoveRefusalKind = "task_dirty"
	RemoveRefusalSiblingDirty RemoveRefusalKind = "sibling_dirty"
)

// RemoveRefusal is the refusal of a removal and the text it reports.
type RemoveRefusal struct {
	Kind RemoveRefusalKind
	Text string
}

// RefuseRemoval answers the next read a removal's refusals need, or the refusal.
// An answer holding nothing, with a nil refusal, lets the removal go ahead.
// Origin is asked only for a pair with no worktree or local branch left.
// The merge probes are asked only once the pair is found and is not the prime.
// Dirtiness is asked only once every other refusal passed and force is unset.
func RefuseRemoval(snapshot Snapshot) (Answer, *RemoveRefusal) {
	facts := snapshot.Remove
	refuse := func(kind RemoveRefusalKind, text string) (Answer, *RemoveRefusal) {
		return Answer{}, &RemoveRefusal{Kind: kind, Text: text}
	}
	switch {
	case len(snapshot.ReadFailures) > 0:
		// A failed read never passes for a pair that origin lacks.
		return refuse(RemoveRefusalOriginUnread, snapshot.ReadFailures[0].Detail)
	case !facts.PairRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldPair}}, nil
	case facts.PrimeName != "" && facts.Slug == facts.PrimeName:
		return refuse(RemoveRefusalPrime, fmt.Sprintf("refusing to remove %q: it is this hub's prime worktree — the warp repository itself, not a pair; remove the whole hub directory instead if that is what you meant", facts.Slug))
	case !facts.Pair.Remains() && !facts.OriginRead:
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldPairOrigin}}, nil
	case !facts.Pair.Remains() && facts.OnOrigin == "":
		if facts.Pair.StrayPath {
			return refuse(RemoveRefusalNotFound, fmt.Sprintf("nothing of %q remains, and %s exists at the pair location but is not a linked worktree of this repo, so it was left alone", facts.Slug, facts.TaskPath))
		}
		return refuse(RemoveRefusalNotFound, fmt.Sprintf("nothing of %q remains", facts.Slug))
	case !facts.MergeRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldPairMerge}}, nil
	case facts.MergeBlocked || facts.MergeSourceInFlight:
		return refuse(RemoveRefusalMerge, `a merge is in progress; run "lym fabric merge --continue" or "lym fabric merge --abort" first`)
	case facts.Force:
		return Answer{}, nil
	case !facts.DirtinessRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldRemoveDirtiness}}, nil
	case facts.TaskDirty:
		return refuse(RemoveRefusalTaskDirty, "worktree has uncommitted changes; use --force")
	case len(facts.SiblingDirtyPaths) > 0:
		return refuse(RemoveRefusalSiblingDirty, fmt.Sprintf("weft worktree has uncommitted changes outside the record pathspec (%s); commit or remove them, or use --force", strings.Join(facts.SiblingDirtyPaths, ", ")))
	}
	return Answer{}, nil
}

// SiblingDirtPathspec returns the pathspec of a records worktree's uncommitted paths that refuse a removal:
// the whole worktree but the record pathspec at anchorRel, whose changes the removal commits.
func SiblingDirtPathspec(anchorRel string, recordNames []string) []string {
	pathspec := []string{"."}
	for _, path := range fabriclayout.ScopedPathspec(anchorRel, recordNames) {
		pathspec = append(pathspec, ":(exclude)"+filepath.ToSlash(path))
	}
	return pathspec
}

// warpBranch returns the task branch the removal acts on.
// Origin's name wins outside local mode, which a pair made under an earlier branch prefix needs.
func (f RemoveFacts) warpBranch() string {
	if !f.LocalMode && f.OnOrigin != "" {
		return f.OnOrigin
	}
	return f.Pair.WarpBranch
}

// taggedTip returns the records tip the removal's archive tag takes, empty when it takes none.
func (f RemoveFacts) taggedTip() string {
	switch {
	case f.LocalMode || !f.RecordsHasOrigin || f.RecordsTip == "":
		return ""
	case f.RecordsHold != "":
		return f.HeldTip
	}
	return f.RecordsTip
}

// Removal is the rule of a removal that passed its refusals and holds the pair's teardown lock.
// It commits the pending records, then tags the records tip and removes the worktrees and the local task branch.
// Outside local mode it then hands the remote steps over.
// A failed action ends the removal, except a failed sibling removal that left no sibling worktree behind.
func Removal(snapshot Snapshot) Answer {
	if len(snapshot.ReadFailures) > 0 {
		return Answer{}
	}
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldLocalRefs}}
	}
	facts := snapshot.Remove
	if len(snapshot.Outcomes) == 0 {
		commit := Action{Kind: ActionCommit, Store: StoreRecords, Paths: facts.RecordPaths}
		return Answer{Actions: []Action{commit}, Reread: []Field{FieldLocalRefs}}
	}

	reread := []Field{FieldRemovedPair, FieldTaskBranchDelete}
	deleteTask := Action{Kind: ActionRefDelete, Store: StoreCode, Ref: facts.warpBranch()}
	last := snapshot.Outcomes[len(snapshot.Outcomes)-1]
	done := last.Class == OutcomeDone
	switch last.Action.Kind {
	case ActionCommit:
		if !done {
			return Answer{}
		}
		return Answer{Actions: append(removalWorktreeActions(facts), deleteTask), Reread: reread}
	case ActionWorktreeRemove:
		if !done && last.Action.Store == StoreRecords && !facts.SiblingPathLeft {
			return Answer{Actions: []Action{deleteTask}, Reread: reread}
		}
	case ActionRefDelete:
		if !facts.LocalMode {
			return Answer{Actions: []Action{{Kind: ActionSeamCall, Seam: SeamTeardownChild}}}
		}
	}
	return Answer{}
}

// removalWorktreeActions returns the tag of the records tip and the removals of the two worktrees.
// The task worktree's removal is listed even with no registered worktree, whose registration it then prunes.
func removalWorktreeActions(facts RemoveFacts) []Action {
	var actions []Action
	switch tip := facts.taggedTip(); {
	case facts.LocalMode && facts.Pair.SiblingBranch && facts.RecordsTip != "":
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, SHA: facts.RecordsTip})
	case tip != "":
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, Ref: fabriclayout.ArchiveTagName(facts.Slug, tip), SHA: tip})
	}
	actions = append(actions, Action{Kind: ActionWorktreeRemove, Store: StoreCode, Path: facts.TaskPath})
	if facts.Pair.SiblingWorktree || facts.Pair.SiblingBranch {
		actions = append(actions, Action{Kind: ActionWorktreeRemove, Store: StoreRecords, Ref: fabriclayout.RecordsBranchName(facts.warpBranch())})
	}
	return actions
}

// RemovalJob returns the remote job of a removal.
// The records branch is deleted on origin only once no local one is left.
func RemovalJob(snapshot Snapshot) TeardownJob {
	facts := snapshot.Remove
	return TeardownJob{
		Kind:               TeardownKindRemove,
		Slug:               facts.Slug,
		Worktree:           facts.Worktree,
		WeftBranch:         fabriclayout.RecordsBranchName(facts.warpBranch()),
		WeftTip:            facts.taggedTip(),
		RecordsHold:        facts.RecordsHold,
		DeleteWeftOnOrigin: facts.Remote && !facts.SiblingBranchLeft,
		WarpBranch:         facts.warpBranch(),
		ParentBranch:       facts.ParentBranch,
		DeleteTaskOnOrigin: facts.Remote,
		Rerun:              facts.Rerun,
	}
}

// RemovalResult returns what the local steps of a removal did, from the snapshot the removal ended on.
// It reports nothing of the remote steps.
func RemovalResult(snapshot Snapshot) fabriclayout.RemoveResult {
	facts := snapshot.Remove
	res := fabriclayout.RemoveResult{
		Slug:                 facts.Slug,
		Path:                 facts.TaskPath,
		LinksRemoved:         facts.LinksRemoved,
		Steps:                []string{},
		Finished:             !facts.Pair.TaskWorktree,
		CodeBranchDeleted:    facts.TaskBranchDeleted,
		CodeBranchKeptReason: facts.TaskBranchKeptReason,
		SetAsideTag:          facts.SetAsideTag,
		SiblingBranch:        fabriclayout.RecordsBranchName(facts.warpBranch()),
	}
	if facts.Pair.StrayPath || facts.RefillKept {
		res.StrayPath = facts.TaskPath
	}
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == ActionTag && outcome.Class == OutcomeDone && !facts.LocalMode {
			res.ArchiveTag = outcome.Action.Ref
		}
	}
	if !facts.LocalMode && !facts.RecordsHasOrigin {
		res.ArchiveSkippedReason = fmt.Sprintf("no archive tag pushed: the weft repo has no %q remote configured: %s", facts.OriginRemote, facts.RecordsOriginError)
		if facts.Remote {
			res.RemoteSkippedReason = "no remote deletion attempted: " + strings.TrimPrefix(res.ArchiveSkippedReason, "no archive tag pushed: ")
		}
	}
	step := func(done bool, name string) {
		if done {
			res.Steps = append(res.Steps, name)
		}
	}
	step(facts.RecordsCommitted, fabriclayout.RemoveStepRecordCommit)
	step(res.ArchiveTag != "", fabriclayout.RemoveStepArchive)
	step(facts.Pair.TaskWorktree && !facts.TaskPathLeft, fabriclayout.RemoveStepTaskWorktree)
	step(facts.Pair.SiblingWorktree && !facts.SiblingPathLeft, fabriclayout.RemoveStepSiblingWorktree)
	step(facts.Pair.SiblingBranch && !facts.SiblingBranchLeft, fabriclayout.RemoveStepSiblingBranch)
	step(facts.TaskBranchDeleted, fabriclayout.RemoveStepTaskBranch)
	return res
}
