// autonomyset.go is the locked write of `beam.autonomy` in one worktree.

package hubgeom

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
)

// autonomySetLockName names the lock file that serialises the autonomy writes in one worktree.
const autonomySetLockName = "autonomy-set.lock"

// SetAutonomy sets the autonomy level of the orch of the worktree at location to level.
// The write records why as its reason.
// It writes through a `config beam --set` child of the binary lymBinary resolves, run in the worktree's anchor.
// The child gets env as its environment, or this process's when env is nil.
// started, unless nil, is called with the child's process id once it runs, and the set then waits for the child to end.
// When the orch already reads level, it writes nothing and starts no child.
// A per-worktree lock spans the read and the write, so two quick sets never interleave their write and read-back.
// A failed write is an error naming the child's first line of output and the way forward.
// So is a write whose level cannot be read back.
// So is a write the orch does not read because a local override of the key wins over it.
func SetAutonomy(location *lymcwd.Location, level dobbyengine.AutonomyLevel, why string, lymBinary func() (string, error), env []string, started func(pid int)) error {
	lockPath := lock.TrackedLockPath(location.AnchorPath(), autonomySetLockName)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return fmt.Errorf("beam: create the directory of the autonomy buttons' lock: %w", err)
	}
	setLock, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("beam: lock the autonomy buttons' write: %w", err)
	}
	defer setLock.Release()

	if current, _ := AutonomyWithRefusal(location, location.WorktreeName); current.Read && current.Level == level {
		logger.Info("beam: the orch already reads the asked autonomy level, writing nothing", "level", level, "worktree", location.WorktreeName)
		return nil
	}
	exe, err := lymBinary()
	if err != nil {
		return err
	}
	name := configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)
	setting := beamsetting.AutonomyKey + "=" + string(level)
	command := exec.Command(exe, "config", beamsetting.Module, "--set", setting, "--why", why)
	command.Dir = location.AnchorPath()
	command.Env = env
	var combined bytes.Buffer
	command.Stdout = &combined
	command.Stderr = &combined
	// A terminal's interrupt of this process must not cut the write short.
	proc.Detach(command)
	logger.Info("beam: setting the autonomy level", "exe", exe, "args", command.Args[1:], "dir", command.Dir)
	err = command.Start()
	if err == nil {
		if started != nil {
			started(command.Process.Pid)
		}
		err = command.Wait()
	}
	logger.Info("beam: the autonomy level write ended", "output", combined.String(), "err", err)
	if err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(combined.String()), "\n")
		return fmt.Errorf("beam: %s was not set to %s: %v %s; way forward: run `lym config %s --set %s` in %s",
			name, level, err, firstLine, beamsetting.Module, setting, command.Dir)
	}
	effective, _ := AutonomyWithRefusal(location, location.WorktreeName)
	if !effective.Read {
		return fmt.Errorf("beam: %s was set to %s, but the level the orch reads cannot be read back; way forward: fix the cause the lym log of %s names, then click again",
			name, level, command.Dir)
	}
	if effective.Level != level {
		return fmt.Errorf("beam: %s was set to %s, but the orch still reads %s; way forward: unset the local override with `lym config %s --layer local --unset %s` in %s",
			name, level, effective.Level, beamsetting.Module, beamsetting.AutonomyKey, command.Dir)
	}
	return nil
}
