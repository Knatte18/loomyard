// replacecheck.go implements the checks a whole-record replacement runs before it writes.
// A replacement file may drop added entries and appended PATTERN bullets,
// but it must not touch what Go wrote.

package discussionparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

const (
	checkCarryOverChanged       = "carry-over-changed"
	checkAddedDecisionRewritten = "added-decision-rewritten"
	checkRulingChanged          = "ruling-changed"
)

// CheckCarryOversKept returns one Finding per carry-over block of the `## Open risks` section.
// It reports each block that next drops, changes or adds.
// A block is its lines from the opening marker through the closing marker, compared byte for byte.
// A record with no `## Open risks` heading holds no blocks.
// Findings come sorted by segment.
// Each Detail names the segment and says that only Go writes carry-over blocks.
// A malformed marker set in current or next yields one Finding per such record, carrying the scan error.
func CheckCarryOversKept(current, next []byte) []Finding {
	return carryOverFindings(current, next, true)
}

// CheckRulingsKept returns one Finding per ruling block of prior's `## Rulings` section that next drops or changes.
// A block is its lines from the opening marker through the closing marker, compared byte for byte.
// A block that next adds is no finding.
// Findings come in prior's block order,
// and each Detail names the ruling's ID.
func CheckRulingsKept(prior, next []byte) []Finding {
	changes, findings := rulingMarkers.changes(prior, next)
	for _, change := range changes {
		if change.what == "added" {
			continue
		}
		findings = append(findings, Finding{
			Check:  checkRulingChanged,
			Detail: fmt.Sprintf("the file %s the ruling %q; no writer edits or removes a ruling", change.what, change.id),
		})
	}
	return findings
}

// CheckCarryOversNotLost returns one Finding per carry-over block of the `## Open risks` section.
// It reports each block that next drops or changes.
// A block that next adds is no finding.
// A block is its lines from the opening marker through the closing marker, compared byte for byte.
// A record with no `## Open risks` heading holds no blocks.
// Findings come sorted by segment.
// Each Detail names the segment and says that only Go writes carry-over blocks.
// A malformed marker set in current or next yields one Finding per such record, carrying the scan error.
func CheckCarryOversNotLost(current, next []byte) []Finding {
	return carryOverFindings(current, next, false)
}

// carryOverFindings compares the carry-over blocks of current and next.
// It reports a block that next adds only when includeAdded is set.
// Findings come sorted by segment.
func carryOverFindings(current, next []byte, includeAdded bool) []Finding {
	changes, findings := carryOverMarkers.changes(current, next)
	slices.SortFunc(changes, func(a, b blockChange) int { return strings.Compare(a.id, b.id) })
	for _, change := range changes {
		if change.what == "added" && !includeAdded {
			continue
		}
		findings = append(findings, Finding{
			Check:  checkCarryOverChanged,
			Detail: fmt.Sprintf("the file %s the carry-over block for segment %q; only Go writes carry-over blocks", change.what, change.id),
		})
	}
	return findings
}

// CheckAddedEntriesSubset returns one Finding per `### Added after Discussion` entry of next's `## Decisions` section.
// It reports each entry that no unmatched entry of current equals.
// Each entry of current matches at most one entry of next, so an entry the file repeats is a finding.
// Entries are compared as heading and body, with trailing whitespace trimmed.
// Findings come in record order.
// Each Detail names the entry's heading line and says the file may drop an added entry but never insert or rewrite one.
// A fenced heading starts no entry.
func CheckAddedEntriesSubset(current, next []byte) []Finding {
	currentLines := strings.Split(string(current), "\n")
	currentSpans := addedDecisionSpans(currentLines, codefence.Lines(currentLines))
	held := make(map[string]int, len(currentSpans))
	for _, span := range currentSpans {
		held[addedDecisionSpanText(currentLines, span)]++
	}

	nextLines := strings.Split(string(next), "\n")
	var findings []Finding
	for _, span := range addedDecisionSpans(nextLines, codefence.Lines(nextLines)) {
		text := addedDecisionSpanText(nextLines, span)
		if held[text] > 0 {
			held[text]--
			continue
		}
		heading := strings.TrimRight(nextLines[span.first], " \t\r")
		findings = append(findings, Finding{
			Check:  checkAddedDecisionRewritten,
			Detail: fmt.Sprintf("the added entry %q is not an entry of the current record; the file may drop an added entry but never insert or rewrite one", heading),
		})
	}
	return findings
}
