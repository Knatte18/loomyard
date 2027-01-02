// attempts.go lists the attempts of a judge, one subdirectory each under the judge's directory.

package sheddriver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// ListAttempts returns the attempts held in the subdirectories of attemptsDir, sorted by the number of each.
// read returns the attempt of one subdirectory, or found false for one whose attempt never began, which is left out.
// An absent attemptsDir lists none.
func ListAttempts[A any](attemptsDir string, read func(dir string) (attempt A, found bool, err error), number func(A) int) ([]A, error) {
	entries, err := os.ReadDir(attemptsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sheddriver: read attempts directory: %w", err)
	}
	var attempts []A
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		attempt, found, err := read(filepath.Join(attemptsDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if found {
			attempts = append(attempts, attempt)
		}
	}
	slices.SortFunc(attempts, func(a, b A) int { return number(a) - number(b) })
	return attempts, nil
}
