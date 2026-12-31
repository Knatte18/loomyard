// state.go holds the durable run state Weaver keeps at _lym/weaver/state.json:
// the shared run-plan state, and the attempt, fixer and stop records.
// LoadState and SaveState are the only readers and writers of the live state.json;
// ParseState decodes a committed copy.

package weaverengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/state"
)

// stateFileName is state.json's fixed filename inside Weaver's run directory.
const stateFileName = "state.json"

// State is the durable run state persisted at <runDir>/state.json.
type State struct {
	// PlanRecordsCommit is the records-repository commit holding the plan that the first begin records.
	PlanRecordsCommit string `json:"planRecordsCommit,omitempty"`
	// State is the run-plan state: the plan fingerprint, the recorded partition and the batch records.
	// Its keys sit beside Weaver's own in state.json.
	runplan.State
	// Attempts records every batch attempt, in attempt order.
	Attempts []*AttemptState `json:"attempts,omitempty"`
	// LastEnd is the task branch's HEAD at the latest of two events:
	// a batch's attempt ending with any outcome, and a stopped batch being recorded done without an attempt.
	LastEnd string `json:"lastEnd,omitempty"`
	// Fixers records every plan-level verify fixer, in spawn order.
	Fixers []*FixerState `json:"fixers,omitempty"`
	// FixCommits holds the summary lines of the verify fixers' commits that precede a later batch.
	FixCommits []string `json:"fixCommits,omitempty"`
	// Stop is the row's last batch, needs-parent or verify stop that has not been moved past.
	// A batch begin leaves it alone, which a re-entry's Reentered marking needs.
	// A batch recorded done or a passing verify re-run clears it.
	// So does the re-entry of a verify stop whose plan has since gained a card.
	Stop *StopRecord `json:"stop,omitempty"`
}

// AttemptState is one batch attempt's record.
type AttemptState struct {
	// Batch is the number of the batch the attempt builds.
	Batch int `json:"batch"`
	// Number is the attempt number, one up per attempt of the batch: a same-rung retry and a re-entry attempt included.
	Number int `json:"number"`
	// Rung is the ladder rung the attempt runs on.
	Rung int `json:"rung"`
	// ReportPath is the attempt's report file, fixed before the spawn: the strand's identity.
	ReportPath string `json:"reportPath"`
	// StrandGUID and StrandName identify the attempt's strand.
	// They stay empty until the spawn returns or an attach reads them from shuttle's run record.
	StrandGUID string `json:"strandGuid,omitempty"`
	StrandName string `json:"strandName,omitempty"`
	// InFlight reports whether the attempt's strand may still be running.
	InFlight bool `json:"inFlight,omitempty"`
	// Outcome is empty while the attempt is in flight, then done, failed, lost, needs_parent, unjudged or fault.
	Outcome string `json:"outcome,omitempty"`
	// Cause says why an attempt that did not record done ended so.
	Cause string `json:"cause,omitempty"`
	// Uncommitted holds the paths the attempt left uncommitted, which a reset counts as the run's own.
	// It holds none of DirtyAtStart, and is empty for a lost attempt with no recorded strand.
	// When a resume finds the recorded strand gone, it holds the paths uncommitted at the resume.
	// An edit made between the crash and the resume is then among them, and a reset discards it.
	Uncommitted []string `json:"uncommitted,omitempty"`
	// DirtyAtStart holds the paths uncommitted before the attempt started that no earlier attempt left.
	DirtyAtStart []string `json:"dirtyAtStart,omitempty"`
	// Delivered holds the decision headings already sent to the attempt's strand.
	Delivered []string `json:"delivered,omitempty"`
	// BeganAt is the attempt's start time in RFC 3339.
	BeganAt string `json:"beganAt,omitempty"`
	// Reentry is set on the first attempt a re-entry after a stop starts.
	// The batch's same-rung retry allowance starts counting again from it.
	Reentry bool `json:"reentry,omitempty"`
	// DriftGateFailed reports that the attempt asked for a drift amendment while the row's drift gate still failed.
	DriftGateFailed bool `json:"driftGateFailed,omitempty"`
}

// FixerState is one plan-level verify fixer's record.
type FixerState struct {
	// Number is the fixer's number, one up per fixer of the run.
	Number int `json:"number"`
	// ReplyPath is the fixer's reply file, fix-<n>.md in the reports directory.
	ReplyPath string `json:"replyPath"`
	// Rung is the ladder rung the fixer runs on.
	Rung int `json:"rung"`
	// Record is the fixer strand's record, nil until it is saved.
	Record *gatefixer.Record `json:"record,omitempty"`
	// StrandName is the fixer strand's name.
	StrandName string `json:"strandName,omitempty"`
	// Outcome is empty while the fixer runs, then its verdict.
	Outcome string `json:"outcome,omitempty"`
	// Findings is the verify failure the fixer was given.
	Findings string `json:"findings,omitempty"`
	// Delivered holds the decision headings already sent to the fixer's strand.
	Delivered []string `json:"delivered,omitempty"`
	// Reentry is set on the first fixer a verify re-entry spawns.
	Reentry bool `json:"reentry,omitempty"`
}

// StopRecord is the stop a run starts again from.
// A plan-conflict stop and a fault in Weaver's own config or state record none.
type StopRecord struct {
	// Kind is batch, needs_parent or verify.
	Kind string `json:"kind"`
	// Batch is the stopped batch, for a batch or needs_parent stop.
	Batch int `json:"batch,omitempty"`
	// Rung is the ladder rung the stop was on.
	Rung int `json:"rung,omitempty"`
	// Reentered is set by the save that records the first attempt or fixer the stop's re-entry starts.
	// So a re-entry marks no second Reentry.
	Reentered bool `json:"reentered,omitempty"`
	// DriftAmendments counts the parent's drift amendments when a needs-parent stop was recorded,
	// so its re-entry can tell whether one was recorded since.
	// A batch stop of the same batch that replaces that stop keeps the count.
	// A stop with DriftAmendmentsUnread set then takes the count its first re-entry reads, when it awaits an amendment.
	DriftAmendments int `json:"driftAmendments,omitempty"`
	// DriftAmendmentsUnread marks a stop whose amendments are unread.
	// DriftAmendments then counts nothing.
	DriftAmendmentsUnread bool `json:"driftAmendmentsUnread,omitempty"`
	// DriftAmendmentsCounted marks a batch stop that keeps a needs-parent stop's count, which may be zero.
	// A needs-parent stop holds a count without it.
	DriftAmendmentsCounted bool `json:"driftAmendmentsCounted,omitempty"`
	// DriftAmendmentsFrom is the index of the first drift amendment the batch's attempts are told.
	// It is set when an earlier needs-parent stop of the batch starts them ahead of DriftAmendments.
	DriftAmendmentsFrom *int `json:"driftAmendmentsFrom,omitempty"`
	// AwaitsDriftAmend marks a needs-parent stop whose attempt asked for a drift amendment over a failing drift gate.
	// Its re-entry proceeds only once the parent records another drift amendment, an acceptance or a rejection.
	AwaitsDriftAmend bool `json:"awaitsDriftAmend,omitempty"`
}

// holdsAmendmentCount reports whether the stop holds a count of the drift amendments, read or unread.
func (s *StopRecord) holdsAmendmentCount() bool {
	return s.Kind == stopKindNeedsParent || s.DriftAmendmentsCounted
}

// firstToldAmendment returns the index of the first drift amendment the batch's attempts are told.
// It also reports whether the stop knows that index.
func (s *StopRecord) firstToldAmendment() (int, bool) {
	switch {
	case !s.holdsAmendmentCount():
		return 0, false
	case s.DriftAmendmentsFrom != nil:
		return *s.DriftAmendmentsFrom, true
	default:
		return s.DriftAmendments, !s.DriftAmendmentsUnread
	}
}

// StateRel returns the state file's anchor-relative path, `_lym/weaver/state.json`, always with forward slashes.
func StateRel() string {
	return path.Join(DirRel(), stateFileName)
}

// ParseState decodes a past copy of the state file from data, the bytes a commit stores.
// A key the type does not declare is ignored.
func ParseState(data []byte) (State, error) {
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("weaver: decode state: %w", err)
	}
	return st, nil
}

// BegunBatches reports whether a non-nil st holds a batch record.
func BegunBatches(st *State) bool {
	return st != nil && len(st.Batches) > 0
}

// LoadState reads <runDir>/state.json, locked against <scratchDir>/state.json.lock.
// A missing file returns (nil, nil): no run has started yet, so it is not an error.
// An unreadable or malformed file is a wrapped error naming the path.
// A key the type does not know is kept, never refused.
func LoadState(runDir, scratchDir string) (*State, error) {
	statePath := filepath.Join(runDir, stateFileName)
	lockPath := filepath.Join(scratchDir, stateFileName+".lock")

	st, found, err := state.ReadJSON[State](statePath, lockPath)
	if err != nil {
		return nil, fmt.Errorf("weaver: load state %s: %w", statePath, err)
	}
	if !found {
		return nil, nil
	}
	return &st, nil
}

// SaveState writes st to <runDir>/state.json under an exclusive lock at <scratchDir>/state.json.lock.
// It creates the scratch directory when missing, and the file is never left half-written.
func SaveState(runDir, scratchDir string, st *State) error {
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		return fmt.Errorf("weaver: create scratch dir %s: %w", scratchDir, err)
	}
	statePath := filepath.Join(runDir, stateFileName)
	lockPath := filepath.Join(scratchDir, stateFileName+".lock")

	if err := state.WriteJSON(statePath, lockPath, *st); err != nil {
		return fmt.Errorf("weaver: save state %s: %w", statePath, err)
	}
	return nil
}
