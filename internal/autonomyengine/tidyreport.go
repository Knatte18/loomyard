// tidyreport.go tells a board-tidy report that asks something of the orch or the operator from one that asks nothing.

package autonomyengine

import (
	"os"
	"slices"
	"strings"
)

// leftHeading opens the section of a board-tidy report that lists what it leaves for the orch or the operator to decide.
const leftHeading = "## Left to decide"

// TidyReportAsksNothing reports whether the report at path lists no note to remove and leaves nothing to decide.
// A report that does not read, or lacks either section, counts as one that asks.
func TidyReportAsksNothing(path string) bool {
	removals, err := readRemovals(path)
	return err == nil && len(removals) == 0 && leavesNothing(path, 0)
}

// leavesNothing reports whether the report at path says in so many words that nothing in it is left to decide.
// The count listed is how many removals were read from it.
// Its section on what is left holds the one item none, and its removal section that item or listed lines.
// Any other shape, and a report that does not read, leaves something.
func leavesNothing(path string, listed int) bool {
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	none := []string{"- " + noneWord}
	removals := sectionLines(string(content), removalsHeading)
	return slices.Equal(sectionLines(string(content), leftHeading), none) &&
		(slices.Equal(removals, none) || len(removals) == listed)
}

// sectionLines returns the trimmed non-blank lines of the section of content that heading opens.
// Only a heading of level one or two ends a section.
func sectionLines(content, heading string) []string {
	var lines []string
	inSection := false
	for line := range strings.Lines(content) {
		text := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(text, "# ") || strings.HasPrefix(text, "## "):
			inSection = text == heading
		case inSection && text != "":
			lines = append(lines, text)
		}
	}
	return lines
}
