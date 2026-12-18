// unruntests.go holds the stderr line on which a gate call names the changed tests it leaves unrun, and its reader.

package gateslot

import (
	"slices"
	"strings"
)

// UnrunTestsPrefix opens the stderr line on which a gate call names tests of one tier and package.
// They are tests the change adds or edits that the call does not run.
// A reader of the call's output finds those lines by it.
const UnrunTestsPrefix = "gate test: the change adds or edits "

// UnrunTestLines returns the lines of log that UnrunTestsPrefix opens, trimmed, each once, in log order.
func UnrunTestLines(log string) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, UnrunTestsPrefix) && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return lines
}
