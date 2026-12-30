// attemptrecords.go declares the records every judge of a stop leaves on disk:
// the attempt with its prompt, verdict, envelope and marks, and the in-flight marker.
// Every function takes the directory or path it works on.

package sheddriver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentdirs"
)

// ResumeVerdict is the verdict word of a judge that sends the run on.
const ResumeVerdict = "resume"

// The names of an attempt directory's files that a reader of a git tree looks up.
const (
	AttemptFileName        = "attempt.json"
	AttemptVerdictFileName = "verdict.yaml"
	AttemptAppliedMark     = "applied"
)

const (
	attemptPromptFileName   = "prompt.md"
	attemptEnvelopeFileName = "envelope.json"
)

// Attempt is attempt.json: the record of one judge's attempt at a stop, written before its agent spawns,
// so the attempt counts against the spawn budget whatever happens next.
type Attempt struct {
	Number       int       `json:"number"`
	StopKey      StopKey   `json:"stop_key"`
	PauseBefore  string    `json:"pause_before"`
	PauseAfter   string    `json:"pause_after"`
	SpawnedAt    time.Time `json:"spawned_at"`
	Deadline     time.Time `json:"deadline"`
	StrandGUID   string    `json:"strand_guid"`
	EnvelopePath string    `json:"envelope_path"`
	ReportPath   string    `json:"report_path"`
	// CaseBriefPath is the case brief the judge was given; empty when there was none.
	CaseBriefPath string `json:"case_brief_path,omitempty"`
	// Snapshot is the task's code worktree as the judge found it;
	// when the worktree was not read it is nil or an empty snapshot.
	Snapshot *WorktreeSnapshot `json:"snapshot,omitempty"`
	// Changes maps every uncommitted path of the task's code worktree at spawn to the SHA-256 of its content.
	// Untracked files are included, paths are relative to the worktree, and a file that is gone maps to "deleted".
	// It is for comparison with the worktree the judge left, since the snapshot's dirty map never lists a new file.
	Changes map[string]string `json:"changes,omitempty"`

	// Dir is the attempt's directory, filled by the readers and never serialized.
	Dir string `json:"-"`
}

// WriteAttempt creates the attempt directory dir and writes a as its attempt.json.
func WriteAttempt(dir string, a Attempt) error {
	return writeRecordJSON(filepath.Join(dir, AttemptFileName), a)
}

// ReadAttempt reads the attempt.json in dir, and sets the result's Dir to dir.
func ReadAttempt(dir string) (Attempt, error) {
	a, found, err := findAttempt(dir)
	if err != nil {
		return Attempt{}, err
	}
	if !found {
		return Attempt{}, fmt.Errorf("sheddriver: attempt directory %q has no %s", dir, AttemptFileName)
	}
	return a, nil
}

// findAttempt reads the attempt.json in dir, and sets the result's Dir to dir;
// an absent file returns found false.
func findAttempt(dir string) (a Attempt, found bool, err error) {
	a, found, err = readRecordJSON[Attempt](filepath.Join(dir, AttemptFileName))
	if err != nil || !found {
		return Attempt{}, false, err
	}
	a.Dir = dir
	return a, true, nil
}

// ListAttempts returns the attempts recorded in the subdirectories of root, sorted by Number.
// An absent root lists none.
// A subdirectory without attempt.json holds an attempt that never began, and is skipped.
// The count of attempts is what the run has used of the judge's spawn budget.
func ListAttempts(root string) ([]Attempt, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sheddriver: read attempts directory: %w", err)
	}
	var attempts []Attempt
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		attempt, found, err := findAttempt(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		if found {
			attempts = append(attempts, attempt)
		}
	}
	slices.SortFunc(attempts, func(a, b Attempt) int { return a.Number - b.Number })
	return attempts, nil
}

// newestAttempt returns the newest attempt directory recorded for key under root, empty when there is none.
func newestAttempt(root string, key StopKey) (string, error) {
	attempts, err := ListAttempts(root)
	if err != nil {
		return "", err
	}
	for i := len(attempts) - 1; i >= 0; i-- {
		if attempts[i].StopKey == key {
			return attempts[i].Dir, nil
		}
	}
	return "", nil
}

// NewestAttempts returns the newest attempt directory recorded for key under each of tacklerRoot and arbiterRoot.
// Either is empty when there is none;
// tacklerApplied reports whether the tackler attempt carries the applied mark.
func NewestAttempts(tacklerRoot, arbiterRoot string, key StopKey) (tackler, arbiter string, tacklerApplied bool, err error) {
	if tackler, err = newestAttempt(tacklerRoot, key); err != nil {
		return "", "", false, err
	}
	if arbiter, err = newestAttempt(arbiterRoot, key); err != nil {
		return "", "", false, err
	}
	if tackler != "" {
		if tacklerApplied, err = AttemptApplied(tackler); err != nil {
			return "", "", false, err
		}
	}
	return tackler, arbiter, tacklerApplied, nil
}

// AttemptPromptPath names the prompt.md of the attempt directory dir.
func AttemptPromptPath(dir string) string { return filepath.Join(dir, attemptPromptFileName) }

// AttemptVerdictPath names the verdict.yaml of the attempt directory dir, in the judge's own folder there.
func AttemptVerdictPath(dir string) string {
	return filepath.Join(agentdirs.Verdict(dir), AttemptVerdictFileName)
}

// AttemptEnvelopePath names the envelope.json of the attempt directory dir.
func AttemptEnvelopePath(dir string) string { return filepath.Join(dir, attemptEnvelopeFileName) }

// AttemptAppliedPath names the applied mark of the attempt directory dir.
func AttemptAppliedPath(dir string) string { return filepath.Join(dir, AttemptAppliedMark) }

// WriteAttemptEnvelope writes envelope, the validated result of an attempt, as the envelope.json of dir.
func WriteAttemptEnvelope[E any](dir string, envelope E) error {
	return writeRecordJSON(AttemptEnvelopePath(dir), envelope)
}

// ReadAttemptEnvelope reads the envelope.json of dir as an E;
// an absent file returns found false.
func ReadAttemptEnvelope[E any](dir string) (envelope E, found bool, err error) {
	return readRecordJSON[E](AttemptEnvelopePath(dir))
}

// MarkAttempt writes the mark file named mark in the attempt directory dir.
func MarkAttempt(dir, mark string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("sheddriver: create attempt directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, mark), nil, 0o644); err != nil {
		return fmt.Errorf("sheddriver: write %s mark: %w", mark, err)
	}
	return nil
}

// AttemptMarked reports whether the attempt directory dir carries the mark file named mark.
func AttemptMarked(dir, mark string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, mark))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sheddriver: stat %s mark: %w", mark, err)
	}
	return true, nil
}

// MarkAttemptApplied writes the applied mark in the attempt directory dir, recording that a re-launch consumed it.
func MarkAttemptApplied(dir string) error { return MarkAttempt(dir, AttemptAppliedMark) }

// AttemptApplied reports whether the attempt directory dir carries the applied mark.
func AttemptApplied(dir string) (bool, error) { return AttemptMarked(dir, AttemptAppliedMark) }

// AttemptMarker is a judge's ephemeral in-flight marker: it exists while an agent of the role may be live.
type AttemptMarker struct {
	Attempt    int       `json:"attempt"`
	StrandGUID string    `json:"strand_guid"`
	Deadline   time.Time `json:"deadline"`
}

// WriteAttemptMarker writes m at path, creating its directory.
func WriteAttemptMarker(path string, m AttemptMarker) error {
	return writeRecordJSON(path, m)
}

// ReadAttemptMarker reads the marker at path;
// an absent file returns found false.
func ReadAttemptMarker(path string) (AttemptMarker, bool, error) {
	return readRecordJSON[AttemptMarker](path)
}

// RemoveAttemptMarker removes the marker at path;
// an absent one is not an error.
func RemoveAttemptMarker(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("sheddriver: remove in-flight marker: %w", err)
	}
	return nil
}
