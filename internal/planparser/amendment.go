// amendment.go implements AppendAmendment, the append to the plan's amendment log, and names the lens review files.
// The log lives beside the plan because the plan directory is the thing that changed.
// This package stays the sole writer of that tree because it owns the file.

package planparser

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lensreport"
)

// AmendmentsFileName is the fixed filename of a plan's append-only amendment log, inside the plan directory.
// This package is the sole declarer of that name.
const AmendmentsFileName = "amendments.md"

// LensReviewFileName is the fixed filename of the plan-directory file that holds the plan's lens review.
// It is tracked with the plan's generation and never parsed or validated.
const LensReviewFileName = "lens-review.md"

// IsLensReportFileName reports whether name is the file name of a lens report saved beside the plan's lens review.
// Like the lens review, a lens report is tracked with the plan's generation and never parsed or validated.
func IsLensReportFileName(name string) bool {
	return lensreport.IsReportName(LensReviewFileName, name)
}

// amendmentsFileHeading is the fixed heading a new amendments file starts with.
const amendmentsFileHeading = "# Amendments\n"

// Amendment is one append-only amendment log entry:
// a resolved glyph substitution recorded beside the plan it amends, for a human reading the log.
type Amendment struct {
	// Timestamp is when the amendment was made.
	Timestamp string
	// Card is the "N-<slug>" card identity the amendment concerns.
	Card string
	// OldGlyph is the pre-amendment glyph or handle string.
	OldGlyph string
	// NewGlyph is the post-amendment glyph string.
	NewGlyph string
	// Tier names which check tier surfaced the amendment.
	Tier string
	// SHA is the commit SHA the amendment corresponds to.
	SHA string
}

// AppendAmendment appends one markdown list item carrying all of a's fields, in declared order,
// to the amendment log in planDir,
// creating the file with its heading when it does not yet exist.
// It never rewrites, sorts, or deduplicates any existing entry.
func AppendAmendment(planDir string, a Amendment) error {
	path := filepath.Join(planDir, AmendmentsFileName)

	existing, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("planparser: read amendments file %s: %w", path, err)
		}
		existing = []byte(amendmentsFileHeading)
	}

	entry := fmt.Sprintf(
		"- Timestamp: %s, Card: %s, OldGlyph: %s, NewGlyph: %s, Tier: %s, SHA: %s\n",
		a.Timestamp, a.Card, a.OldGlyph, a.NewGlyph, a.Tier, a.SHA,
	)

	newContent := append(existing, []byte(entry)...)
	if err := os.WriteFile(path, newContent, 0o644); err != nil {
		return fmt.Errorf("planparser: write amendments file %s: %w", path, err)
	}

	return nil
}
