// rununfinished.go reads whether a task's run, as its status file in the prime worktree records it, has ended.

package hubboard

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// runUnfinished reports whether the hub at layout holds a run of slug that is neither done nor cancelled.
// A slug with no status file has no run.
// A status that does not read is logged and reported as a run, so that an unknown run is never taken for an ended one.
func runUnfinished(layout *lymcwd.Location, slug string) bool {
	prime, err := hubgeom.PrimeWithoutGit(layout)
	if err != nil {
		logger.Warn("hubboard: the prime worktree does not resolve, so the task counts as having a run", "task", slug, "error", err)
		return true
	}
	// Read with no lock: a run holds its status lock while it takes the board's write lock, which the caller holds,
	// and every write replaces the file atomically.
	data, err := os.ReadFile(shedrun.StatusFile(prime, slug))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	var status shedengine.Status
	if err == nil {
		err = json.Unmarshal(data, &status)
	}
	if err != nil {
		logger.Warn("hubboard: the run status does not read, so the task counts as having a run", "task", slug, "error", err)
		return true
	}
	return status.State != shedengine.StateDone && status.State != shedengine.StateCancelled
}
