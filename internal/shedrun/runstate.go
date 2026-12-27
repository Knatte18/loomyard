// runstate.go reads from a run's status.json whether the run has ended.

package shedrun

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ReadRunEnd reports whether the run runID of l's status.json reads cancelled, and whether it reads unfinished.
// A run is unfinished while its state is one no run ends in.
// Both are false when the file is absent.
// The file is read without its lock.
func ReadRunEnd(l *lymcwd.Location, runID string) (cancelled, unfinished bool, err error) {
	path := StatusFile(l, runID)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read the run status %s: %w", path, err)
	}
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return false, false, fmt.Errorf("read the run status %s: %w", path, err)
	}
	return status.State == shedengine.StateCancelled, !status.State.Ended(), nil
}
