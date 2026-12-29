// report.go is the one reader of a conflict-resolution report.
// It reads the conflicts the session handed back, and its choice for each conflicted path git left no marker in.

package mergeresolve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// openConflictHeading opens the report section in which a session names the conflicts it hands back.
const openConflictHeading = "## Open conflict"

// The choices a report can state for a conflicted path that holds no marker.
const (
	choiceKept    = "kept"
	choiceEdited  = "edited"
	choiceDeleted = "deleted"
)

// readReport returns the text of the report at path, which is empty for an absent report.
func readReport(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read conflict report: %w", err)
	}
	return string(data), nil
}

// openConflict returns, as one line, the text of report's open-conflict section.
// The section runs from its heading to the end of the report, subheadings included.
// It also reports whether report has that section.
func openConflict(report string) (text string, found bool) {
	var words []string
	for _, line := range strings.Split(report, "\n") {
		if found {
			words = append(words, strings.Fields(line)...)
			continue
		}
		found = strings.TrimRight(line, " \t\r") == openConflictHeading
	}
	return strings.Join(words, " "), found
}

// unsettledPaths returns those of paths, each relative to worktreeRoot, that report states no fitting choice for.
// A choice is a line of its own, optionally a list item:
// the path, in backticks or bare, then a colon, a space and one of the choice words.
// The choice word either ends the line or is followed by a dash.
// A deleted choice does not fit a path that exists, and an edited one does not fit a path that is absent.
func unsettledPaths(report, worktreeRoot string, paths []string) ([]string, error) {
	var unsettled []string
	lines := strings.Split(report, "\n")
	for _, path := range paths {
		var choice string
		for _, line := range lines {
			if choice = statedChoice(line, path); choice != "" {
				break
			}
		}
		if choice == "" {
			unsettled = append(unsettled, path)
			continue
		}
		fits, err := choiceFits(choice, filepath.Join(worktreeRoot, path))
		if err != nil {
			return nil, err
		}
		if !fits {
			unsettled = append(unsettled, path)
		}
	}
	return unsettled, nil
}

// statedChoice returns the choice word line states for path, or an empty string when it states none.
func statedChoice(line, path string) string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "- ")
	rest, found := strings.CutPrefix(line, "`"+path+"`: ")
	if !found {
		rest, found = strings.CutPrefix(line, path+": ")
	}
	words := strings.Fields(rest)
	if !found || len(words) == 0 {
		return ""
	}
	if len(words) > 1 && !slices.Contains([]string{"—", "–", "-"}, words[1]) {
		return ""
	}
	switch word := strings.Trim(words[0], "`.,;:"); word {
	case choiceKept, choiceEdited, choiceDeleted:
		return word
	}
	return ""
}

// choiceFits reports whether what stands at file allows choice.
// A kept path may be absent, as the source path of a file both sides renamed is from the start.
func choiceFits(choice, file string) (bool, error) {
	if choice == choiceKept {
		return true, nil
	}
	_, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return choice == choiceDeleted, nil
	}
	if err != nil {
		return false, fmt.Errorf("check the stated choice against %s: %w", file, err)
	}
	return choice == choiceEdited, nil
}
