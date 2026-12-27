// attemptlist.go lists the attempts recorded under a directory that holds one subdirectory per attempt.

package sheddriver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// ListAttempts returns the attempts recorded in the subdirectories of root, sorted by number.
// read returns the attempt a subdirectory records, and found false when it records none.
// Such a subdirectory holds an attempt that never began, and is skipped.
// An absent root lists none.
func ListAttempts[T any](root string, read func(dir string) (attempt T, found bool, err error), number func(T) int) ([]T, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sheddriver: read attempts directory: %w", err)
	}
	var attempts []T
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		attempt, found, err := read(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		if found {
			attempts = append(attempts, attempt)
		}
	}
	slices.SortFunc(attempts, func(a, b T) int { return number(a) - number(b) })
	return attempts, nil
}
