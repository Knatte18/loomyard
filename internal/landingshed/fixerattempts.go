// fixerattempts.go implements FixerAttempts, the record of the fixer turns one landing row entry spent.
// The record lives in the run's committed records directory, so a resume never grants a fresh cap.

package landingshed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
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
	// A later merge of the parent onto it moves it, with Baseline, to the merge commit, and sets Judged to that commit.
	// A change at any other HEAD is not covered by the acceptance.
	AcceptedHead string `json:"accepted_head,omitempty"`
	// Judged is the HEAD at which the entry's fixer change was last let through within the caps, approved or accepted.
	// It is empty when none was.
	// A later merge of the parent onto it moves it, with Baseline, to the merge commit.
	// A merge onto AcceptedHead sets it to the merge commit too.
	Judged string `json:"judged,omitempty"`
	// JudgedSpent is the Spent count when Judged was last set.
	// A Spent above it means a fixer turn was charged after that change was let through.
	JudgedSpent int `json:"judged_spent,omitempty"`
	// Carried are the ranges of the fixer changes not let through yet.
	// Each is kept so it is still measured once a merge of the parent has moved Baseline.
	// A range that starts at Baseline is part of the change from Baseline to HEAD.
	Carried []CommitRange `json:"carried,omitempty"`
	// MergeFrom is the HEAD up to which the entry last carried a fixer change not let through, empty when none.
	// A merge of the parent onto it moves Baseline past the parent's commits.
	MergeFrom string `json:"merge_from,omitempty"`
}

// CommitRange names the commits after From up to To.
type CommitRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// carryUpTo keeps the fixer change from Baseline to head, not let through yet, for a merge of the parent onto head.
// A later call with the same Baseline replaces that change's range.
// A head equal to Baseline leaves no such range.
func (r *FixerAttempts) carryUpTo(head string) {
	r.MergeFrom = head
	last := len(r.Carried) - 1
	switch {
	case head == r.Baseline:
		if last >= 0 && r.Carried[last].From == r.Baseline {
			r.Carried = r.Carried[:last]
		}
	case last >= 0 && r.Carried[last].From == r.Baseline:
		r.Carried[last].To = head
	default:
		r.Carried = append(r.Carried, CommitRange{From: r.Baseline, To: head})
	}
}

// carriedApart returns the carried ranges that a change measured from Baseline does not already hold.
func (r FixerAttempts) carriedApart() []CommitRange {
	var apart []CommitRange
	for _, carried := range r.Carried {
		if carried.From != r.Baseline {
			apart = append(apart, carried)
		}
	}
	return apart
}

// rangeList renders ranges as `from..to` items separated by commas.
func rangeList(ranges []CommitRange) string {
	items := make([]string, len(ranges))
	for i, r := range ranges {
		items[i] = r.From + ".." + r.To
	}
	return strings.Join(items, ", ")
}

// changeRanges returns the ranges that hold the fixer change at head:
// the carried ones apart from Baseline, then Baseline to head when they differ.
func (r FixerAttempts) changeRanges(head string) []CommitRange {
	ranges := r.carriedApart()
	if r.Baseline != head {
		ranges = append(ranges, CommitRange{From: r.Baseline, To: head})
	}
	return ranges
}

// The values of FixerAttempts.Halt, which notes the halt that last stopped an entry:
// spent means the entry has no attempts left;
// review-capped marks an over-cap change whose fix reviews ran out of rounds without approving it.
const (
	fixerHaltSpent        = "spent"
	fixerHaltReviewCapped = "review-capped"
)

// FixerAttemptsPath returns the attempt record's path for row under recordsDir: one file per row.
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
// An unknown key is tolerated.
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
	if err := fsx.AtomicWriteBytes(path, data); err != nil {
		return fmt.Errorf("landingshed: write fixer attempts: %w", err)
	}
	return nil
}

// RemoveFixerAttempts removes the record at path; an absent file is no error.
func RemoveFixerAttempts(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("landingshed: remove fixer attempts %s: %w", path, err)
	}
	return nil
}
