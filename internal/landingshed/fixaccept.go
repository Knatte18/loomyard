// fixaccept.go implements AcceptFixReview, which records the operator's acceptance of a merge fixer change.
// Finalize's fix review did not approve that change within its rounds.

package landingshed

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/landingcore"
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
// The acceptance is bound to the task HEAD that taskHead returns.
// On resume, Finalize lands the change at that HEAD as it stands and sends any later change to the fix review.
// An entry not halted at its fix review round cap returns ErrNoFixReviewHalt and writes nothing.
// A description that already holds the section is not appended to again.
// An entry already accepted writes nothing, so a retry after a failed write is safe.
func AcceptFixReview(recordsDir string, entry int, descriptionPath string, taskHead func() (string, error)) error {
	path := FixerAttemptsPath(recordsDir, finalizeName)
	rec, err := ReadFixerAttempts(path, entry)
	if err != nil {
		return err
	}
	facts := landingcore.AcceptFacts{ReviewCapped: rec.Halt == fixerHaltReviewCapped, Accepted: rec.AcceptedHead != "", NotHalted: ErrNoFixReviewHalt.Error()}
	switch landingcore.FixReviewAcceptance(facts).Step {
	case landingcore.AcceptRefused:
		return ErrNoFixReviewHalt
	case landingcore.AcceptNothing:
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
	facts.DescriptionRead = true
	facts.SectionPresent = strings.Contains(string(description), "\n"+fixAcceptHeading+"\n")
	if landingcore.FixReviewAcceptance(facts).Step == landingcore.AcceptAppend {
		appended := strings.TrimRight(string(description), "\n") + "\n\n" + fixAcceptSection(rec)
		if err := writeBytesAtomic(descriptionPath, "change description", []byte(appended)); err != nil {
			return err
		}
	}
	rec.AcceptedHead = head
	return WriteFixerAttempts(path, rec)
}

// fixAcceptSection renders the section that names the accepted fixer change and lists the findings left open on it.
func fixAcceptSection(rec FixerAttempts) string {
	var b strings.Builder
	b.WriteString(fixAcceptHeading + "\n\n")
	fmt.Fprintf(&b, "Finalize's fix review did not approve the merge fixer's change since %s within its rounds, and the operator accepted the change as it stands with these findings open:\n\n", rec.Baseline)
	for _, finding := range rec.Findings {
		b.WriteString("- " + finding + "\n")
	}
	return b.String()
}
