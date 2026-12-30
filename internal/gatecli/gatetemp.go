// gatetemp.go gives the processes of a gate call a temporary directory of the hub's own.
// It clears what ended processes left there.

package gatecli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	// tempDirEnv names the variable that holds a process's directory for temporary files.
	tempDirEnv = "TMPDIR"
	// gateTempLockName is the file every live gate call holds a shared lock on while it uses the temporary directory.
	gateTempLockName = "temp.lock"
	// fileClockSlack is how far a file's modification time may lie before the start of the process that made it.
	// The kernel stamps the two from clocks of different precision.
	fileClockSlack = 2 * time.Second
)

// gateTemp is the temporary directory that a gate call's processes share with those of the hub's other gate calls.
type gateTemp struct {
	dir      string
	lockPath string
	// held is the call's shared lock, which keeps every other call from clearing the directory.
	held *oslock.Lock
}

// openCallTemp returns the temporary directory of a gate call that runs at location, cleared when no other call uses it.
// It returns nil for a hub whose env config sets the directory itself.
// It logs a directory that cannot be used and returns nil then too.
// Without one, the call's processes keep the directory they inherit.
// The caller closes the returned directory once the call's processes have ended.
func openCallTemp(location *lymcwd.Location, inHub bool, hubEnv envconfig.Config) *gateTemp {
	if _, set := hubEnv.Vars[tempDirEnv]; set {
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
	// A directory whose leftovers cannot be judged would only grow.
	if _, err := proc.PathsInUse(nil); err != nil {
		return nil, fmt.Errorf("read which files processes use: %w", err)
	}
	dir, err := lymtemp.SessionDir(owner)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return nil, fmt.Errorf("make the directory of the temporary directory's lock: %w", err)
	}
	g := &gateTemp{dir: dir, lockPath: filepath.Join(lockDir, gateTempLockName)}
	g.clearWhenAlone()
	if g.held, err = oslock.AcquireRead(g.lockPath); err != nil {
		return nil, err
	}
	return g, nil
}

// close ends the call's use of the directory and clears it when no other call uses it.
func (g *gateTemp) close() {
	if err := g.held.Release(); err != nil {
		logger.Warn("gate test: could not release the lock of the temporary directory", "dir", g.dir, "cause", err)
		return
	}
	g.clearWhenAlone()
}

// into returns env with the directory as the one for temporary files.
func (g *gateTemp) into(env []string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, tempDirEnv+"=") })
	return append(env, g.entry())
}

// entry returns the environment entry that every process started under the directory carries.
func (g *gateTemp) entry() string {
	return tempDirEnv + "=" + g.dir
}

// clearWhenAlone removes what ended processes left in the directory, unless another gate call uses it.
// It keeps an entry that a live process uses, and one as new as the oldest live process started under the directory.
// A failure is logged, and what is left waits for the next call.
func (g *gateTemp) clearWhenAlone() {
	lock, alone, err := oslock.TryAcquireWrite(g.lockPath)
	if err != nil {
		logger.Warn("gate test: could not lock the temporary directory to clear it", "dir", g.dir, "cause", err)
		return
	}
	if !alone {
		return
	}
	defer func() {
		if err := lock.Release(); err != nil {
			logger.Warn("gate test: could not release the lock of the temporary directory", "dir", g.dir, "cause", err)
		}
	}()
	if err := g.clear(); err != nil {
		logger.Warn("gate test: could not clear the temporary directory", "dir", g.dir, "cause", err)
	}
}

// clear removes what ended processes left in the directory. The caller holds the exclusive lock.
func (g *gateTemp) clear() error {
	entries, err := os.ReadDir(g.dir)
	if err != nil || len(entries) == 0 {
		return err
	}
	oldest, running, err := oldestStart(g.entry())
	if err != nil {
		return err
	}
	var left []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			// The entry is gone.
			continue
		}
		if !running || info.ModTime().Add(fileClockSlack).Before(oldest) {
			left = append(left, filepath.Join(g.dir, entry.Name()))
		}
	}
	used, err := proc.PathsInUse(left)
	if err != nil {
		return err
	}
	var failures []error
	for _, path := range left {
		if !used[path] {
			failures = append(failures, lymtemp.RemoveTree(path))
		}
	}
	return errors.Join(failures...)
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
