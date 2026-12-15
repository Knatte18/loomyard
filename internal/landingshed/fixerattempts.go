// fixerattempts.go implements FixerAttempts, the record of the fixer turns one landing row entry spent.
// The record lives in the run's records directory, which each transition commits, so a resume never grants a fresh cap.

package landingshed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
)

// FixerAttempts records the fixer turns one row entry has spent.
// An entry has no attempts left when Spent reaches its row's cap, whatever Halt notes.
type FixerAttempts struct {
	// Entry is the row entry the record belongs to.
	Entry int `json:"entry"`
	// Spent is the number of fixer turns spent.
	Spent int `json:"spent"`
	// Baseline is the HEAD a cap measures a fixer change from.
	Baseline string `json:"baseline"`
	// FixerHead is the HEAD the entry's last fixer turn ended at; empty before any turn ended.
	// The fixer's own commits run from Baseline to it, whatever lands on the task branch after the turn.
	FixerHead string `json:"fixer_head,omitempty"`
	// Halt notes the halt that last stopped the entry: "spent", "review-capped" or empty.
	Halt string `json:"halt"`
	// Reviewed is the HEAD a fix review approved the entry's over-cap change at; empty when none did.
	Reviewed string `json:"reviewed,omitempty"`
	// ReviewRounds is the number of fix reviews the entry ran over its over-cap change.
	ReviewRounds int `json:"review_rounds,omitempty"`
	// FixReview is the report of a fix review whose findings the fixer has yet to fix; empty when none is pending.
	FixReview string `json:"fix_review,omitempty"`
	// Findings are the findings the last fix review left open when the entry halted at its review round cap.
	Findings []string `json:"findings,omitempty"`
	// AcceptedHead is the HEAD at which the operator accepted the entry's change with Findings open; empty when none was.
	// A change at any other HEAD is not covered by the acceptance.
	AcceptedHead string `json:"accepted_head,omitempty"`
	// Judged is the HEAD at which the entry's fixer change was last let through within the caps, approved or accepted.
	// It is empty when none was.
	// A later merge of the parent onto it moves Baseline past the parent's commits.
	Judged string `json:"judged,omitempty"`
	// JudgedSpent is the Spent count when Judged was last set.
	// A Spent above it means a fixer turn was charged after that change was let through.
	JudgedSpent int `json:"judged_spent,omitempty"`
}

// The values of FixerAttempts.Halt, which notes the halt that last stopped an entry:
// spent means the entry has no attempts left;
// review-capped marks an over-cap change whose fix reviews ran out of rounds without approving it.
const (
	fixerHaltSpent        = "spent"
	fixerHaltReviewCapped = "review-capped"
)

// FixerAttemptsPath is the attempt record's path for row under recordsDir: one file per row.
func FixerAttemptsPath(recordsDir, row string) string {
	return filepath.Join(recordsDir, row+"-fixer-attempts.json")
}

// readRowAttempts reads the attempt record at path for entry, the row's current entry.
// A record that does not decode comes back as a halting reason naming the file and how to remove it.
func readRowAttempts(row, path string, entry int) (FixerAttempts, string, error) {
	rec, err := ReadFixerAttempts(path, entry)
	if err != nil {
		logger.Warn("landingshed: fixer attempt record unreadable", "producer", row, "cause", err)
		return FixerAttempts{}, fmt.Sprintf("%sthe fixer attempt record of %s does not decode: %s; way forward: remove %s, which grants the entry a fresh cap, then `lym loom resume`", LandingStopPrefix, row, path, path), nil
	}
	return rec, "", nil
}

// ReadFixerAttempts reads the record at path and returns it when it names entry.
// A record naming another entry and an absent file both return a zero record for entry, which has spent no attempt.
// An undecodable file is an error naming it, and an unknown key is tolerated.
func ReadFixerAttempts(path string, entry int) (FixerAttempts, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return FixerAttempts{Entry: entry}, nil
	}
	if err != nil {
		return FixerAttempts{}, fmt.Errorf("landingshed: read fixer attempts %s: %w", path, err)
	}
	var rec FixerAttempts
	if err := json.Unmarshal(data, &rec); err != nil {
		return FixerAttempts{}, fmt.Errorf("landingshed: decode fixer attempts %s: %w", path, err)
	}
	if rec.Entry != entry {
		return FixerAttempts{Entry: entry}, nil
	}
	return rec, nil
}

// WriteFixerAttempts writes rec to path atomically, creating the parent directory.
func WriteFixerAttempts(path string, rec FixerAttempts) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("landingshed: encode fixer attempts: %w", err)
	}
	return writeBytesAtomic(path, "fixer-attempts", data)
}

// RemoveFixerAttempts removes the record at path; an absent file is no error.
func RemoveFixerAttempts(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("landingshed: remove fixer attempts %s: %w", path, err)
	}
	return nil
}
