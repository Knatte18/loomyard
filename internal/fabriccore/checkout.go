// checkout.go holds the flow that switches a pair to another branch: its refusals, its phase requests and its actions.
// It also holds the inverse list of a failed switch, the verdict a checkout ends in and the paths a checkout reports.

package fabriccore

import (
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a checkout asks for.
const (
	// FieldCheckoutGuards is what is read of the records worktree before a switch is considered.
	FieldCheckoutGuards Field = "checkout_guards"
	// FieldCheckoutTarget is the anchor of the target records branch against the worktree's.
	FieldCheckoutTarget Field = "checkout_target"
	// FieldCheckoutBranches is the two branches checked out before the switch.
	FieldCheckoutBranches Field = "checkout_branches"
)

// The action kinds only a checkout lists.
// Each kind's comment names the fields of an action that the kind reads.
const (
	// ActionCodeSwitch switches the code worktree to a branch: Ref and Undo.
	ActionCodeSwitch ActionKind = "code_switch"
	// ActionRecordsSwitch switches the records worktree: Ref and Undo.
	// The forward switch takes the code branch and finds, adopts or forks its records branch, which produces Created.
	// The inverse switch, with Undo, takes the records branch to return to.
	ActionRecordsSwitch ActionKind = "records_switch"
	// ActionCorrespondenceRefresh rebuilds the index of which commits belong together and reads no field.
	ActionCorrespondenceRefresh ActionKind = "correspondence_refresh"
)

// CheckoutFacts is what a checkout is handed and reads, and what its actions record about what they made.
// Each read keeps its own error, to be returned unchanged.
type CheckoutFacts struct {
	// Branch is the code branch to switch to.
	Branch string
	// Worktree is the code worktree that switches.
	Worktree string
	// Read holds the fields read so far.
	Read map[Field]bool

	// EmptyMarker is the refusal of a records worktree whose anchor marker is blank.
	EmptyMarker error
	// MoveRecord is the refusal of a standing anchor move record, and MoveRecordErr a failure to look for one.
	MoveRecord    error
	MoveRecordErr error
	MergeBlocked  bool
	MergeErr      error
	RecordsDirty  bool
	DirtyErr      error

	// AnchorRefusal is the refusal of a target anchored elsewhere, and TargetErr a failure to compare the anchors.
	AnchorRefusal error
	TargetErr     error

	// CodeBranch is the code branch checked out before the switch.
	CodeBranch string
	// RecordsBranch is the records branch checked out before the switch, empty for a detached HEAD.
	RecordsBranch string
	CodeBranchErr error
}

// CheckoutRule returns the answer the flow of a checkout gives to snapshot.
// It refuses before anything is switched, then lists the switch of both sides, the wiring and the index refresh.
// A failed records switch or wiring lists the inverse switches and the delete of a records branch it created.
// A failed inverse action ends its list, and the next answer lists the rest.
// A read that failed answers nothing.
func CheckoutRule(snapshot Snapshot) Answer {
	facts := snapshot.Checkout
	ask := func(field Field) Answer { return Answer{Phase: PhasePreLock, Read: []Field{field}} }
	refuse := func(reason, wayForward string) Answer {
		return Answer{Refusal: &Refusal{Reason: reason, WayForward: wayForward}}
	}

	switch {
	case !facts.Read[FieldCheckoutGuards]:
		return ask(FieldCheckoutGuards)
	case facts.EmptyMarker != nil:
		return refuse(facts.EmptyMarker.Error(), "")
	case facts.MoveRecord != nil:
		return refuse(facts.MoveRecord.Error(), "")
	case facts.MoveRecordErr != nil || facts.MergeErr != nil:
		return Answer{}
	case facts.MergeBlocked:
		return refuse("a merge is in progress", `run "lym fabric merge --continue" or "lym fabric merge --abort" first`)
	case facts.DirtyErr != nil:
		return Answer{}
	case facts.RecordsDirty:
		return refuse("weft worktree has uncommitted changes", "stash or commit before checkout")
	case !facts.Read[FieldCheckoutTarget]:
		return ask(FieldCheckoutTarget)
	case facts.AnchorRefusal != nil:
		return refuse(facts.AnchorRefusal.Error(), "")
	case facts.TargetErr != nil:
		return Answer{}
	case !facts.Read[FieldCheckoutBranches]:
		return ask(FieldCheckoutBranches)
	case facts.CodeBranchErr != nil:
		return Answer{}
	}

	if len(snapshot.Outcomes) == 0 {
		return Answer{Actions: []Action{
			{Kind: ActionCodeSwitch, Ref: facts.Branch},
			{Kind: ActionRecordsSwitch, Ref: facts.Branch},
			{Kind: ActionJunctionWire, Path: facts.Worktree},
			{Kind: ActionCorrespondenceRefresh},
		}}
	}

	failed := slices.IndexFunc(snapshot.Outcomes, func(outcome Outcome) bool { return outcome.Class != OutcomeDone })
	if failed < 0 {
		return Answer{}
	}
	// A failed code switch changed nothing, and a failed index refresh leaves a complete switch.
	if kind := snapshot.Outcomes[failed].Action.Kind; kind != ActionRecordsSwitch && kind != ActionJunctionWire {
		return Answer{}
	}

	inverse := []Action{{Kind: ActionCodeSwitch, Ref: facts.CodeBranch, Undo: true}}
	if facts.RecordsBranch != "" {
		inverse = append(inverse, Action{Kind: ActionRecordsSwitch, Ref: facts.RecordsBranch, Undo: true})
	}
	created := slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		return outcome.Action.Kind == ActionRecordsSwitch && !outcome.Action.Undo && outcome.Produced.Created
	})
	if created {
		inverse = append(inverse, Action{
			Kind: ActionRefDelete, Store: StoreRecords, Ref: fabriclayout.RecordsBranchName(facts.Branch),
			Owner: OwnedManaged, Dirt: DirtyCheckedOut, Undo: true,
		})
	}
	run := len(snapshot.Outcomes) - failed - 1
	if run >= len(inverse) {
		return Answer{}
	}
	return Answer{Actions: inverse[run:]}
}

// CheckoutVerdict reports whether the checkout that ended on snapshot regenerates the hub workspace file.
// It also reports whether the switch stands with the index refresh failed.
// Every checkout that passed its refusals and read the code branch regenerates, a rolled-back one included.
func CheckoutVerdict(snapshot Snapshot) (regenerate bool, refreshFailed bool) {
	facts := snapshot.Checkout
	regenerate = facts.Read[FieldCheckoutBranches] && facts.CodeBranchErr == nil
	refreshFailed = slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		return outcome.Action.Kind == ActionCorrespondenceRefresh && outcome.Class != OutcomeDone
	})
	return regenerate, refreshFailed
}

// CheckoutPaths returns the paths a checkout's state reports:
// the changed paths made relative to root and slash-separated, and the untracked paths.
// Both are sorted and never nil.
// Every changed path lies under root.
func CheckoutPaths(root string, changed, untracked []string) (relChanged, sortedUntracked []string) {
	relChanged = make([]string, 0, len(changed))
	for _, path := range changed {
		// Rel fails only for a path with no way from root, which a path under root is not.
		rel, _ := filepath.Rel(root, path)
		relChanged = append(relChanged, filepath.ToSlash(rel))
	}
	slices.Sort(relChanged)
	sortedUntracked = append([]string{}, untracked...)
	slices.Sort(sortedUntracked)
	return relChanged, sortedUntracked
}
