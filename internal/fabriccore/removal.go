// removal.go holds the rules of removing a pair: its refusals, its action list, its remote job and its result.

package fabriccore

import (
	"cmp"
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
	// FieldRemoveDirtiness is what of both worktrees can refuse a removal:
	// uncommitted changes, other work it would lose and the task worktree's lock.
	FieldRemoveDirtiness Field = "remove_dirtiness"
	// FieldPairOrigin is the name origin holds the pair under.
	FieldPairOrigin Field = "pair_origin"
	// FieldPairOwnOrigin is the first of the slug's own pair names that origin holds a task or records branch of.
	FieldPairOwnOrigin Field = "pair_own_origin"
	// FieldRemovedPair is what is left once the worktrees were removed.
	FieldRemovedPair Field = "removed_pair"
)

// SeamTeardownChild names the seam call that hands a sweep's remote job to its teardown child.
const SeamTeardownChild = "teardown_child"

// SeamPairHandOver names the seam call that drops what the hub records of a removed pair and tidies the stores.
// The call then hands the removal's remote job to its teardown child.
const SeamPairHandOver = "pair_hand_over"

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
	// Rerun is the command that retries the removal, empty when none was named.
	Rerun        string
	OriginRemote string
	// DiscardTask has the removal's remote job discard the slug's task branch after its own steps, landed or not.
	DiscardTask bool

	// PairRead reports that Pair was read.
	PairRead bool
	Pair     PairFacts
	// OriginRead reports that origin was asked for the pair; OnOrigin is the branch name origin holds, empty for none.
	OriginRead bool
	OnOrigin   string
	// OwnOriginRead reports that origin was asked for the slug's own pair names;
	// OwnOnOrigin is the first of them it holds, empty for none.
	OwnOriginRead bool
	OwnOnOrigin   string
	// MergeRead reports that the two merge probes were read.
	MergeRead bool
	// MergeBlocked reports a merge in progress in the pair.
	MergeBlocked bool
	// MergeHolder names another pair with a merge of this pair's branch in progress, empty for none.
	MergeHolder string
	// DirtinessRead reports that TaskDirty, TaskLocked, SiblingDirtyPaths, UnsavedWork and SiblingUnsavedWork were read.
	DirtinessRead bool
	TaskDirty     bool
	// TaskLocked reports that the task worktree is locked against removal.
	TaskLocked bool
	// SiblingDirtyPaths are the sibling worktree's uncommitted paths outside the record pathspec.
	SiblingDirtyPaths []string
	// UnsavedWork names work in the task worktree that no status shows and the removal would lose, and how to save it.
	// It is empty when none was found. SiblingUnsavedWork is the same for the sibling worktree.
	UnsavedWork        string
	SiblingUnsavedWork string

	// ParentBranch is the pair's recorded parent, empty when no record could be read.
	ParentBranch string
	// LandsByAncestry marks a pair whose work is its history, such as a merge,
	// so a parent holding an equal tree does not count as holding the work.
	LandsByAncestry bool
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
	// OwnRecordsTip is the tip of the local records branch of Pair.OwnBranch, read once the pending records are committed.
	// It is empty when there is no such branch, and outside local mode when the records store has no origin.
	OwnRecordsTip string

	// SiblingPathLeft and SiblingBranchLeft report what of the sibling is left after the removals.
	SiblingPathLeft   bool
	SiblingBranchLeft bool
	// TaskTipInParent reports that ParentBranch contains the local tip of the slug's own task branch.
	// It is read once the worktrees are removed, and only for a removal that discards the task branch.
	TaskTipInParent bool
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
	// OwnBranch is the code branch made for the slug, set when a checkout left the pair on another branch, WarpBranch.
	// OwnTaskBranch and OwnSiblingBranch report its local code branch and its local records branch.
	OwnBranch        string
	OwnTaskBranch    bool
	OwnSiblingBranch bool
	// OwnBySuffix reports that WarpBranch counts as the slug's own only by ending in "/" and the slug.
	// No pair name has a local branch then, so a colleague's branch of that name reads the same.
	OwnBySuffix bool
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
	RemoveRefusalUnsavedWork  RemoveRefusalKind = "unsaved_work"
	// RemoveRefusalSiblingUnsavedWork is unsaved work in the sibling worktree.
	RemoveRefusalSiblingUnsavedWork RemoveRefusalKind = "sibling_unsaved_work"
	RemoveRefusalTaskLocked         RemoveRefusalKind = "task_locked"
)

// RemoveRefusal is the refusal of a removal and the text it reports.
type RemoveRefusal struct {
	Kind RemoveRefusalKind
	Text string
	// MergeHolder names the other pair whose merge refuses the removal, empty for any other refusal.
	MergeHolder string
}

// RefuseRemoval answers the next read a removal's refusals need, or the refusal.
// An answer holding nothing, with a nil refusal, lets the removal go ahead.
// Origin is asked only for a pair with no worktree or local branch left.
// A remote removal of a pair standing on a branch that is its own by suffix alone asks origin for the slug's own names,
// so the slug's own branches there are found and that branch, maybe a colleague's, is kept on origin.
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
	case facts.Remote && !facts.LocalMode && facts.Pair.OwnBySuffix && !facts.OwnOriginRead:
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldPairOwnOrigin}}, nil
	case !facts.MergeRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldPairMerge}}, nil
	case facts.MergeBlocked:
		return refuse(RemoveRefusalMerge, MergeInProgressText(""))
	case facts.MergeHolder != "":
		return Answer{}, &RemoveRefusal{Kind: RemoveRefusalMerge, Text: MergeInProgressText(facts.MergeHolder), MergeHolder: facts.MergeHolder}
	case facts.Force:
		return Answer{}, nil
	case !facts.DirtinessRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldRemoveDirtiness}}, nil
	case facts.TaskDirty:
		return refuse(RemoveRefusalTaskDirty, "worktree has uncommitted changes; use --force")
	case len(facts.SiblingDirtyPaths) > 0:
		return refuse(RemoveRefusalSiblingDirty, fmt.Sprintf("weft worktree has uncommitted changes outside the record pathspec (%s); commit or remove them, or use --force", strings.Join(facts.SiblingDirtyPaths, ", ")))
	case facts.UnsavedWork != "":
		return refuse(RemoveRefusalUnsavedWork, UnsavedWorkText(facts.UnsavedWork))
	case facts.SiblingUnsavedWork != "":
		return refuse(RemoveRefusalSiblingUnsavedWork, UnsavedWorkText(facts.SiblingUnsavedWork))
	case facts.TaskLocked:
		return refuse(RemoveRefusalTaskLocked, fmt.Sprintf(`the task worktree is locked; run "git worktree unlock %s" and run the removal again`, facts.TaskPath))
	}
	return Answer{}, nil
}

// UnsavedWorkText returns the text of a refusal over work, which names the work and how to save it.
func UnsavedWorkText(work string) string {
	return "the removal would lose work: " + work + ", or use --force to discard it"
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

// ownBranch returns the slug's own code branch when the pair stands on another, empty when it stands on its own.
// A pair on a branch that is its own by suffix alone has the slug's own name origin holds, when origin holds one.
func (f RemoveFacts) ownBranch() string {
	return cmp.Or(f.Pair.OwnBranch, f.OwnOnOrigin)
}

// discardsTask reports whether the removal's remote job discards the slug's task branch.
func (f RemoveFacts) discardsTask() bool {
	return f.Remote && f.DiscardTask
}

// leavesTaskToDiscard reports whether the slug's own local task branch is kept for the discard to archive.
// A tip the parent contains needs no archive, so the removal deletes that branch itself.
func (f RemoveFacts) leavesTaskToDiscard() bool {
	return f.discardsTask() && !f.TaskTipInParent
}

// ownRecordsBranch returns the records branch of the slug's own branch, empty when the pair stands on its own branch.
func (f RemoveFacts) ownRecordsBranch() string {
	if f.ownBranch() == "" {
		return ""
	}
	return fabriclayout.RecordsBranchName(f.ownBranch())
}

// ownTaggedTip returns the tip of the slug's own records branch that the removal archives, empty when it takes none.
func (f RemoveFacts) ownTaggedTip() string {
	if f.LocalMode || !f.RecordsHasOrigin {
		return ""
	}
	return f.OwnRecordsTip
}

// Removal answers the next read or actions of a removal that passed its refusals and holds the pair's teardown lock.
// It lists the commit of the pending records,
// then the tag of the records tip and the removals of the worktrees and the local task branch.
// A pair a checkout left on another branch has the slug's own records tip tagged before any removal too,
// and the slug's own local records and code branches deleted after the task branch.
// Outside local mode it then lists the hand-over of the remote steps.
// A failed action ends the removal, with the exceptions that follow.
// A failed sibling removal that left no sibling worktree behind does not end it.
// A failed prune of the records registrations does not either: the sibling removal is still run after it.
// Neither does a refilled directory at the task worktree's path, or a kept branch.
// A kept branch of the slug's own does not keep the other one from being tried.
func Removal(snapshot Snapshot) Answer {
	if len(snapshot.ReadFailures) > 0 {
		return Answer{}
	}
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldLocalRefs}}
	}
	facts := snapshot.Remove
	if len(snapshot.Outcomes) == 0 {
		commit := Action{Kind: ActionCommit, Store: StoreRecords, Paths: facts.RecordPaths, Slug: facts.Slug, Ref: facts.warpBranch(), Local: facts.LocalMode}
		return Answer{Actions: []Action{commit}, Reread: []Field{FieldLocalRefs}}
	}

	last := snapshot.Outcomes[len(snapshot.Outcomes)-1]
	done := last.Class == OutcomeDone
	switch last.Action.Kind {
	case ActionCommit:
		if !done {
			return Answer{}
		}
		return Answer{Actions: removalWorktreeActions(facts), Reread: []Field{FieldRemovedPair}}
	case ActionWorktreeRemove, ActionWorktreePrune:
		// A failed prune ended its list ahead of the sibling removal, which does not depend on the prune.
		if !done && last.Action.Kind == ActionWorktreePrune && last.Action.Store == StoreRecords {
			return Answer{Actions: []Action{removalSibling(facts)}, Reread: []Field{FieldRemovedPair}}
		}
		siblingGone := last.Action.Kind == ActionWorktreeRemove && last.Action.Store == StoreRecords && !facts.SiblingPathLeft
		if done || siblingGone {
			return removalAfterWorktrees(snapshot)
		}
	case ActionLeftoverRemove:
		return removalTaskBranch(snapshot)
	case ActionRefDelete:
		return removalOwnBranches(snapshot)
	}
	return Answer{}
}

// removalSibling returns the removal of the pair's records worktree and local records branch.
func removalSibling(facts RemoveFacts) Action {
	return Action{
		Kind: ActionWorktreeRemove, Store: StoreRecords, Ref: fabriclayout.RecordsBranchName(facts.warpBranch()), Slug: facts.Slug, Force: facts.Force,
	}
}

// removalWorktreeActions returns the tags of the records tips and the removals of the two worktrees.
// Every tag comes first, so a failed one ends the removal with the pair whole.
// A worktree no longer registered gets a prune of its registration instead of its removal.
func removalWorktreeActions(facts RemoveFacts) []Action {
	var actions []Action
	switch tip := facts.taggedTip(); {
	case facts.LocalMode && facts.Pair.SiblingBranch && facts.RecordsTip != "":
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, SHA: facts.RecordsTip, Slug: facts.Slug, Local: true})
	case tip != "":
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, Ref: fabriclayout.ArchiveTagName(facts.Slug, tip), SHA: tip})
	}
	switch tip := facts.separateOwnTip(); {
	case tip == "":
	case facts.LocalMode:
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, SHA: tip, Slug: facts.Slug, Local: true})
	default:
		actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, Ref: fabriclayout.ArchiveTagName(facts.Slug, tip), SHA: tip})
	}
	if facts.Pair.TaskWorktree {
		actions = append(actions, Action{Kind: ActionWorktreeRemove, Store: StoreCode, Path: facts.TaskPath, Slug: facts.Slug, Force: facts.Force})
	} else {
		// A worktree removed by hand stays registered, and git refuses to delete a branch checked out at one.
		actions = append(actions, Action{Kind: ActionWorktreePrune, Store: StoreCode})
	}
	if facts.Pair.SiblingWorktree || facts.Pair.SiblingBranch {
		if !facts.Pair.SiblingWorktree {
			actions = append(actions, Action{Kind: ActionWorktreePrune, Store: StoreRecords})
		}
		actions = append(actions, removalSibling(facts))
	}
	return actions
}

// removalAfterWorktrees answers what follows the worktree removals:
// the removal of a directory a late writer refilled at the task worktree's path, when there was a task worktree.
func removalAfterWorktrees(snapshot Snapshot) Answer {
	facts := snapshot.Remove
	if facts.Pair.TaskWorktree {
		return Answer{Actions: []Action{{Kind: ActionLeftoverRemove, Store: StoreCode, Path: facts.TaskPath, Slug: facts.Slug}}}
	}
	return removalTaskBranch(snapshot)
}

// landedOn returns the ref the delete of a local branch compares its work against, empty when none may pass it.
func (f RemoveFacts) landedOn() string {
	if f.LandsByAncestry {
		return ""
	}
	return f.ParentBranch
}

// removalTaskBranch answers the delete of the local task branch, when there is one.
// The branch is kept unless its work is on another ref or landed on the recorded parent.
// A pair that lands by ancestry has its branch kept unless its commits are on another ref.
// The slug's own branch gets no delete here when it is left to the discard.
func removalTaskBranch(snapshot Snapshot) Answer {
	facts := snapshot.Remove
	leftToDiscard := facts.ownBranch() == "" && facts.leavesTaskToDiscard()
	if !facts.Pair.TaskBranch || leftToDiscard {
		return removalOwnBranches(snapshot)
	}
	return Answer{Actions: []Action{{
		Kind: ActionRefDelete, Store: StoreCode, Ref: facts.warpBranch(),
		Owner: OwnedPairCode, Parent: facts.ParentBranch, Dirt: DirtyUnlandedWork, LandedOn: facts.landedOn(),
	}}}
}

// removalOwnBranches answers the deletes of the slug's own branches not yet tried, when the pair stood on another's,
// and the hand-over once none is left.
func removalOwnBranches(snapshot Snapshot) Answer {
	untried := slices.DeleteFunc(removalOwnBranchActions(snapshot.Remove), func(action Action) bool {
		return slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
			tried := outcome.Action
			return tried.Kind == action.Kind && tried.Store == action.Store && tried.Ref == action.Ref
		})
	})
	if len(untried) > 0 {
		return Answer{Actions: untried}
	}
	return removalHandOver(snapshot)
}

// removalOwnBranchActions returns the deletes of the slug's own local branches.
// The code branch is kept on the same terms as the task branch.
func removalOwnBranchActions(facts RemoveFacts) []Action {
	if facts.ownBranch() == "" {
		return nil
	}
	var actions []Action
	if facts.Pair.OwnSiblingBranch {
		actions = append(actions, Action{
			Kind: ActionRefDelete, Store: StoreRecords, Ref: facts.ownRecordsBranch(),
			Owner: OwnedPairRecords, CodeBranch: facts.ownBranch(), Dirt: DirtyCheckedOut,
		})
	}
	if facts.Pair.OwnTaskBranch && !facts.leavesTaskToDiscard() {
		actions = append(actions, Action{
			Kind: ActionRefDelete, Store: StoreCode, Ref: facts.ownBranch(),
			Owner: OwnedPairCode, Parent: facts.ParentBranch, Dirt: DirtyUnlandedWork, LandedOn: facts.landedOn(),
		})
	}
	return actions
}

// separateOwnTip returns the tip of the slug's own records branch that needs a tag of its own.
// It is empty when there is no such tip, or when the tag of the pair's records tip already takes it.
func (f RemoveFacts) separateOwnTip() string {
	mainTip := f.taggedTip()
	if f.LocalMode {
		mainTip = f.RecordsTip
	}
	if f.OwnRecordsTip == mainTip {
		return ""
	}
	return f.OwnRecordsTip
}

// isOwnBranchAction reports whether action tags or deletes a branch of the slug's own, in a pair standing on another's.
func isOwnBranchAction(facts RemoveFacts, action Action) bool {
	tip := facts.separateOwnTip()
	switch {
	case facts.ownBranch() == "":
		return false
	case action.Kind == ActionRefDelete:
		return action.Ref == facts.ownBranch() || action.Ref == facts.ownRecordsBranch()
	case action.Kind != ActionTag || tip == "":
		return false
	case facts.LocalMode:
		return action.SHA == tip
	}
	return action.Ref == fabriclayout.ArchiveTagName(facts.Slug, tip)
}

// ownSiblingBranchLeft reports whether the slug's own local records branch stands after the removal's deletes.
func ownSiblingBranchLeft(snapshot Snapshot) bool {
	facts := snapshot.Remove
	return facts.Pair.OwnSiblingBranch && !slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		action := outcome.Action
		return outcome.Class == OutcomeDone && action.Kind == ActionRefDelete && action.Store == StoreRecords && action.Ref == facts.ownRecordsBranch()
	})
}

// removalHandOver answers the hand-over of the remote job, which a local removal has none of.
func removalHandOver(snapshot Snapshot) Answer {
	if snapshot.Remove.LocalMode {
		return Answer{}
	}
	job := RemovalJob(snapshot)
	return Answer{Actions: []Action{{Kind: ActionSeamCall, Seam: SeamPairHandOver, Job: &job}}}
}

// RemovalFailure returns the failed action that ended a removal, and whether one did.
// A failure the removal went on past ended nothing.
func RemovalFailure(snapshot Snapshot) (Outcome, bool) {
	n := len(snapshot.Outcomes)
	if n == 0 {
		return Outcome{}, false
	}
	last := snapshot.Outcomes[n-1]
	switch {
	case last.Class == OutcomeDone, last.Action.Kind == ActionRefDelete, last.Action.Kind == ActionLeftoverRemove:
		return Outcome{}, false
	case last.Action.Kind == ActionWorktreeRemove && last.Action.Store == StoreRecords && !snapshot.Remove.SiblingPathLeft:
		return Outcome{}, false
	}
	return last, true
}

// RemovalJob returns the remote job of a removal.
// The records branch is deleted on origin only once no local one is left.
// A pair a checkout left on another branch never has that code branch deleted on origin,
// and its job is followed by one for the slug's own branches.
func RemovalJob(snapshot Snapshot) TeardownJob {
	facts := snapshot.Remove
	ownBranch := facts.ownBranch()
	job := TeardownJob{
		Kind:               TeardownKindRemove,
		Slug:               facts.Slug,
		Worktree:           facts.Worktree,
		WeftBranch:         fabriclayout.RecordsBranchName(facts.warpBranch()),
		WeftTip:            facts.taggedTip(),
		RecordsHold:        facts.RecordsHold,
		DeleteWeftOnOrigin: facts.Remote && !facts.SiblingBranchLeft,
		WarpBranch:         facts.warpBranch(),
		ParentBranch:       facts.ParentBranch,
		LandsByAncestry:    facts.LandsByAncestry,
		DeleteTaskOnOrigin: facts.Remote && ownBranch == "",
		DiscardFollows:     facts.discardsTask(),
		Rerun:              facts.Rerun,
		DiscardTask:        facts.discardsTask(),
	}
	if ownBranch != "" {
		job.Then = &TeardownJob{
			Kind:               TeardownKindRemove,
			Slug:               facts.Slug,
			Worktree:           facts.Worktree,
			WeftBranch:         facts.ownRecordsBranch(),
			WeftTip:            facts.ownTaggedTip(),
			DeleteWeftOnOrigin: facts.Remote && !ownSiblingBranchLeft(snapshot),
			WarpBranch:         ownBranch,
			ParentBranch:       facts.ParentBranch,
			LandsByAncestry:    facts.LandsByAncestry,
			DeleteTaskOnOrigin: facts.Remote,
			DiscardFollows:     facts.discardsTask(),
			Rerun:              facts.Rerun,
		}
	}
	return job
}

// RemovalResult returns what the local steps of a removal did, from the snapshot the removal ended on.
// It reports nothing of the remote steps.
func RemovalResult(snapshot Snapshot) fabriclayout.RemoveResult {
	facts := snapshot.Remove
	res := fabriclayout.RemoveResult{
		Slug:          facts.Slug,
		Path:          facts.TaskPath,
		Steps:         []string{},
		Finished:      !facts.Pair.TaskWorktree,
		SiblingBranch: fabriclayout.RecordsBranchName(facts.warpBranch()),
		OwnBranch:     facts.ownBranch(),
	}
	committed, taskPathLeft, refillKept := false, false, false
	ownSiblingDeleted, ownTaskDeleted := false, false
	for _, outcome := range snapshot.Outcomes {
		action, done := outcome.Action, outcome.Class == OutcomeDone
		if isOwnBranchAction(facts, action) {
			switch {
			case action.Kind != ActionRefDelete:
			case action.Store == StoreRecords:
				ownSiblingDeleted = done
				if !done {
					res.OwnSiblingBranchKeptReason = cmp.Or(outcome.Produced.Refusal, outcome.Detail)
				}
			case done:
				ownTaskDeleted = true
			default:
				res.OwnBranchKeptReason = cmp.Or(outcome.Produced.Refusal, outcome.Detail)
			}
			continue
		}
		switch action.Kind {
		case ActionCommit:
			committed = outcome.Produced.Committed
		case ActionTag:
			switch {
			case !done:
			case facts.LocalMode:
				res.SetAsideTag = outcome.Produced.Tag
			default:
				res.ArchiveTag = action.Ref
			}
		case ActionWorktreeRemove:
			if action.Store == StoreCode {
				res.LinksRemoved, taskPathLeft = outcome.Produced.LinksRemoved, outcome.Produced.PathLeft
			}
		case ActionLeftoverRemove:
			refillKept = !done
		case ActionRefDelete:
			res.CodeBranchDeleted = done
			if !done {
				res.CodeBranchKeptReason = cmp.Or(outcome.Produced.Refusal, outcome.Detail)
			}
		}
	}
	if facts.Pair.StrayPath || refillKept {
		res.StrayPath = facts.TaskPath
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
	step(committed, fabriclayout.RemoveStepRecordCommit)
	step(res.ArchiveTag != "", fabriclayout.RemoveStepArchive)
	step(facts.Pair.TaskWorktree && !taskPathLeft, fabriclayout.RemoveStepTaskWorktree)
	step(facts.Pair.SiblingWorktree && !facts.SiblingPathLeft, fabriclayout.RemoveStepSiblingWorktree)
	step(facts.Pair.SiblingBranch && !facts.SiblingBranchLeft, fabriclayout.RemoveStepSiblingBranch)
	step(res.CodeBranchDeleted, fabriclayout.RemoveStepTaskBranch)
	step(ownSiblingDeleted, fabriclayout.RemoveStepOwnSiblingBranch)
	step(ownTaskDeleted, fabriclayout.RemoveStepOwnTaskBranch)
	return res
}
