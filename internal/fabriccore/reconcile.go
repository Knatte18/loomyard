// reconcile.go holds the flow of the reconcile sweep over the code worktrees, and the rules it calls.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldSweepWorktrees is the code repository's worktrees, which the sweep walks.
	FieldSweepWorktrees Field = "sweep_worktrees"
	// FieldSweepPair is the next pair's directory, layout, records worktree, branch and move record.
	// For a missing records worktree it also tells whether the records repository stands.
	FieldSweepPair Field = "sweep_pair"
	// FieldSweepVanished is whether the pair's code worktree stopped existing during the sweep.
	FieldSweepVanished Field = "sweep_vanished"
	// FieldSweepRaw is whether the code worktree was never wired.
	FieldSweepRaw Field = "sweep_raw"
	// FieldSweepMarker is the pair's layout from its own anchor marker.
	// It carries the refusal of a blank marker and the marker committed on its records.
	FieldSweepMarker Field = "sweep_marker"
	// FieldSweepMigrated is the pair's layout again, once the sweep recorded its marker.
	FieldSweepMigrated Field = "sweep_migrated"
	// FieldSweepTreeAnchor is the anchor that the records tree implies.
	FieldSweepTreeAnchor Field = "sweep_tree_anchor"
	// FieldSweepJunctions is the junctions' health and the wired names.
	// Read a second time, it is the desired names and the junctions on disk.
	FieldSweepJunctions Field = "sweep_junctions"
	// FieldWarpBinding is the code origin's URL and the recorded warp binding.
	FieldWarpBinding Field = "warp_binding"
)

// Each kind's comment names the fields of an action that the kind reads, and it reads no other.
const (
	// ActionWeftBranchResolve finds the records branch locally or on origin: Store, Ref, Path and Local.
	// A set Path is the code worktree whose layout the lookup goes through.
	// A Local lookup consults no origin.
	// It produces BranchExists and BranchFromOrigin.
	ActionWeftBranchResolve ActionKind = "weft_branch_resolve"
	// ActionWorktreePrune prunes the stale worktree registrations of Store's repository: Store and Path.
	// A registration it fails to prune is no failure, since a later prune clears it.
	// A set Path is the worktree whose registration the prune records as removed, when the prune is what removed it.
	ActionWorktreePrune ActionKind = "worktree_prune"
	// ActionDormantWeftCreate creates an unwired records worktree for the raw code worktree at Path of the pair Slug:
	// Store, Path, Slug and Ref.
	ActionDormantWeftCreate ActionKind = "dormant_weft_create"
	// ActionLockDirRestore creates the missing lock directory of the records worktree at Path: Path and Unrecorded.
	// It produces RestoredLockDir.
	ActionLockDirRestore ActionKind = "lock_dir_restore"
	// ActionAnchorMarkerCommit commits the anchor marker of the anchor Paths[0] in the records worktree at Path:
	// Path, Paths and Message.
	ActionAnchorMarkerCommit ActionKind = "anchor_marker_commit"
	// ActionPairPushSpawn starts the detached push of the pair Slug, whose code worktree is at Path: Path and Slug.
	ActionPairPushSpawn ActionKind = "pair_push_spawn"
	// ActionJunctionWire wires the junctions of the code worktree at Path: Path.
	// With Fork it wires the junctions and scratch link of the new pair Slug at the layout of Fork at Anchor instead:
	// Path, Slug, Fork and Anchor.
	// With Slug alone it re-points the junction set Paths of that pair at the pair's own anchor instead.
	// It then produces RepointedDetail.
	// With Anchor and no Fork it wires the junction set Paths of the verb's worktree at that anchor instead:
	// Anchor and Paths.
	ActionJunctionWire ActionKind = "junction_wire"
	// ActionScratchLink links the scratch directory of the pair Slug, whose code worktree is at Path: Path and Slug.
	// It produces ScratchDetail.
	ActionScratchLink ActionKind = "scratch_link"
	// ActionJunctionRemove removes one junction of the pair Slug, whose code worktree is at Path:
	// Path, Slug and Ref, its name.
	ActionJunctionRemove ActionKind = "junction_remove"
)

// WarpBindingFacts holds what the comparison of the recorded warp binding with the code origin reads.
type WarpBindingFacts struct {
	// Origin is the code origin's URL, empty with no origin remote.
	// OriginError is the failure to read it.
	Origin        string
	OriginError   string
	Recorded      string
	RecordedFound bool
}

// WarpBindingVerdict compares the recorded warp binding with the code origin and returns the outcome and its detail.
// A code worktree with no readable origin skips the comparison with no detail:
// a hub made locally has none, and the comparison never fails or downgrades a reconcile.
// The two URLs are compared by their normalized spellings.
// A detail of two that name the same repository over different transports says the difference is advisory.
func WarpBindingVerdict(facts WarpBindingFacts) (fabriclayout.WarpBindingOutcome, string) {
	switch {
	case facts.Origin == "" || facts.OriginError != "":
		return fabriclayout.WarpBindingOutcomeSkipped, ""
	case !facts.RecordedFound:
		return fabriclayout.WarpBindingOutcomeSkipped, "no warp binding is recorded"
	case NormalizeWarpURL(facts.Recorded) == NormalizeWarpURL(facts.Origin):
		return fabriclayout.WarpBindingOutcomePresent, ""
	}
	detail := fmt.Sprintf("recorded warp binding %s does not match warp origin %s", facts.Recorded, facts.Origin)
	if WarpURLTransportIdentity(facts.Recorded) == WarpURLTransportIdentity(facts.Origin) {
		detail += "; the two spellings differ only by transport, which is advisory: the record does not describe the transport in use"
	}
	return fabriclayout.WarpBindingOutcomeDiverged, detail
}

// StaleJunctions returns the names on disk that the desired set lacks, in on-disk order.
func StaleJunctions(desired, onDisk []string) []string {
	var stale []string
	for _, name := range onDisk {
		if !slices.Contains(desired, name) {
			stale = append(stale, name)
		}
	}
	return stale
}

// AfterStaleRemoval returns a pair's action once its stale junctions were removed, and the detail to add.
// With none removed the action stays and the detail is empty.
func AfterStaleRemoval(action fabriclayout.ReconcileAction, removed []string) (fabriclayout.ReconcileAction, string) {
	if len(removed) == 0 {
		return action, ""
	}
	if action == fabriclayout.ReconcileActionAlreadyHealthy {
		action = fabriclayout.ReconcileActionStaleRemoved
	}
	return action, "stale junction(s) removed: " + strings.Join(removed, ", ")
}

// ReconcileRepairsWiring reports whether a pair's junctions are repaired.
// They are for a records worktree that existed, and for one that was recreated with no error.
func ReconcileRepairsWiring(weftExisted bool, action fabriclayout.ReconcileAction, pairError string) bool {
	return weftExisted || (action == fabriclayout.ReconcileActionWeftRecreated && pairError == "")
}

// VanishedPair returns the result of a pair that stopped existing during the sweep.
// It clears the error, since a concurrent teardown is no failure to reconcile.
func VanishedPair(pr fabriclayout.ReconcilePairResult) fabriclayout.ReconcilePairResult {
	pr.Action = fabriclayout.ReconcileActionVanishedMidWalk
	pr.Detail = "warp worktree removed by a concurrent remove or prune after this pass enumerated it"
	pr.Error = ""
	return pr
}

// ReconcilePairFacts holds what the sweep reads of one pair.
// Each error field holds the text of a failed read, empty for none.
type ReconcilePairFacts struct {
	// CodeWorktree and RecordsWorktree are the paths of the pair's two worktrees.
	CodeWorktree    string
	RecordsWorktree string
	Slug            string
	// FirstOutcome is the index of the first outcome that belongs to this pair.
	FirstOutcome int

	// Gone reports that the code worktree's directory is missing.
	Gone          bool
	LayoutError   string
	RecordsExists bool
	Branch        string
	BranchError   string
	// RepoMissing and the two fields after it are read only for a missing records worktree.
	RepoMissing   bool
	RepoRoot      string
	RepoRootError string
	// MoveStanding and the two fields after it are read only for a records worktree that exists.
	MoveStanding   bool
	MoveWayForward string
	MoveError      string

	VanishedRead bool
	Vanished     bool

	RawRead bool
	Raw     bool

	MarkerRead        bool
	MarkerLayoutError string
	// MarkerError is the refusal of a marker that is blank in the records worktree.
	MarkerError string
	// CommittedMarkerError is the failure to read the marker committed on the records branch.
	CommittedMarkerError string
	MarkerFound          bool
	MigratedRead         bool
	MigratedError        string

	TreeAnchorRead  bool
	NamesError      string
	TreeAnchorError string
	Anchor          string

	JunctionsRead   bool
	Healthy         bool
	UnhealthyReason string
	WiredNames      []string
	WiredNamesError string

	StaleRead    bool
	Desired      []string
	DesiredError string
	OnDisk       []string
	ScanError    string
}

// ReconcileSweepFacts is what the reconcile sweep reads.
type ReconcileSweepFacts struct {
	// OriginRemote and AnchorFile are the names that the details word.
	OriginRemote string
	AnchorFile   string
	// Only is the slug of the one pair the sweep walks, empty for every pair.
	// Such a sweep makes no new records branch.
	Only string

	WorktreesRead bool
	Worktrees     []fabriclayout.WorktreeEntry
	// Index is the pair being walked, an index into Pairs.
	Index int
	Pairs []ReconcilePairFacts

	BindingRead bool
	Binding     WarpBindingFacts
}

// ReconcileSweepRule answers the next step of the reconcile sweep.
// It walks the worktrees in list order and finishes each pair before it asks for the next.
// It reads the warp binding after the last pair.
func ReconcileSweepRule(snapshot Snapshot) Answer {
	facts := snapshot.Sweep
	if !facts.WorktreesRead {
		return askSweep(FieldSweepWorktrees)
	}
	if len(facts.Pairs) > 0 {
		pair := facts.Pairs[facts.Index]
		if _, next := walkReconcilePair(facts, pair, snapshot.Outcomes[pair.FirstOutcome:]); next != nil {
			return *next
		}
	}
	switch {
	case len(facts.Pairs) < len(facts.Worktrees):
		return askSweep(FieldSweepPair)
	case !facts.BindingRead:
		return askSweep(FieldWarpBinding)
	}
	return Answer{}
}

// ReconcileSweepVerdict returns the result of the sweep the snapshot ended on, without its mutations.
func ReconcileSweepVerdict(snapshot Snapshot) fabriclayout.ReconcileResult {
	facts := snapshot.Sweep
	var result fabriclayout.ReconcileResult
	for i, pair := range facts.Pairs {
		end := len(snapshot.Outcomes)
		if i+1 < len(facts.Pairs) {
			end = facts.Pairs[i+1].FirstOutcome
		}
		pr, _ := walkReconcilePair(facts, pair, snapshot.Outcomes[pair.FirstOutcome:end])
		if pair.Vanished {
			pr = VanishedPair(pr)
		}
		result.Pairs = append(result.Pairs, pr)
	}
	result.WarpBinding, result.WarpBindingDetail = WarpBindingVerdict(facts.Binding)
	return result
}

// askSweep asks for one field of the sweep, which takes no lock.
func askSweep(field Field) Answer {
	return Answer{Phase: PhasePreLock, Read: []Field{field}}
}

// runActions lists actions as the next step.
func runActions(actions ...Action) *Answer {
	return &Answer{Actions: actions}
}

// readSweep asks for one field of the sweep as the next step.
func readSweep(field Field) *Answer {
	answer := askSweep(field)
	return &answer
}

// ranAmong returns the outcome of the action of kind among outcomes, and whether it ran.
func ranAmong(outcomes []Outcome, kind ActionKind) (Outcome, bool) {
	for _, outcome := range outcomes {
		if outcome.Action.Kind == kind {
			return outcome, true
		}
	}
	return Outcome{}, false
}

// addDetail appends text to the pair's detail, after "; " when a detail is already there.
func addDetail(pr *fabriclayout.ReconcilePairResult, text string) {
	if pr.Detail != "" {
		text = pr.Detail + "; " + text
	}
	pr.Detail = text
}

// walkReconcilePair walks one pair as far as its facts and outcomes reach.
// It returns the pair's result so far and its next step, nil once the pair is finished.
func walkReconcilePair(sweep ReconcileSweepFacts, pair ReconcilePairFacts, outcomes []Outcome) (fabriclayout.ReconcilePairResult, *Answer) {
	pr := fabriclayout.ReconcilePairResult{
		CodeWorktree:    filepath.ToSlash(pair.CodeWorktree),
		RecordsWorktree: filepath.ToSlash(pair.RecordsWorktree),
	}
	unreadable := ""
	switch {
	case pair.LayoutError != "":
		unreadable = "resolve layout: " + pair.LayoutError
	case pair.BranchError != "":
		unreadable = "read warp branch: " + pair.BranchError
	}

	switch {
	case pair.Gone:
	case unreadable != "":
		pr.Error = unreadable
		pr.Action = fabriclayout.ReconcileActionUnmanagedReported
	default:
		if next := repairReconcilePair(sweep, pair, outcomes, &pr); next != nil {
			return pr, next
		}
	}

	// A gone directory and a failed step may both be a concurrent teardown, so the pair is looked up again.
	if (pair.Gone || pr.Error != "") && !pair.VanishedRead {
		return pr, readSweep(FieldSweepVanished)
	}
	return pr, nil
}

// repairReconcilePair brings a readable pair's records worktree and junctions into place.
// It writes the result into pr and returns the next step, nil once nothing of the pair is left to do.
func repairReconcilePair(sweep ReconcileSweepFacts, pair ReconcilePairFacts, outcomes []Outcome, pr *fabriclayout.ReconcilePairResult) *Answer {
	if !pair.RecordsExists {
		if next := recreateRecordsWorktree(sweep, pair, outcomes, pr); next != nil {
			return next
		}
	} else {
		// A standing move record fails the pair before anything of it is touched.
		moveError := pair.MoveError
		if moveError == "" && pair.MoveStanding {
			moveError = pair.MoveWayForward
		}
		if moveError != "" {
			pr.Error = moveError
			pr.Action = fabriclayout.ReconcileActionUnmanagedReported
			return nil
		}
		restore, ran := ranAmong(outcomes, ActionLockDirRestore)
		switch {
		case !ran:
			return runActions(Action{Kind: ActionLockDirRestore, Path: pair.RecordsWorktree})
		case restore.Class != OutcomeDone:
			pr.Error = "restore weft lock directory: " + restore.Detail
		case restore.Produced.RestoredLockDir != "":
			addDetail(pr, "weft lock directory restored at "+restore.Produced.RestoredLockDir)
		}
	}

	if !ReconcileRepairsWiring(pair.RecordsExists, pr.Action, pr.Error) {
		return nil
	}
	wired, next := settleReconcileMarker(sweep, pair, outcomes, pr)
	if next != nil {
		return next
	}
	if !wired {
		if pr.Action == "" {
			pr.Action = fabriclayout.ReconcileActionUnmanagedReported
		}
		return nil
	}
	return repairReconcileJunctions(pair, outcomes, pr)
}

// recreateRecordsWorktree handles a pair whose records worktree is missing.
// It recreates it from the branch, creates a dormant one for a raw code worktree or reports the pair unmanaged.
func recreateRecordsWorktree(sweep ReconcileSweepFacts, pair ReconcilePairFacts, outcomes []Outcome, pr *fabriclayout.ReconcilePairResult) *Answer {
	if pair.RepoMissing {
		pr.Action = fabriclayout.ReconcileActionUnmanagedReported
		if pair.RepoRootError != "" {
			pr.Error = "resolve weft repo root: " + pair.RepoRootError
		} else {
			pr.Error = fmt.Sprintf("weft repo missing at %s; restore it or re-clone the hub", pair.RepoRoot)
		}
		return nil
	}

	branch := fabriclayout.RecordsBranchName(pair.Branch)
	resolve, ran := ranAmong(outcomes, ActionWeftBranchResolve)
	if !ran {
		return runActions(Action{Kind: ActionWeftBranchResolve, Store: StoreRecords, Ref: branch, Path: pair.CodeWorktree})
	}
	if resolve.Class != OutcomeDone {
		pr.Action = fabriclayout.ReconcileActionWeftRecreated
		pr.Error = "recreate weft worktree: " + resolve.Detail
		return nil
	}

	found := resolve.Produced
	if found.BranchExists {
		prune, pruned := ranAmong(outcomes, ActionWorktreePrune)
		if !pruned {
			return runActions(
				Action{Kind: ActionWorktreePrune, Store: StoreRecords},
				Action{Kind: ActionWorktreeAdd, Store: StoreRecords, Path: pair.RecordsWorktree, Ref: branch},
			)
		}
		pr.Action = fabriclayout.ReconcileActionWeftRecreated
		// The prune fails only when it cannot find the records repository, which the add then never reaches.
		if prune.Class != OutcomeDone {
			pr.Error = "recreate weft worktree: " + prune.Detail
			return nil
		}
		add, _ := ranAmong(outcomes, ActionWorktreeAdd)
		if add.Class != OutcomeDone {
			pr.Error = "recreate weft worktree: " + add.Detail
			// A branch this sweep took from origin goes again, so that a local one still proves a live pair.
			if _, deleted := ranAmong(outcomes, ActionRefDelete); !deleted && found.BranchFromOrigin {
				return runActions(Action{
					Kind: ActionRefDelete, Store: StoreRecords, Ref: branch,
					Owner: OwnedManaged, Dirt: DirtyCheckedOut, Undo: true,
				})
			}
			return nil
		}
		source := "existed"
		if found.BranchFromOrigin {
			source = "adopted from " + sweep.OriginRemote
		}
		pr.Detail = fmt.Sprintf("recreated weft worktree at %s (branch %s %s)", pair.RecordsWorktree, branch, source)
		return nil
	}

	if sweep.Only != "" {
		pr.Action = fabriclayout.ReconcileActionUnmanagedReported
		pr.Error = fmt.Sprintf("weft branch %s exists neither locally nor on %s, so no weft worktree was made", branch, sweep.OriginRemote)
		return nil
	}
	if !pair.RawRead {
		return readSweep(FieldSweepRaw)
	}
	if !pair.Raw {
		pr.Action = fabriclayout.ReconcileActionUnmanagedReported
		pr.Detail = fmt.Sprintf(
			"warp worktree %s is on branch %s with no weft sibling; run `lym fabric add` or `lym fabric reconcile`",
			pair.CodeWorktree, pair.Branch,
		)
		return nil
	}
	create, ran := ranAmong(outcomes, ActionDormantWeftCreate)
	if !ran {
		return runActions(Action{Kind: ActionDormantWeftCreate, Store: StoreRecords, Path: pair.CodeWorktree, Slug: pair.Slug, Ref: branch})
	}
	pr.Action = fabriclayout.ReconcileActionRawAdopted
	if create.Class != OutcomeDone {
		pr.Error = "adopt raw warp worktree: " + create.Detail
		return nil
	}
	pr.Detail = fmt.Sprintf("adopted raw warp worktree at %s; weft branch %s created dormant (re-run lym fabric reconcile to wire it)", pair.CodeWorktree, branch)
	return nil
}

// settleReconcileMarker judges the pair's anchor marker, recording one for a records branch that commits none.
// It reports whether wiring may go on, or the next step.
// A marker blank in the records worktree is refused, since the layout reads a blank marker as absent:
// wiring against that fallback would lay a second junction set at the repository root beside the live one.
func settleReconcileMarker(sweep ReconcileSweepFacts, pair ReconcilePairFacts, outcomes []Outcome, pr *fabriclayout.ReconcilePairResult) (bool, *Answer) {
	switch {
	case !pair.MarkerRead:
		return false, readSweep(FieldSweepMarker)
	case pair.MarkerLayoutError != "":
		pr.Error = "read the anchor: " + pair.MarkerLayoutError
		return false, nil
	case pair.MarkerError != "":
		pr.Error = pair.MarkerError
		return false, nil
	case pair.CommittedMarkerError != "":
		pr.Error = pair.CommittedMarkerError
		return false, nil
	case pair.MarkerFound:
		return true, nil
	case !pair.TreeAnchorRead:
		return false, readSweep(FieldSweepTreeAnchor)
	case pair.NamesError != "":
		pr.Error = "record the anchor: load fabric config: " + pair.NamesError
		return false, nil
	case pair.TreeAnchorError != "":
		pr.Error = "record the anchor: " + pair.TreeAnchorError
		return false, nil
	}

	commit, ran := ranAmong(outcomes, ActionAnchorMarkerCommit)
	if !ran {
		return false, runActions(Action{
			Kind: ActionAnchorMarkerCommit, Path: pair.RecordsWorktree, Paths: []string{pair.Anchor}, Message: "fabric reconcile: record anchor " + pair.Anchor,
		})
	}
	if commit.Class != OutcomeDone {
		pr.Error = "record the anchor: " + commit.Detail
		return false, nil
	}
	addDetail(pr, fmt.Sprintf("recorded anchor %s in %s", pair.Anchor, sweep.AnchorFile))
	if !pair.MigratedRead {
		return false, readSweep(FieldSweepMigrated)
	}
	if pair.MigratedError != "" {
		pr.Error = "read the recorded anchor: " + pair.MigratedError
		return false, nil
	}
	push, ran := ranAmong(outcomes, ActionPairPushSpawn)
	if !ran {
		return false, runActions(Action{Kind: ActionPairPushSpawn, Path: pair.CodeWorktree, Slug: pair.Slug})
	}
	// The next detached push carries the commit, so a failed spawn is a note.
	if push.Class != OutcomeDone {
		addDetail(pr, "the recorded anchor is not pushed yet: "+push.Detail)
	}
	return true, nil
}

// repairReconcileJunctions rewires a broken junction set, links the scratch directory and removes the stale junctions.
// A pair whose records worktree existed takes its action here; a recreated one keeps its own.
func repairReconcileJunctions(pair ReconcilePairFacts, outcomes []Outcome, pr *fabriclayout.ReconcilePairResult) *Answer {
	if !pair.JunctionsRead {
		return readSweep(FieldSweepJunctions)
	}
	switch {
	case !pair.Healthy:
		if pair.RecordsExists {
			pr.Action = fabriclayout.ReconcileActionJunctionRepointed
		}
		addDetail(pr, pair.UnhealthyReason)
		if pair.WiredNamesError != "" {
			pr.Error = "re-point junction: load fabric config: " + pair.WiredNamesError
			break
		}
		wire, ran := ranAmong(outcomes, ActionJunctionWire)
		if !ran {
			return runActions(Action{Kind: ActionJunctionWire, Path: pair.CodeWorktree, Slug: pair.Slug, Paths: pair.WiredNames})
		}
		if wire.Class != OutcomeDone {
			pr.Error = "re-point junction: " + wire.Detail
		} else {
			addDetail(pr, wire.Produced.RepointedDetail)
		}
	case pair.RecordsExists:
		pr.Action = fabriclayout.ReconcileActionAlreadyHealthy
	}

	// The scratch link is agent convenience, so its note never touches the action or the error.
	scratch, ran := ranAmong(outcomes, ActionScratchLink)
	if !ran {
		return runActions(Action{Kind: ActionScratchLink, Path: pair.CodeWorktree, Slug: pair.Slug})
	}
	if note := scratch.Produced.ScratchDetail; note != "" {
		addDetail(pr, note)
	}

	// Read after the wiring, which may create the directory the scan lists.
	switch {
	case !pair.StaleRead:
		return readSweep(FieldSweepJunctions)
	case pair.DesiredError != "":
		addDetail(pr, "stale-removal skipped: cannot load repo-wide fabric.yaml: "+pair.DesiredError)
		return nil
	case pair.ScanError != "":
		addDetail(pr, "stale-removal skipped: cannot scan on-disk junctions: "+pair.ScanError)
		return nil
	}

	var pending []Action
	var removed []string
	for _, name := range StaleJunctions(pair.Desired, pair.OnDisk) {
		i := slices.IndexFunc(outcomes, func(o Outcome) bool {
			return o.Action.Kind == ActionJunctionRemove && o.Action.Ref == name
		})
		switch {
		case i < 0:
			pending = append(pending, Action{Kind: ActionJunctionRemove, Path: pair.CodeWorktree, Slug: pair.Slug, Ref: name})
		case outcomes[i].Class == OutcomeDone:
			removed = append(removed, name)
		}
	}
	// A failed removal ends its list, so the ones not yet run are listed again.
	if len(pending) > 0 {
		return runActions(pending...)
	}
	action, detail := AfterStaleRemoval(pr.Action, removed)
	pr.Action = action
	if detail != "" {
		addDetail(pr, detail)
	}
	return nil
}
