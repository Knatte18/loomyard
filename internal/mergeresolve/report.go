// report.go reads a conflict-resolution report for the conflicts its session handed back.
// It is the one reader of that report.

package mergeresolve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// openConflictHeading opens the report section in which a session names the conflicts it hands back.
const openConflictHeading = "## Open conflict"

// readOpenConflict returns, as one line, the text of the open-conflict section of the report at path.
// The section runs from its heading to the end of the report, subheadings included.
// It also reports whether the report has that section.
// An absent report has none.
func readOpenConflict(path string) (text string, found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read conflict report: %w", err)
	}
	var words []string
	for _, line := range strings.Split(string(data), "\n") {
		if found {
			words = append(words, strings.Fields(line)...)
			continue
		}
		found = strings.TrimRight(line, " \t\r") == openConflictHeading
	}
	return strings.Join(words, " "), found, nil
}
