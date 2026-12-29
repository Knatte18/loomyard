// markers.go finds the conflicted paths whose file holds a git conflict marker at the start of a line.
// Such a path is unresolved; the file alone cannot tell whether a path without a marker is resolved.

package mergeresolve

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The parts of the conflict markers that mark a line as still conflicted.
// A marker is a run of seven or more characters: git writes longer runs than seven in some conflicts.
// A shorter run, which a conflict-marker-size attribute asks for, is not taken for a marker.
// A space and a ref name follow the opening and closing runs, and nothing needs to follow the middle one.
const (
	conflictMarkerOurs   = '<'
	conflictMarkerMiddle = "======="
	conflictMarkerTheirs = '>'
	conflictMarkerLength = 7
)

// scanMarked returns those of paths, each relative to worktreeRoot, whose file holds a conflict marker:
// any line of it starts with one.
//
// A path that is absent or no regular file holds no marker, since git writes none into a symlink or a submodule.
//
// A resolved file whose legitimate content has a line starting with a conflict marker is returned too,
// and its merge ends stuck.
// That is the safe direction, since a concluded merge cannot be undone.
// Such a file is out of scope for automated resolution.
//
// An empty result does not mean that every path is resolved:
// git leaves no marker in a binary file both sides changed, nor in a file one side deleted and the other changed.
func scanMarked(worktreeRoot string, paths []string) (marked []string, err error) {
	return scanLineStarts(worktreeRoot, paths, startsWithConflictMarker)
}

// scanOpened returns those of paths, each relative to worktreeRoot, whose file opens a conflicted region:
// a line of it starts with the opening marker.
// A path that is absent or no regular file has none.
func scanOpened(worktreeRoot string, paths []string) (opened []string, err error) {
	return scanLineStarts(worktreeRoot, paths, func(line string) bool {
		return startsWithLabelledMarker(line, conflictMarkerOurs)
	})
}

// scanResolution returns those of conflicts that still hold a marker after a session.
// opened names the conflicts that held a conflicted region before the first session, and any marker counts in them.
// In the others only an opening marker counts.
func scanResolution(worktreeRoot string, conflicts, opened []string) (marked []string, err error) {
	inOpened, err := scanMarked(worktreeRoot, opened)
	if err != nil {
		return nil, err
	}
	inOthers, err := scanOpened(worktreeRoot, pathsWithout(conflicts, opened))
	if err != nil {
		return nil, err
	}
	return append(inOpened, inOthers...), nil
}

// scanLineStarts returns those of paths, each relative to worktreeRoot, whose regular file has a line matches accepts.
func scanLineStarts(worktreeRoot string, paths []string, matches func(line string) bool) (found []string, err error) {
	for _, p := range paths {
		full := filepath.Join(worktreeRoot, p)

		info, statErr := os.Lstat(full)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return nil, fmt.Errorf("mergeresolve: stat %s for the conflict-marker scan: %w", full, statErr)
		}
		if !info.Mode().IsRegular() {
			continue
		}

		f, openErr := os.Open(full)
		if openErr != nil {
			return nil, fmt.Errorf("mergeresolve: read %s for the conflict-marker scan: %w", full, openErr)
		}
		matched, scanErr := fileHasLine(f, matches)
		closeErr := f.Close()
		if scanErr != nil {
			return nil, fmt.Errorf("mergeresolve: scan %s for conflict markers: %w", full, scanErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("mergeresolve: close %s after the conflict-marker scan: %w", full, closeErr)
		}

		if matched {
			found = append(found, p)
		}
	}
	return found, nil
}

// fileHasLine reports whether matches accepts the start of any line read from f.
func fileHasLine(f *os.File, matches func(line string) bool) (bool, error) {
	reader := bufio.NewReader(f)
	atLineStart := true
	for {
		// ReadLine returns a line longer than the reader's buffer in several pieces, and only the first can hold a marker.
		piece, lineContinues, err := reader.ReadLine()
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if atLineStart && matches(string(piece)) {
			return true, nil
		}
		atLineStart = !lineContinues
	}
}

// startsWithConflictMarker reports whether line starts with a conflict marker.
func startsWithConflictMarker(line string) bool {
	return startsWithLabelledMarker(line, conflictMarkerOurs) ||
		strings.HasPrefix(line, conflictMarkerMiddle) ||
		startsWithLabelledMarker(line, conflictMarkerTheirs)
}

// startsWithLabelledMarker reports whether line starts with a marker run of char that is followed by a space.
func startsWithLabelledMarker(line string, char rune) bool {
	rest := strings.TrimLeft(line, string(char))
	return len(line)-len(rest) >= conflictMarkerLength && strings.HasPrefix(rest, " ")
}
