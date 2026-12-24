// markers.go decides whether a conflicted path is resolved, from the content of its file alone:
// a path stays unresolved while a line of it starts with a git conflict marker.

package mergeresolve

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The conflict-marker prefixes that mark a line as still conflicted.
// The equals run alone has no trailing space: git's own separator line carries no trailing ref name to space-delimit.
const (
	conflictMarkerOurs   = "<<<<<<< "
	conflictMarkerMiddle = "======="
	conflictMarkerTheirs = ">>>>>>> "
)

// scanUnresolved returns those of paths, each relative to worktreeRoot, that remain unresolved:
// a path is unresolved when any line of its file starts with a conflict marker.
//
// A path whose file no longer exists counts as resolved by deletion,
// since the correct resolution of a delete/modify conflict can be that the file is gone.
// Staging such a path stages the removal.
//
// A resolved file whose legitimate content has a line starting with a conflict marker stays unresolved,
// and its merge ends stuck.
// That is the safe direction, since a concluded merge cannot be undone.
// Such a file is out of scope for automated resolution.
//
// The result is only a pre-check: an empty one does not guarantee that the merge can be concluded.
func scanUnresolved(worktreeRoot string, paths []string) (unresolved []string, err error) {
	for _, p := range paths {
		full := filepath.Join(worktreeRoot, p)

		f, openErr := os.Open(full)
		if openErr != nil {
			if errors.Is(openErr, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("mergeresolve: read %s for the conflict-marker scan: %w", full, openErr)
		}

		stillMarked, scanErr := fileHasLineStartMarker(f)
		closeErr := f.Close()
		if scanErr != nil {
			return nil, fmt.Errorf("mergeresolve: scan %s for conflict markers: %w", full, scanErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("mergeresolve: close %s after the conflict-marker scan: %w", full, closeErr)
		}

		if stillMarked {
			unresolved = append(unresolved, p)
		}
	}
	return unresolved, nil
}

// fileHasLineStartMarker reports whether any line read from f starts with a conflict-marker prefix.
func fileHasLineStartMarker(f *os.File) (bool, error) {
	scanner := bufio.NewScanner(f)
	// A line in a conflicted file can exceed the 64KiB default token size of bufio.Scanner, which would fail the scan,
	// so the limit stands well past any realistic single line.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, conflictMarkerOurs) ||
			strings.HasPrefix(line, conflictMarkerMiddle) ||
			strings.HasPrefix(line, conflictMarkerTheirs) {
			return true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	return false, nil
}
