// fixaccept.go implements AcceptFixReview, which records the operator's acceptance of a merge fixer change.
// Finalize's fix review did not approve that change within its rounds.

package landingshed

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
)

// ErrNoFixReviewHalt reports a Finalize entry that is not halted at its fix review round cap.
// Such an entry has no fixer change to accept.
var ErrNoFixReviewHalt = errors.New("the Finalize entry is not halted at its fix review round cap")

// fixAcceptHeading opens the change description section that lists the findings left open on an accepted fixer change.
const fixAcceptHeading = "## Unresolved fix review findings"

// AcceptFixReview records the operator's acceptance of the fixer change the Finalize entry halted on.
// It stores the acceptance in the entry's attempt record under recordsDir.
// It appends the findings the last fix review left open to the change description at descriptionPath,
// so the run lands with them on record.
// The acceptance is bound to the task HEAD that taskHead returns:
// it lets the change at that HEAD land as it stands, also once the parent is merged onto it,
// and any later change still goes to the fix review.
// An entry not halted at its fix review round cap returns ErrNoFixReviewHalt and writes nothing.
// A description that already holds the section is not appended to again.
// An entry already accepted writes nothing, so a retry after a failed write is safe.
func AcceptFixReview(recordsDir string, entry int, descriptionPath string, taskHead func() (string, error)) error {
	path := FixerAttemptsPath(recordsDir, finalizeName)
	rec, err := ReadFixerAttempts(path, entry)
	if err != nil {
		return err
	}
	if rec.Halt != fixerHaltReviewCapped {
		return ErrNoFixReviewHalt
	}
	if rec.AcceptedHead != "" {
		return nil
	}
	head, err := taskHead()
	if err != nil {
		return fmt.Errorf("landingshed: read the task head: %w", err)
	}
	description, err := os.ReadFile(descriptionPath)
	if err != nil {
		return fmt.Errorf("landingshed: read the change description %s: %w", descriptionPath, err)
	}
	if !strings.Contains(string(description), "\n"+fixAcceptHeading+"\n") {
		appended := strings.TrimRight(string(description), "\n") + "\n\n" + fixAcceptSection(rec)
		if err := fsx.AtomicWriteBytes(descriptionPath, []byte(appended)); err != nil {
			return fmt.Errorf("landingshed: write the change description %s: %w", descriptionPath, err)
		}
	}
	rec.AcceptedHead = head
	return WriteFixerAttempts(path, rec)
}

// fixAcceptSection renders the section that names the accepted fixer change and lists the findings left open on it.
func fixAcceptSection(rec FixerAttempts) string {
	var b strings.Builder
	b.WriteString(fixAcceptHeading + "\n\n")
	change := "since " + rec.Baseline
	if carried := rec.carriedApart(); len(carried) > 0 {
		change += " and in " + rangeList(carried)
	}
	fmt.Fprintf(&b, "Finalize's fix review did not approve the merge fixer's change %s within its rounds, and the operator accepted the change as it stands with these findings open:\n\n", change)
	for _, finding := range rec.Findings {
		b.WriteString("- " + finding + "\n")
	}
	return b.String()
}
