// anchorchange.go holds the rules of a change of a worktree's anchor: its kind, landed verdict, refusals, steps and undo.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// FieldAnchorUpstream is the fetched upstream tip of the records worktree an integration rebuilds on.
const FieldAnchorUpstream Field = "anchor_upstream"

// The action kinds only an anchor change lists.
// Each kind's comment names the fields of an action that the kind reads.
const (
	// ActionAnchorUnwire removes the wiring of the junction set Paths from the verb's worktree at the anchor Anchor:
	// Anchor and Paths.
	ActionAnchorUnwire ActionKind = "anchor_unwire"
	// ActionWeftContentMove moves records content between anchors in one commit: Path, Paths, FromAnchor and Anchor.
	// The content is that of the junction set Paths in the records worktree at Path.
	// It moves from the anchor FromAnchor to the anchor Anchor.
	// It produces Committed once that commit ran, even when it fails after it.
	ActionWeftContentMove ActionKind = "weft_content_move"
	// ActionWeftIntegrate rebuilds a records branch on an upstream tip: Path, SHA, Paths, FromAnchor and Anchor.
	// The branch is that of the records worktree at Path, and the tip is SHA.
	// The junction set Paths moves from the anchor FromAnchor to the anchor Anchor.
	// It produces Committed once the branch moved, even when it fails after it.
	ActionWeftIntegrate ActionKind = "weft_integrate"
	// ActionLymDirMove moves the never-tracked directory between anchors: Path, Paths and LookErr.
	// The directory is that of the records worktree at Path.
	// Paths holds the source anchor and the destination anchor.
	// LookErr is a failed look for the directory.
	ActionLymDirMove ActionKind = "lym_dir_move"
	// ActionMovePathsRestore puts the paths a move rewrites back to HEAD: Path, Paths, FromAnchor and Anchor.
	// The move is that of the junction set Paths from the anchor FromAnchor to the anchor Anchor.
	// The paths are those of the records worktree at Path.
	// Message is the cause of the undo when no action's error is, which the engine's runner does not read.
	ActionMovePathsRestore ActionKind = "move_paths_restore"
	// ActionMoveRecordWrite writes MoveRecord as the move record of the records worktree at Path: Path and MoveRecord.
	ActionMoveRecordWrite ActionKind = "move_record_write"
)

// AnchorChangeFacts is what a change of a worktree's anchor reads, and what its actions record about what they made.
type AnchorChangeFacts struct {
	Slug     string
	WeftPath string
	// MarkerName is the name of the anchor marker file, and LymDirName that of the never-tracked directory.
	MarkerName string
	LymDirName string
	// WiredNames are the junction names a wiring of the worktree at an anchor covers.
	WiredNames []string
	// Target is the requested anchor, and From and To the anchors the change moves between.
	Target   string
	From, To string

	// RecordStanding reports that a move record stood before the change was begun, and Record is it.
	RecordStanding bool
	Record         fabriclayout.MoveRecord

	Marker      string
	MarkerFound bool

	// UpstreamAdds reports that the fetched upstream has commits the head lacks.
	UpstreamAdds   bool
	HeadAnchor     string
	UpstreamAnchor string
	// Upstream is the upstream tip an integration rebuilds on, empty while none is known.
	Upstream       string
	UpstreamInHead bool

	// UpstreamFetchRead reports that FieldAnchorUpstream was read.
	// FetchedUpstream is empty when there is no fetched upstream, and FetchedUpstreamErr keeps the read's failure.
	UpstreamFetchRead  bool
	FetchedUpstream    string
	FetchedUpstreamErr error

	// OldLym and NewLym report a never-tracked directory under From and To, and LymErr a failure to look for one.
	// NewLymErr is the failure of the look under To alone.
	OldLym    bool
	NewLym    bool
	LymErr    error
	NewLymErr error
}

// AnchorCommitted reports whether the records commit or branch move of the change in snapshot has run.
// A failure after it leaves the change landed, so nothing is undone.
func AnchorCommitted(snapshot Snapshot) bool {
	return slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		kind := outcome.Action.Kind
		return (kind == ActionWeftContentMove || kind == ActionWeftIntegrate) && outcome.Produced.Committed
	})
}

// MovesLymDir reports whether the change relocates the never-tracked directory.
func (f AnchorChangeFacts) MovesLymDir() bool {
	return filepath.Clean(f.From) != filepath.Clean(f.To)
}

// kind is the standing record's kind when one stands, and the kind the facts give otherwise.
func (f AnchorChangeFacts) kind() string {
	if f.RecordStanding {
		return f.Record.Kind
	}
	return AnchorChangeKind(f)
}

// Rerun names the verb that finishes the change, as a way forward: it needs only Slug and To.
func (f AnchorChangeFacts) Rerun() string {
	return fmt.Sprintf("`lym fabric anchor %s --set %s`", f.Slug, f.To)
}

// recordsAction is an action of kind on the records content the change moves between its anchors.
func (f AnchorChangeFacts) recordsAction(kind ActionKind) Action {
	return Action{Kind: kind, Path: f.WeftPath, FromAnchor: f.From, Anchor: f.To, Paths: f.WiredNames}
}

// AnchorChangeKind is the kind of a new change.
// It is fabriclayout.MoveKindIntegrate when the upstream adds commits and the two tips carry different anchors.
// Otherwise it is fabriclayout.MoveKindMove when the anchors the change moves between differ by path.
// Any other change has no kind.
func AnchorChangeKind(facts AnchorChangeFacts) string {
	switch {
	case facts.UpstreamAdds && filepath.Clean(facts.HeadAnchor) != filepath.Clean(facts.UpstreamAnchor):
		return fabriclayout.MoveKindIntegrate
	case facts.MovesLymDir():
		return fabriclayout.MoveKindMove
	}
	return ""
}

// AnchorChangeLanded reports whether the records HEAD already carries the change:
// its committed marker is the new anchor, and an integration also holds the upstream tip it was rebuilt on.
func AnchorChangeLanded(facts AnchorChangeFacts) bool {
	if !facts.MarkerFound || filepath.Clean(facts.Marker) != filepath.Clean(facts.To) {
		return false
	}
	return facts.kind() != fabriclayout.MoveKindIntegrate || (facts.Upstream != "" && facts.UpstreamInHead)
}

// AnchorChangeRefusal words the refusal of a change before anything is moved, and returns empty when there is none.
// With a standing record it refuses another target than the record's.
// With none it first refuses a records branch with no committed marker.
// It then refuses a never-tracked directory already standing under the new anchor of a change that moves it.
func AnchorChangeRefusal(facts AnchorChangeFacts) string {
	if facts.RecordStanding {
		record := facts.Record
		if filepath.Clean(record.B) == filepath.Clean(facts.Target) {
			return ""
		}
		return fmt.Sprintf("a change of the anchor of %s from %s to %s was interrupted, so a change to %s is refused; run `lym fabric anchor %s --set %s` to finish it",
			facts.Slug, record.A, record.B, facts.Target, facts.Slug, record.B)
	}
	switch {
	case !facts.MarkerFound || facts.Marker == "":
		return fmt.Sprintf("the weft of %s has no committed %s, so its anchor is not recorded; run `lym fabric reconcile` to record it, then run the verb again",
			facts.Slug, facts.MarkerName)
	case facts.MovesLymDir() && facts.NewLym:
		return fmt.Sprintf("the weft of %s already holds %s; move it out of the way, then run the verb again",
			facts.Slug, filepath.Join(facts.To, facts.LymDirName))
	}
	return ""
}

// AnchorRecoveryRefusal words the refusal to recover a records worktree holding both never-tracked directories.
// Those are the ones under the old and the new anchor.
// Only the operator can merge the two directories.
// It returns empty when at most one anchor holds one.
func AnchorRecoveryRefusal(facts AnchorChangeFacts) string {
	if !facts.OldLym || !facts.NewLym {
		return ""
	}
	return fmt.Sprintf("the weft of %s holds both %s and %s; merge %s into %s by hand and remove it, then run %s again",
		facts.Slug, filepath.Join(facts.WeftPath, facts.From, facts.LymDirName), filepath.Join(facts.WeftPath, facts.To, facts.LymDirName),
		filepath.Join(facts.To, facts.LymDirName), filepath.Join(facts.From, facts.LymDirName), facts.Rerun())
}

// AnchorApplyRule lists the records steps of a change.
// A landed change that a standing record names only moves the never-tracked directory after it, with no lock.
// Any other change takes the lock, unwires the old anchor, and moves or integrates the records content.
// A failure before the records commit or branch move lists AnchorRollback, and one after it lists nothing.
// A failed undo step ends the flow.
func AnchorApplyRule(snapshot Snapshot) Answer {
	facts := snapshot.AnchorChange
	_, lymMoved := ranAmong(snapshot.Outcomes, ActionLymDirMove)
	// A failed look lists the move too, so that running it reports the failure.
	settle := facts.MovesLymDir() && !lymMoved && (facts.LymErr != nil || (facts.OldLym && !facts.NewLym))
	settleAnswer := Answer{}
	if settle {
		settleAnswer.Actions = []Action{{Kind: ActionLymDirMove, Path: facts.WeftPath, Paths: []string{facts.From, facts.To}, LookErr: facts.LymErr}}
	}
	if facts.RecordStanding && AnchorChangeLanded(facts) {
		return settleAnswer
	}
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock}
	}
	if _, undoing := ranAmong(snapshot.Outcomes, ActionMovePathsRestore); undoing {
		return Answer{}
	}
	rollback := func(cause string) Answer {
		actions := AnchorRollback(snapshot)
		actions[0].Message = cause
		return Answer{Actions: actions}
	}
	if lastFailed(snapshot) {
		if AnchorCommitted(snapshot) {
			return Answer{}
		}
		return rollback("")
	}

	unwire := Action{Kind: ActionAnchorUnwire, Anchor: facts.From, Paths: facts.WiredNames}
	_, unwired := ranAmong(snapshot.Outcomes, ActionAnchorUnwire)
	if facts.kind() != fabriclayout.MoveKindIntegrate {
		if !unwired {
			return Answer{Actions: []Action{unwire, facts.recordsAction(ActionWeftContentMove)}}
		}
		return Answer{}
	}

	tip := facts.Upstream
	if tip == "" {
		switch {
		case !unwired:
			return Answer{Actions: []Action{unwire}}
		case !facts.UpstreamFetchRead:
			return Answer{Phase: PhaseUnderLock, Read: []Field{FieldAnchorUpstream}}
		case facts.FetchedUpstreamErr != nil:
			return rollback(facts.FetchedUpstreamErr.Error())
		case facts.FetchedUpstream == "":
			return rollback(fmt.Sprintf("the weft of %s has no fetched upstream to integrate", facts.Slug))
		}
		tip = facts.FetchedUpstream
	}
	if _, integrated := ranAmong(snapshot.Outcomes, ActionWeftIntegrate); integrated {
		return settleAnswer
	}
	record := fabriclayout.MoveRecord{A: facts.From, B: facts.To, Kind: facts.kind(), U: tip}
	integrate := facts.recordsAction(ActionWeftIntegrate)
	integrate.SHA = tip
	actions := []Action{{Kind: ActionMoveRecordWrite, Path: facts.WeftPath, MoveRecord: &record}, integrate}
	if !unwired {
		actions = append([]Action{unwire}, actions...)
	}
	return Answer{Actions: actions}
}

// AnchorWireRule lists the steps after the records steps: the wiring at the new anchor, then the workspace files.
// It takes no lock, and a failed step ends the flow.
func AnchorWireRule(snapshot Snapshot) Answer {
	if len(snapshot.Outcomes) > 0 {
		return Answer{}
	}
	facts := snapshot.AnchorChange
	return Answer{Actions: []Action{
		{Kind: ActionJunctionWire, Anchor: facts.To, Paths: facts.WiredNames},
		{Kind: ActionWorkspaceRegenerate, Anchor: facts.To},
	}}
}

// AnchorRollback is the inverse list of a failure before the records commit or branch move.
// It restores the moved paths and then moves the never-tracked directory back when the new anchor holds it,
// or the look under it failed; a failed look under the old anchor does not count.
// Last it rewires the old anchor and removes the move record.
func AnchorRollback(snapshot Snapshot) []Action {
	facts := snapshot.AnchorChange
	actions := []Action{facts.recordsAction(ActionMovePathsRestore)}
	if facts.MovesLymDir() && (facts.NewLym || facts.NewLymErr != nil) {
		actions = append(actions, Action{Kind: ActionLymDirMove, Path: facts.WeftPath, Paths: []string{facts.To, facts.From}, LookErr: facts.NewLymErr})
	}
	return append(actions,
		Action{Kind: ActionJunctionWire, Anchor: facts.From, Paths: facts.WiredNames},
		Action{Kind: ActionMoveRecordRemove, Path: facts.WeftPath},
	)
}
