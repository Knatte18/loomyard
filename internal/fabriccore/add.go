// add.go holds the flow that creates a pair: its refusals, its phase requests and its action order.
// It also holds the inverse list that rolls a failed add back and the verdict an add ends in.

package fabriccore

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that an add asks for.
const (
	// FieldAddBranches is the new pair's two branch names and whether each exists locally.
	FieldAddBranches Field = "add_branches"
	// FieldAddSource is the fork point: the named parent or the acting worktree, and the anchor the new pair takes.
	FieldAddSource Field = "add_source"
	// FieldAddTarget is what stands at the task worktree path.
	FieldAddTarget Field = "add_target"
	// FieldAddStores is the code remotes, the records repository, the records worktree path and a held branch.
	FieldAddStores Field = "add_stores"
	// FieldAddHead is the acting worktree's HEAD branch and the code repository's default branch.
	FieldAddHead Field = "add_head"
	// FieldAddProbes is what origin holds of the pair's two branches.
	FieldAddProbes Field = "add_probes"
	// FieldAddOriginRecord is the origin record an adopted records worktree already carries.
	FieldAddOriginRecord Field = "add_origin_record"
)

// The action kinds only an add lists.
// Each kind's comment names the fields of an action that the kind reads.
const (
	// ActionWorkspaceRegenerate rewrites the hub workspace file and reads no field.
	ActionWorkspaceRegenerate ActionKind = "workspace_regenerate"
	// ActionStoreGCOff switches both stores' automatic gc off and reads no field.
	ActionStoreGCOff ActionKind = "store_gc_off"
	// ActionTrackingDrop drops the tracking refs of the branches origin lacks and reads no field.
	ActionTrackingDrop ActionKind = "tracking_drop"
	// ActionBranchFetch fetches a branch from origin into its tracking ref: Store and Ref.
	ActionBranchFetch ActionKind = "branch_fetch"
	// ActionStrayPathRemove deletes a directory of ignored output: Path.
	ActionStrayPathRemove ActionKind = "stray_path_remove"
	// ActionHookInstall installs the checkout hook and reads no field.
	ActionHookInstall ActionKind = "hook_install"
	// ActionRecordsFastForward advances the records branch Ref to SHA: Ref, SHA and Path.
	// Path is the worktree that has the branch checked out, empty when none does.
	ActionRecordsFastForward ActionKind = "records_fast_forward"
	// ActionRecordsFork forks a records worktree without the parent's run records: Path, Ref and Refspec, the start point.
	ActionRecordsFork ActionKind = "records_fork"
	// ActionAnchorRecord gives the adopted records worktree at Path an anchor marker when it has none: Path.
	ActionAnchorRecord ActionKind = "anchor_record"
	// ActionAnchorMove moves the forked records content to another anchor: Path and Paths, the anchor.
	ActionAnchorMove ActionKind = "anchor_move"
	// ActionOriginRecordWrite writes the pair's origin record in the records worktree at Path: Path.
	ActionOriginRecordWrite ActionKind = "origin_record_write"
	// ActionMoveRecordRemove removes the anchor move record of the records worktree at Path: Path.
	ActionMoveRecordRemove ActionKind = "move_record_remove"
	// ActionRecordsWorktreeUndo removes the records worktree at Path and the branch Ref, empty to keep it: Path and Ref.
	ActionRecordsWorktreeUndo ActionKind = "records_worktree_undo"
	// ActionJunctionsUnwire removes the junctions of the code worktree at Path: Path.
	ActionJunctionsUnwire ActionKind = "junctions_unwire"
)

// SeamWorktreeMade names the seam told that a worktree was made.
const SeamWorktreeMade = "worktree_made"

// AddRefusalKind names a refusal of an add that the caller maps to its own error.
type AddRefusalKind string

const (
	// AddRefusalBranchExists is a local code branch the add was not asked to adopt.
	AddRefusalBranchExists AddRefusalKind = "branch_exists"
	// AddRefusalSourceDirty is tracked uncommitted changes in the acting worktree.
	AddRefusalSourceDirty AddRefusalKind = "source_dirty"
	// AddRefusalTaskPathTaken is something at the task worktree path that is not deletable.
	AddRefusalTaskPathTaken AddRefusalKind = "task_path_taken"
	// AddRefusalRecordsWorktreeNotPair is a directory at the records worktree path that cannot be reused.
	AddRefusalRecordsWorktreeNotPair AddRefusalKind = "records_worktree_not_pair"
	// AddRefusalAdoptCheckedOut is a branch to adopt that a worktree holds.
	AddRefusalAdoptCheckedOut AddRefusalKind = "adopt_checked_out"
	// AddRefusalRecordsNotLive is an adopt-only add whose records branch is not live.
	AddRefusalRecordsNotLive AddRefusalKind = "records_not_live"
	// AddRefusalTaskNotLive is an adopt-only add whose code branch is neither local nor on origin.
	AddRefusalTaskNotLive AddRefusalKind = "task_not_live"
	// AddRefusalOriginBranchMissing is an add over a named origin branch that origin does not hold.
	AddRefusalOriginBranchMissing AddRefusalKind = "origin_branch_missing"
)

// AddFacts is what an add is handed and reads, and what its actions record about what they made.
// Each read keeps its own error, so the verdict returns it unchanged.
type AddFacts struct {
	Slug       string
	AdoptOnly  bool
	AdoptLocal bool
	// Parent is the slug of the pair to fork from, empty for the acting worktree.
	Parent string
	// Anchor is the anchor asked for, empty for the fork point's own.
	Anchor string
	Beam   bool
	// FromOrigin is set when the code branch is a named branch the add takes from origin as origin holds it.
	FromOrigin bool
	// RunsRootRel is the directory run records sit under, relative to an anchor.
	RunsRootRel string
	// ActingWorktree is the name of the worktree the add runs from.
	ActingWorktree string
	// CodePath and RecordsPath are where the pair's two worktrees go.
	CodePath    string
	RecordsPath string
	// Read holds the fields read so far.
	Read map[Field]bool

	CodeBranch          string
	RecordsBranch       string
	CodeBranchExists    bool
	RecordsBranchExists bool
	BranchesErr         error

	// SourceDirty holds the acting worktree's tracked uncommitted paths.
	SourceDirty []string
	// ParentBranch, ParentRecordsBranch and ParentHeadSHA describe the named parent.
	ParentBranch        string
	ParentRecordsBranch string
	ParentHeadSHA       string
	// AnchorTo is the anchor the new pair moves to, empty for no move.
	AnchorTo  string
	SourceErr error

	TargetStands    bool
	TargetDeletable bool

	HasRemote bool
	// RecordsRepo is whether the records repository exists, and RecordsRoot where it sits or would sit.
	RecordsRepo        bool
	RecordsRoot        string
	RecordsPathStands  bool
	RecordsReused      bool
	Held               *AdoptCheckedOut
	StoresErr          error
	HeadBranch         string
	HeadDetachedUnborn bool
	// DefaultBranch is origin's default branch, read only when a code branch is adopted without AdoptOnly.
	DefaultBranch string
	HeadErr       error

	RecordsProbeErr error
	// RecordsLive is whether the pair is live, and RecordsFastForwardTo the origin tip its local branch advances to.
	RecordsLive          bool
	RecordsFastForwardTo string
	// RecordsLeftoverTip is the origin tip of an archived leftover records branch.
	RecordsLeftoverTip    string
	RecordsAbsentOnOrigin bool
	CodeProbeErr          error
	// JudgeErr is the refusal or failure of judging the code branch's origin tip.
	JudgeErr           error
	CodeAdoptTip       string
	CodeAbsentOnOrigin bool

	// CodeWorktreeMade is set by the action that made the code worktree, and is what a rollback is keyed on.
	CodeWorktreeMade bool
	// RecordsAdopted is set by the action that found the records branch.
	RecordsAdopted bool
	// RunRecordsTracked is set by the fork when the start point tracked run records.
	RunRecordsTracked bool

	OriginRecord    fabriclayout.Origin
	OriginFound     bool
	OriginRecordErr error
}

// AddOutcome is how an add ends.
type AddOutcome struct {
	// Stop is the kind of a refusal before anything was made.
	Stop AddRefusalKind
	// Text is the message of a stop that has no kind.
	Text string
	// Err is the error a read kept.
	Err error
	// Failed is set when an action or the origin record read failed after the refusals passed.
	Failed bool
	// Result describes the pair; it is zero for an add stopped before its first action.
	Result fabriclayout.AddResult
	// Origin is the origin record the pair gets, and WriteOrigin whether it is written.
	Origin      fabriclayout.Origin
	WriteOrigin bool
}

// addStop returns the outcome of a stop that the facts read so far call for, and whether there is one.
// The stops are checked in the order their reads are made.
func addStop(facts AddFacts) (AddOutcome, bool) {
	kind := func(stop AddRefusalKind) (AddOutcome, bool) { return AddOutcome{Stop: stop}, true }
	text := func(message string) (AddOutcome, bool) { return AddOutcome{Text: message}, true }
	failed := func(err error) (AddOutcome, bool) { return AddOutcome{Err: err}, true }

	switch {
	case facts.BranchesErr != nil:
		return failed(facts.BranchesErr)
	case !facts.Read[FieldAddSource]:
		return AddOutcome{}, false
	case facts.SourceErr != nil:
		return failed(facts.SourceErr)
	case len(facts.SourceDirty) > 0:
		return kind(AddRefusalSourceDirty)
	case facts.CodeBranchExists && !facts.AdoptLocal:
		return kind(AddRefusalBranchExists)
	case facts.TargetStands && !facts.TargetDeletable:
		return kind(AddRefusalTaskPathTaken)
	}
	if facts.Read[FieldAddStores] {
		switch {
		case facts.StoresErr != nil:
			return failed(facts.StoresErr)
		case !facts.HasRemote:
			return text("no remote configured")
		case !facts.RecordsRepo:
			return text(fmt.Sprintf("no weft repo at %s; create the hub with \"lym fabric clone\" first", facts.RecordsRoot))
		case facts.RecordsPathStands && !facts.RecordsReused:
			return kind(AddRefusalRecordsWorktreeNotPair)
		case facts.Held != nil:
			return kind(AddRefusalAdoptCheckedOut)
		}
	}
	if facts.Read[FieldAddHead] {
		switch {
		case facts.HeadErr != nil:
			return failed(facts.HeadErr)
		case facts.HeadDetachedUnborn:
			return text("cannot spawn weft branch: warp worktree is on a detached HEAD or unborn branch")
		}
	}
	if facts.Read[FieldAddProbes] {
		switch {
		case facts.RecordsProbeErr != nil:
			return failed(facts.RecordsProbeErr)
		case facts.AdoptOnly && !facts.RecordsLive:
			return kind(AddRefusalRecordsNotLive)
		case facts.CodeProbeErr != nil:
			return failed(facts.CodeProbeErr)
		case facts.JudgeErr != nil:
			return failed(facts.JudgeErr)
		case facts.AdoptOnly && !facts.CodeBranchExists && facts.CodeAdoptTip == "":
			return kind(AddRefusalTaskNotLive)
		case facts.FromOrigin && facts.CodeAdoptTip == "":
			// A pair over a named origin branch never forks a branch of that name from the acting worktree.
			return kind(AddRefusalOriginBranchMissing)
		case facts.Anchor != "" && facts.RecordsLive:
			// A live records branch is adopted at the anchor it records, which no flag of this add moves.
			return text(fmt.Sprintf("the weft branch %q already exists, so the pair is made over it at the anchor it records and cannot take the anchor %s; run the verb without the anchor, then `lym fabric anchor %s --set %s`",
				facts.RecordsBranch, facts.Anchor, facts.Slug, facts.Anchor))
		}
	}
	return AddOutcome{}, false
}

// AddRule is the flow of an add.
// It asks for each read only once the stops before it passed, then lists one action at a time.
// A failure once the code worktree stands lists the rollback.
// Every exit after the first action regenerates the hub workspace file last.
// A stop answers nothing, and the verdict says which it is.
func AddRule(snapshot Snapshot) Answer {
	facts := snapshot.Add
	if _, stopped := addStop(facts); stopped {
		return Answer{}
	}
	for _, step := range []struct {
		field Field
		phase Phase
	}{
		{FieldAddBranches, PhasePreLock},
		{FieldAddSource, PhaseUnderLock},
		{FieldAddTarget, PhaseUnderLock},
		{FieldAddStores, PhaseUnderLock},
		{FieldAddHead, PhaseUnderLock},
		{FieldAddProbes, PhaseOrigin},
	} {
		if !facts.Read[step.field] {
			return Answer{Phase: step.phase, Read: []Field{step.field}}
		}
	}

	if addFailed(snapshot) {
		if inverse := AddRollback(snapshot); len(inverse) > 0 {
			return Answer{Actions: inverse}
		}
		if addRan(snapshot, func(action Action) bool { return action.Kind == ActionWorkspaceRegenerate }) {
			return Answer{}
		}
		return Answer{Actions: []Action{{Kind: ActionWorkspaceRegenerate}}}
	}

	actions, wired := addActions(facts)
	next := len(snapshot.Outcomes)
	if next == wired && facts.RecordsAdopted && !facts.Read[FieldAddOriginRecord] {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldAddOriginRecord}}
	}
	if next < len(actions) {
		return Answer{Actions: actions[next : next+1]}
	}
	return Answer{}
}

// addActions returns the actions of an add that meets no failure, as far as the facts read so far decide them.
// It also returns how many of them run up to the junction wiring.
func addActions(facts AddFacts) (actions []Action, wired int) {
	add := func(action Action) { actions = append(actions, action) }

	add(Action{Kind: ActionStoreGCOff})
	add(Action{Kind: ActionTrackingDrop})
	adoptTip := facts.CodeAdoptTip
	if facts.CodeBranchExists {
		// An adopted local branch is never fetched or replaced from origin.
		adoptTip = ""
	}
	if adoptTip != "" {
		add(Action{Kind: ActionBranchFetch, Store: StoreCode, Ref: facts.CodeBranch})
	}
	if facts.TargetStands {
		add(Action{Kind: ActionStrayPathRemove, Path: facts.CodePath})
	}
	codeAdd := Action{Kind: ActionWorktreeAdd, Store: StoreCode, Path: facts.CodePath, Ref: facts.CodeBranch}
	if !facts.CodeBranchExists && adoptTip == "" {
		codeAdd.SHA = facts.ParentHeadSHA
	}
	add(codeAdd)
	add(Action{Kind: ActionHookInstall})
	if facts.RecordsFastForwardTo != "" {
		forward := Action{Kind: ActionRecordsFastForward, Ref: facts.RecordsBranch, SHA: facts.RecordsFastForwardTo}
		if facts.RecordsReused {
			forward.Path = facts.RecordsPath
		}
		add(forward)
	}
	if facts.RecordsLive {
		add(Action{Kind: ActionWeftBranchResolve, Store: StoreRecords, Ref: facts.RecordsBranch})
	}
	if facts.RecordsAdopted {
		if !facts.RecordsReused {
			add(Action{Kind: ActionWorktreeAdd, Store: StoreRecords, Path: facts.RecordsPath, Ref: facts.RecordsBranch})
		}
		add(Action{Kind: ActionLockDirRestore, Path: facts.RecordsPath})
		add(Action{Kind: ActionAnchorRecord, Path: facts.RecordsPath})
	} else {
		_, startPoint, _ := addParentRecord(facts)
		add(Action{Kind: ActionRecordsFork, Path: facts.RecordsPath, Ref: facts.RecordsBranch, Refspec: startPoint})
		if facts.AnchorTo != "" {
			add(Action{Kind: ActionAnchorMove, Path: facts.RecordsPath, Paths: []string{facts.AnchorTo}})
		}
	}
	add(Action{Kind: ActionJunctionWire, Path: facts.CodePath})
	wired = len(actions)

	if _, write := addOriginRecord(facts); write {
		add(Action{Kind: ActionOriginRecordWrite, Path: facts.RecordsPath})
		paths := []string{fabriclayout.OriginRecordRel()}
		// An anchor move's own commit already carries the deletion of the run records.
		if facts.RunRecordsTracked && facts.AnchorTo == "" {
			paths = append(paths, facts.RunsRootRel)
		}
		add(Action{Kind: ActionCommit, Store: StoreRecords, Path: facts.RecordsPath, Paths: paths, Message: fabriclayout.OriginRecordSubject(facts.Slug)})
	}
	if facts.AnchorTo != "" {
		add(Action{Kind: ActionMoveRecordRemove, Path: facts.RecordsPath})
	}
	if facts.RecordsLeftoverTip != "" {
		add(Action{Kind: ActionRefDelete, Store: StoreRecords, Origin: true, Ref: facts.RecordsBranch, Expect: facts.RecordsLeftoverTip})
	}
	add(Action{Kind: ActionSeamCall, Seam: SeamWorktreeMade})
	add(Action{Kind: ActionWorkspaceRegenerate})
	return actions, wired
}

// addParentRecord returns the branch, records branch and worktree name of the pair the new one forks from.
// An adopt-only add forks nothing and has neither branch.
func addParentRecord(facts AddFacts) (branch, recordsBranch, worktree string) {
	if facts.Parent == "" && !facts.AdoptOnly {
		return facts.HeadBranch, fabriclayout.RecordsBranchName(facts.HeadBranch), facts.ActingWorktree
	}
	return facts.ParentBranch, facts.ParentRecordsBranch, facts.Parent
}

// addOriginRecord returns the origin record the new pair gets and whether it is written.
// An adopted records worktree that carries a record keeps its parent fields, and only a new beam mark rewrites it.
// An adopt-only add invents no record.
// A pair over the default branch is a root pair, whose record names no parent.
func addOriginRecord(facts AddFacts) (fabriclayout.Origin, bool) {
	if facts.RecordsAdopted {
		if facts.OriginFound {
			origin := facts.OriginRecord
			origin.Beam = origin.Beam || facts.Beam
			return origin, origin.Beam != facts.OriginRecord.Beam
		}
		if facts.AdoptOnly {
			return fabriclayout.Origin{}, false
		}
	}
	branch, _, worktree := addParentRecord(facts)
	if facts.AdoptLocal && facts.CodeBranchExists && !facts.AdoptOnly && facts.DefaultBranch == facts.CodeBranch {
		branch, worktree = "", ""
	}
	return fabriclayout.Origin{ParentBranch: branch, ParentWorktree: worktree, Beam: facts.Beam}, true
}

// addRan reports whether an action run so far matches.
func addRan(snapshot Snapshot, match func(Action) bool) bool {
	return countRun(snapshot, match) > 0
}

// addFailed reports whether the add failed: an action did not succeed, or the origin record could not be read.
func addFailed(snapshot Snapshot) bool {
	return snapshot.Add.OriginRecordErr != nil || slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		return outcome.Class != OutcomeDone && outcome.Action.Kind != ActionWorkspaceRegenerate
	})
}

// AddRollback returns the inverse actions of a failed add that have not run yet, in the order they run.
// It returns nil while the add made no code worktree, since nothing then needs undoing.
// It lists no action on origin, and leaves a records worktree and a branch that stood before the add.
func AddRollback(snapshot Snapshot) []Action {
	facts := snapshot.Add
	if !facts.CodeWorktreeMade {
		return nil
	}
	var inverse []Action
	recordsTouched := addRan(snapshot, func(action Action) bool {
		return action.Kind == ActionWeftBranchResolve || action.Kind == ActionRecordsFork ||
			action.Kind == ActionWorktreeAdd && action.Store == StoreRecords
	})
	if recordsTouched && !facts.RecordsReused {
		undo := Action{Kind: ActionRecordsWorktreeUndo, Path: facts.RecordsPath}
		if !facts.RecordsBranchExists {
			undo.Ref = facts.RecordsBranch
		}
		inverse = append(inverse, undo)
	}
	inverse = append(inverse,
		Action{Kind: ActionJunctionsUnwire, Path: facts.CodePath},
		Action{Kind: ActionWorktreeRemove, Store: StoreCode, Path: facts.CodePath},
	)
	if !facts.CodeBranchExists {
		inverse = append(inverse, Action{Kind: ActionRefDelete, Store: StoreCode, Ref: facts.CodeBranch})
	}
	inverse = append(inverse, Action{Kind: ActionWorktreePrune, Store: StoreCode})

	return slices.DeleteFunc(inverse, func(want Action) bool {
		return addRan(snapshot, func(ran Action) bool {
			return ran.Kind == want.Kind && ran.Store == want.Store && ran.Origin == want.Origin
		})
	})
}

// AddVerdict returns how the add that ended on snapshot went.
func AddVerdict(snapshot Snapshot) AddOutcome {
	facts := snapshot.Add
	if stop, stopped := addStop(facts); stopped {
		return stop
	}
	outcome := AddOutcome{
		Failed: addFailed(snapshot),
		Err:    facts.OriginRecordErr,
		Result: fabriclayout.AddResult{Slug: facts.Slug, Branch: facts.CodeBranch, Path: facts.CodePath},
	}
	outcome.Origin, outcome.WriteOrigin = addOriginRecord(facts)
	return outcome
}
