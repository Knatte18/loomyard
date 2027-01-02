// gatetemp.go gives the processes of a gate call the temporary directory that the hub's builds and tests share.
// It clears what ended processes left there.

package gatecli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock/oslock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// gateTempLockName is the file a gate call locks while it clears the temporary directory.
	gateTempLockName = "temp.lock"
	// fileClockSlack is how far a file's times may lie before the start of the process that made it.
	// The kernel stamps the two from clocks of different precision.
	fileClockSlack = 2 * time.Second
)

// gateTemp is the temporary directory that a gate call's processes share with the hub's other builds and tests.
type gateTemp struct {
	dir      string
	lockPath string
}

// openCallTemp returns the temporary directory of a gate call that runs at location.
// It returns nil for a hub whose env config sets the directory itself.
// It logs a directory that cannot be used and returns nil then too.
// Without one, the call's processes keep the directory they inherit.
func openCallTemp(location *lymcwd.Location, inHub bool, hubEnv envconfig.Config) *gateTemp {
	if _, set := hubEnv.Vars[gateslot.TempDirEnv]; set {
		return nil
	}
	owner, lockDir := location.WorktreePath(), gateslot.WaitDir(location.WorktreePath())
	if inHub {
		owner, lockDir = location.HubPath, hubGateDirOf(location, inHub)
	}
	opened, err := openGateTemp(owner, lockDir)
	if err != nil {
		logger.Warn("gate test: the call's processes use the inherited directory for temporary files", "cause", err)
		return nil
	}
	return opened
}

// openGateTemp returns the temporary directory whose life owner bounds, with its lock file in lockDir.
func openGateTemp(owner, lockDir string) (*gateTemp, error) {
	dir, err := gateslot.SharedTempDir(owner)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return nil, fmt.Errorf("make the directory of the temporary directory's lock: %w", err)
	}
	return &gateTemp{dir: dir, lockPath: filepath.Join(lockDir, gateTempLockName)}, nil
}

// clear removes what ended processes left in the directory, also while other processes use it.
// It does nothing while another gate call clears the directory.
// A failure is logged, and what is left waits for the next call.
func (g *gateTemp) clear() {
	lock, free, err := oslock.TryAcquireWrite(g.lockPath)
	if err != nil {
		logger.Warn("gate test: could not lock the temporary directory to clear it", "dir", g.dir, "cause", err)
		return
	}
	if !free {
		return
	}
	defer func() {
		if err := lock.Release(); err != nil {
			logger.Warn("gate test: could not release the lock of the temporary directory", "dir", g.dir, "cause", err)
		}
	}()
	if err := g.removeLeftovers(); err != nil {
		logger.Warn("gate test: could not clear the temporary directory", "dir", g.dir, "cause", err)
	}
}

// removeLeftovers removes each entry of the directory that no live process can have made or still uses.
// It keeps an entry that a live process uses.
// It keeps one that holds a file changed no earlier than the oldest live process started under the directory.
func (g *gateTemp) removeLeftovers() error {
	// The limit and the listing come before the look at the processes,
	// so the maker of a listed entry is either found alive or has ended.
	limit := time.Now()
	entries, err := os.ReadDir(g.dir)
	if err != nil || len(entries) == 0 {
		return err
	}
	oldest, running, err := oldestStart(gateslot.TempDirEnv + "=" + g.dir)
	if err != nil {
		return err
	}
	if running {
		limit = oldest.Add(-fileClockSlack)
	}
	var old []string
	for _, entry := range entries {
		// An entry whose info cannot be read is gone.
		if info, err := entry.Info(); err == nil && lastChange(info).Before(limit) {
			old = append(old, filepath.Join(g.dir, entry.Name()))
		}
	}
	used, err := proc.PathsInUse(old)
	if err != nil {
		return err
	}
	var aside []string
	var failures []error
	// A removal can take long, so every entry is renamed right after its check and before the first removal.
	// A process that starts meanwhile then makes its own entry under the old name.
	for _, path := range old {
		// A process may have put a new file into an old directory since the listing.
		if used[path] || changedSince(path, limit) {
			continue
		}
		renamed := filepath.Join(g.dir, fmt.Sprintf("removing-%d-%d", os.Getpid(), time.Now().UnixNano()))
		switch err := os.Rename(path, renamed); {
		case err == nil:
			aside = append(aside, renamed)
		case !errors.Is(err, fs.ErrNotExist):
			failures = append(failures, err)
		}
	}
	for _, path := range aside {
		failures = append(failures, lymtemp.RemoveTree(path))
	}
	return errors.Join(failures...)
}

// changedSince reports whether anything in the tree at path changed at limit or later.
// What cannot be read counts as unchanged.
func changedSince(path string, limit time.Time) bool {
	changed := false
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil {
			if info, err := entry.Info(); err == nil && !lastChange(info).Before(limit) {
				changed = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return changed
}

// oldestStart returns when the oldest live process whose environment holds entry started.
// It reports false when there is no such process.
func oldestStart(entry string) (oldest time.Time, running bool, err error) {
	pids, err := proc.PIDsWithEnv(entry)
	if err != nil {
		return time.Time{}, false, err
	}
	for _, pid := range pids {
		started, alive := proc.CreationTime(pid)
		if alive && (!running || started.Before(oldest)) {
			oldest, running = started, true
		}
	}
	return oldest, running, nil
}
