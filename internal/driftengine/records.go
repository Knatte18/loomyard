// records.go — the scope record and the capture record, and their locked reads and writes.
//
// Every record is JSON written through internal/state,
// so a key a newer binary wrote survives an older binary's rewrite.

package driftengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/state"
)

// The scope a task's regression covers.
const (
	// ScopeOff records that the task is not regression-checked.
	ScopeOff = "off"
	// ScopeFull records that the task is checked whole.
	ScopeFull = "full"
)

// The state of a capture.
const (
	// CaptureRunning records a capture in progress.
	CaptureRunning = "running"
	// CapturePassed records a capture that exited 0 and wrote a baseline.
	CapturePassed = "passed"
	// CaptureFailed records a capture that did not produce a baseline.
	CaptureFailed = "failed"
)

// ScopeRecord is the task's recorded regression scope and what has been decided about its drift.
// The zero ScopeRecord is not valid: a record that was never written is absent, not zero.
type ScopeRecord struct {
	// Scope is ScopeOff or ScopeFull.
	Scope string `json:"scope"`
	// RecordedAt is the RFC 3339 time the scope was recorded.
	RecordedAt string `json:"recorded_at"`
	// AwaitedAt is the RFC 3339 time a passed Drift-Await or a deferral set.
	AwaitedAt string `json:"awaited_at"`
	// Deferred is true when the caller deferred the baseline instead of capturing it.
	Deferred bool `json:"deferred"`
	// WaivedReason is why the caller waived the compare.
	WaivedReason string `json:"waived_reason"`
	// WaivedAt is the RFC 3339 time of the waiver.
	WaivedAt string `json:"waived_at"`
	// BaselineHead is the commit of the baseline the counted capture read, the task's branch point.
	BaselineHead string `json:"baseline_head"`
	// ScopeSource is the config key that set scope off, such as drift.scope, and empty for any other scope.
	ScopeSource string `json:"scope_source,omitempty"`
	// Diff is the config's diff mode, DiffLines or DiffCommand, recorded once so a later config change never moves a running task.
	Diff string `json:"diff,omitempty"`
	// KeyPatterns are the config's key patterns, recorded with Diff.
	KeyPatterns []string `json:"key_patterns,omitempty"`
	// Volatile is what the config's diff ignores, recorded with Diff.
	Volatile Volatile `json:"volatile,omitzero"`
	// Metadata is the capture files and line keys the expect agent marked as metadata, not results, recorded at the seal.
	// No later listing, check or gate shows them, and the landing names them.
	Metadata Volatile `json:"metadata,omitzero"`
	// ExpectSession marks the expect agent's session.
	ExpectSession SessionMark `json:"expect_session,omitzero"`
	// JudgeSession marks the judge's session.
	JudgeSession SessionMark `json:"judge_session,omitzero"`
	// Amendments are the changes the parent made to the sealed expectation or the records, in order.
	Amendments []Amendment `json:"amendments,omitempty"`
	// LastCheck is the result of the last drift check.
	LastCheck CheckResult `json:"last_check,omitzero"`
	// LastPassHead is the code head of the last passing check, and empty before one.
	LastPassHead string `json:"last_pass_head,omitempty"`
	// LastPassAmendments is the number of amendments recorded when the last check passed.
	LastPassAmendments int `json:"last_pass_amendments,omitempty"`
	// Unsealed is true when the run passed Drift-Expect without sealing an expectation, so containment reads an empty one.
	Unsealed bool `json:"unsealed,omitempty"`
	// SnapshotLost is true when the judge's snapshot of the checkouts could not be restored, or a goto set it aside.
	// The next judge step then takes a new one.
	SnapshotLost bool `json:"snapshot_lost,omitempty"`
}

// SessionMark records whether an agent session, the expect agent's or the judge's, is open.
type SessionMark struct {
	// Open is true from the session's start until its return closes it.
	Open bool `json:"open"`
	// OpenedAt is the RFC 3339 time the mark opened.
	// The expect mark keeps it on a return without an error: OpenedAt set on a closed mark records an ended session.
	OpenedAt string `json:"opened_at,omitempty"`
	// SpawnID is the id of the spawn that opened the mark.
	SpawnID string `json:"spawn_id,omitempty"`
	// GuardHalt records the judge guard's last halt of the judge session, and is nil while the guard found nothing.
	GuardHalt *GuardHalt `json:"guard_halt,omitempty"`
	// CheckedAt is the RFC 3339 time of the latest guard check that found the open session unchanged.
	// A snapshot retake that started a new window also sets it.
	// It starts the window the judge run that follows could edit in, so the time the run sat halted lies outside it.
	CheckedAt string `json:"checked_at,omitempty"`
	// EndedAt is the RFC 3339 time a judge ended with no rulings and no live chair, which leaves the session open.
	// It ends the window the session could edit in, and is empty while the session runs.
	// A guard check that finds the session unchanged clears it, since the resumed run reopens the session.
	EndedAt string `json:"ended_at,omitempty"`
}

// GuardHalt records a Stuck of the judge guard over a judge session.
type GuardHalt struct {
	// At is the RFC 3339 time of the first guard halt that found the judge session no longer running.
	// It ends the window the session could edit in.
	// It is empty while the judge's chair is live, and when the judge's recorded end already bounds the window.
	At string `json:"at"`
	// Changes names what the last guard check found changed since the snapshot.
	Changes []string `json:"changes,omitempty"`
}

// Amendment is one change the run's parent made to the sealed expectation or the records.
type Amendment struct {
	// By is the caller label that made the amendment.
	By string `json:"by"`
	// At is the RFC 3339 time of the amendment.
	At string `json:"at"`
	// Kind is `entries`, `restore`, `discard` or `accept`.
	Kind string `json:"kind"`
	// Entries is the amended YAML of an `entries` amendment, shaped like expected.yaml, and empty for the other kinds.
	Entries string `json:"entries,omitempty"`
	// Accepted names the paths an `accept` amendment took into the judge snapshot, one per line.
	// It is empty for the other kinds.
	Accepted string `json:"accepted,omitempty"`
}

// CheckResult is what the last drift check found, which the verdict renders.
type CheckResult struct {
	// Head is the code head the check ran at.
	Head string `json:"head"`
	// Passed reports that the check found nothing left to judge or stop on.
	Passed bool `json:"passed"`
	// At is the RFC 3339 time of the check.
	At string `json:"at"`
	// Mode is DiffLines or DiffCommand.
	Mode string `json:"mode"`
	// Changed, Expected, Matched, Reused and Unexpected count cells found, covered, judged matching, reused, or unexplained.
	Changed    int `json:"changed"`
	Expected   int `json:"expected"`
	Matched    int `json:"matched"`
	Reused     int `json:"reused"`
	Unexpected int `json:"unexpected"`
	// UnexpectedCells names each cell nothing explains.
	UnexpectedCells []string `json:"unexpected_cells,omitempty"`
	// UncoveredEntries names each expectation entry that covers no cell.
	UncoveredEntries []string `json:"uncovered_entries,omitempty"`
	// CompareExit is the compare command's exit code under DiffCommand.
	CompareExit int `json:"compare_exit,omitempty"`
	// CompareLog is the compare command's log file under DiffCommand.
	CompareLog string `json:"compare_log,omitempty"`
	// Loosened lists each loosened check the last check found, with the judge's ruling on it.
	Loosened []LoosenedCheck `json:"loosened,omitempty"`
}

// LoosenedCheck is one loosened check as the last check found it.
type LoosenedCheck struct {
	// Path is the repository-relative path of the file holding the check.
	Path string `json:"path"`
	// Test names the test holding the check.
	Test string `json:"test"`
	// Loosened says what the diff loosened.
	Loosened string `json:"loosened"`
	// Ruling is RulingCaused or RulingUncaused.
	Ruling Ruling `json:"ruling"`
	// Cause is the measured cause a Loosened-Check trailer names, and empty under RulingUncaused.
	Cause string `json:"cause,omitempty"`
	// Reason is why the judge ruled so.
	Reason string `json:"reason"`
}

// JudgedRecord is the judge's stored rulings, which Drift-Verify writes and the verdict renders.
type JudgedRecord struct {
	// Tuples are the rulings on single cells, each against the exact old and new value it judged.
	Tuples []JudgedTuple `json:"tuples,omitempty"`
	// Ranges are the judge's notes on open ranges; a later listing of the same range replaces an earlier one.
	Ranges []JudgedRange `json:"ranges,omitempty"`
	// Cases are the rulings on a failing compare under DiffCommand.
	Cases []JudgedCase `json:"cases,omitempty"`
	// Files are the rulings on the files of the task's range, each against the key of what it judged.
	Files []JudgedFile `json:"files,omitempty"`
}

// JudgedFile is the judge's ruling on one file, stored with the key of the diff and messages it judged.
type JudgedFile struct {
	Path string `json:"path"`
	// Key identifies the judged diff and commit messages, so a later check reuses the ruling only while they are unchanged.
	Key string `json:"key"`
	// RangeKey identifies the full diff of the range the ruling was given over.
	// A ruling that holds an uncaused check or names a carrying file is reused only while it is unchanged,
	// so a later change to any file the range adds, modifies or deletes has the file judged again.
	RangeKey string           `json:"range_key,omitempty"`
	Ruling   Ruling           `json:"ruling"`
	Reason   string           `json:"reason"`
	Checks   []LoosenedRuling `json:"checks,omitempty"`
	// CarriedBy are the paths of the other files whose tests held an assertion this file's diff removes.
	CarriedBy []string `json:"carried_by,omitempty"`
	// Strand is the judge's strand name.
	Strand string `json:"strand"`
	// At is the RFC 3339 time of the ruling.
	At string `json:"at"`
}

// JudgedTuple is the judge's ruling on one cell, stored with the exact values it judged.
type JudgedTuple struct {
	Case     string   `json:"case"`
	Identity Identity `json:"identity"`
	Kind     CellKind `json:"kind"`
	Old      string   `json:"old"`
	New      string   `json:"new"`
	Ruling   Ruling   `json:"ruling"`
	Reason   string   `json:"reason"`
	// Strand is the judge's strand name.
	Strand string `json:"strand"`
	// At is the RFC 3339 time of the ruling.
	At string `json:"at"`
}

// JudgedRange is the judge's note on an open range, stored with the covering entry's why.
// Storing the why lets the verdict render both without reading the expectation.
type JudgedRange struct {
	Case string `json:"case"`
	// Range is the range as the expectation spells it.
	Range string `json:"range"`
	// Why is the covering entry's why.
	Why string `json:"why"`
	// Checked is the judge's sentence on what it looked at under the range.
	Checked string `json:"checked"`
	Strand  string `json:"strand"`
	At      string `json:"at"`
}

// JudgedCase is the judge's ruling on one case of a failing compare at one code head.
type JudgedCase struct {
	// CodeHead is the code head the compare ran at.
	CodeHead string `json:"code_head"`
	Case     string `json:"case"`
	Ruling   Ruling `json:"ruling"`
	Reason   string `json:"reason"`
	Strand   string `json:"strand"`
	At       string `json:"at"`
}

// CaptureRecord is the state of the latest main capture.
type CaptureRecord struct {
	// State is CaptureRunning, CapturePassed or CaptureFailed.
	State string `json:"state"`
	// Pid is the capture process, so a spawner tells its own child's record from an older one.
	Pid int `json:"pid"`
	// Head is the commit the capture ran on.
	Head string `json:"head"`
	// SlotAcquiredAt is the RFC 3339 time the capture got its gate slot.
	SlotAcquiredAt string `json:"slot_acquired_at"`
	// CommandStartedAt is the RFC 3339 time the capture command started.
	CommandStartedAt string `json:"command_started_at"`
	// EndedAt is the RFC 3339 time the capture ended.
	EndedAt string `json:"ended_at"`
	// ExitCode is the capture command's exit code.
	ExitCode int `json:"exit_code"`
	// Reason is why a capture failed.
	Reason string `json:"reason"`
	// WroteNoFile is true for a failed capture whose command exited 0 and wrote no file under the baseline directory.
	WroteNoFile bool `json:"wrote_no_file"`
	// Log is the capture command's log file.
	Log string `json:"log"`
}

// recordLock returns the lock file of a record named name, in the ephemeral drift directory, which it creates.
func recordLock(p Paths, name string) (string, error) {
	dir := filepath.Dir(p.Capture)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("drift: create %s: %w", dir, err)
	}
	return filepath.Join(dir, name+".lock"), nil
}

// ReadScope reads the scope record, answering found false when none was written.
func ReadScope(p Paths) (ScopeRecord, bool, error) {
	lock, err := recordLock(p, "scope.json")
	if err != nil {
		return ScopeRecord{}, false, err
	}
	return state.ReadJSON[ScopeRecord](p.Scope, lock)
}

// UpdateScope applies mutate to the scope record under the record's lock and writes the result.
// mutate receives the current record and whether one exists; its error stops the update and writes nothing.
func UpdateScope(p Paths, mutate func(cur ScopeRecord, found bool) (ScopeRecord, error)) error {
	lock, err := recordLock(p, "scope.json")
	if err != nil {
		return err
	}
	return state.UpdateJSON(p.Scope, lock, mutate)
}

// ReadCapture reads the capture record, answering found false when none was written.
func ReadCapture(p Paths) (CaptureRecord, bool, error) {
	lock, err := recordLock(p, "capture.json")
	if err != nil {
		return CaptureRecord{}, false, err
	}
	return state.ReadJSON[CaptureRecord](p.Capture, lock)
}

// WriteCapture replaces the capture record.
func WriteCapture(p Paths, rec CaptureRecord) error {
	lock, err := recordLock(p, "capture.json")
	if err != nil {
		return err
	}
	return state.WriteJSON(p.Capture, lock, rec)
}
