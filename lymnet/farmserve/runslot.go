// runslot.go holds the one slot a run holds while its commands run, the farm's counterpart of a slot pool.

package farmserve

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/filelock"
)

// runSlotName is the lock file of a run's one slot in the run's pool directory.
const runSlotName = "slot-1.lock"

// takeRunSlot holds an exclusive lock on the slot file of the pool directory dir, which it creates.
// It returns the file's path, which names the slot to the run's commands, and the release of the lock.
// It writes no record of the holder, since no reader looks for one in a run's tree.
func takeRunSlot(dir string) (path string, release func() error, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, fmt.Errorf("create the run's slot directory: %w", err)
	}
	path = filepath.Join(dir, runSlotName)
	held, err := filelock.Acquire(path)
	if err != nil {
		return "", nil, err
	}
	return path, held.Release, nil
}
