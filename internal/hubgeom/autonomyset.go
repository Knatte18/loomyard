// autonomyset.go holds the locked writes of `beam.autonomy` in one worktree: a level of its own, or none.

package hubgeom

import (
	"bytes"
	"errors"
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

// SetAutonomy sets the autonomy level of the orch of the worktree at location to level, as the worktree's own.
// The write records why as its reason.
// It writes through a `config beam --set` child of the binary lymBinary resolves, run in the worktree's anchor.
// The child gets env as its environment, or this process's when env is nil.
// started, unless nil, is called with the child's process id once it runs, and the set then waits for the child to end.
// When level is already the worktree's own, it writes nothing and starts no child.
// The prime inherits from nothing, so the level it reads always counts as its own.
// Two quick writes in one worktree never interleave their write and read-back.
// A nil error means the orch reads level.
func SetAutonomy(location *lymcwd.Location, level dobbyengine.AutonomyLevel, why string, lymBinary func() (string, error), env []string, started func(pid int)) error {
	return withAutonomySetLock(location, func() error {
		current, _ := ReadAutonomyState(location, location.WorktreeName)
		if current.Reading.Read && current.Reading.Level == level && !current.Inherited() {
			logger.Info("beam: the asked autonomy level is already the worktree's own, writing nothing", "level", level, "worktree", location.WorktreeName)
			return nil
		}
		change := []string{"--set", beamsetting.AutonomyKey + "=" + string(level)}
		if err := runAutonomyWrite(location, change, why, lymBinary, env, started); err != nil {
			return err
		}
		effective, err := readBackAutonomy(location)
		if err != nil {
			return err
		}
		if effective.Reading.Level != level {
			return fmt.Errorf("beam: %s was set to %s, but the orch still reads %s; way forward: %s",
				autonomyKeyName(), level, effective.Reading.Level, localUnsetWayForward(location))
		}
		return nil
	})
}

// InheritAutonomy removes the autonomy level the beam at location sets itself, so its orch reads the level above it.
// It returns the state the orch then reads.
// The write records why as its reason.
// It writes through a `config beam --unset` child of the binary lymBinary resolves, run in the worktree's anchor.
// The child gets env as its environment, or this process's when env is nil.
// started, unless nil, is called with the child's process id once it runs.
// A beam that already inherits its level is written nothing.
// The level the beam's local file sets is left there, and the call then changes nothing.
func InheritAutonomy(location *lymcwd.Location, why string, lymBinary func() (string, error), env []string, started func(pid int)) (AutonomyState, error) {
	var state AutonomyState
	err := withAutonomySetLock(location, func() error {
		var refusal error
		state, refusal = ReadAutonomyState(location, location.WorktreeName)
		if state.IsPrime {
			return errors.New("beam: the prime has no parent to inherit an autonomy level from; way forward: set it to off or on")
		}
		if state.Inherited() {
			logger.Info("beam: the worktree already inherits its autonomy level, writing nothing", "worktree", location.WorktreeName)
			return nil
		}
		file, err := dobbyengine.OwnSettingFile(OwnSettingDirs(location), beamsetting.AutonomyKey)
		if err != nil {
			return fmt.Errorf("beam: read where %s is set: %w", autonomyKeyName(), err)
		}
		// With no level in its own files, there is nothing to unset.
		if file == "" {
			if refusal != nil {
				return refusal
			}
			if state.Reading.Read {
				return fmt.Errorf("beam: %s is set by the run_settings of the board entry %q, which a click leaves alone; way forward: change it in that entry's run_settings",
					autonomyKeyName(), location.WorktreeName)
			}
			return fmt.Errorf("beam: the worktree sets no %s of its own and the level above it does not read; way forward: fix the cause the lym log of %s names, then click again",
				autonomyKeyName(), location.AnchorPath())
		}
		if file == configengine.LocalFile(location.AnchorPath(), beamsetting.Module) {
			return fmt.Errorf("beam: %s is set in %s, which a click leaves alone; way forward: %s",
				autonomyKeyName(), file, localUnsetWayForward(location))
		}
		if err := runAutonomyWrite(location, []string{"--unset", beamsetting.AutonomyKey}, why, lymBinary, env, started); err != nil {
			return err
		}
		state, err = readBackAutonomy(location)
		return err
	})
	return state, err
}

// withAutonomySetLock runs write under the lock that serialises the autonomy writes in the worktree at location.
func withAutonomySetLock(location *lymcwd.Location, write func() error) error {
	lockPath := lock.TrackedLockPath(location.AnchorPath(), autonomySetLockName)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return fmt.Errorf("beam: create the directory of the autonomy write's lock: %w", err)
	}
	setLock, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("beam: lock the autonomy write: %w", err)
	}
	defer setLock.Release()
	return write()
}

// runAutonomyWrite runs `config beam` with the flags in change, and why as its reason, in the anchor of location.
// It runs the binary lymBinary resolves with env as its environment, or this process's when env is nil.
// started, unless nil, is called with the child's process id once it runs.
func runAutonomyWrite(location *lymcwd.Location, change []string, why string, lymBinary func() (string, error), env []string, started func(pid int)) error {
	exe, err := lymBinary()
	if err != nil {
		return err
	}
	command := exec.Command(exe, append(append([]string{"config", beamsetting.Module}, change...), "--why", why)...)
	command.Dir = location.AnchorPath()
	command.Env = env
	var combined bytes.Buffer
	command.Stdout = &combined
	command.Stderr = &combined
	// A terminal's interrupt of this process must not cut the write short.
	proc.Detach(command)
	logger.Info("beam: writing the autonomy level", "exe", exe, "args", command.Args[1:], "dir", command.Dir)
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
		return fmt.Errorf("beam: the write of %s failed: %v %s; way forward: run `lym config %s %s` in %s",
			autonomyKeyName(), err, firstLine, beamsetting.Module, strings.Join(change, " "), command.Dir)
	}
	return nil
}

// readBackAutonomy returns the autonomy state of the worktree at location after a write.
// A level that does not read is an error.
func readBackAutonomy(location *lymcwd.Location) (AutonomyState, error) {
	state, _ := ReadAutonomyState(location, location.WorktreeName)
	if !state.Reading.Read {
		return state, fmt.Errorf("beam: %s was written, but the level the orch reads cannot be read back; way forward: fix the cause the lym log of %s names, then click again",
			autonomyKeyName(), location.AnchorPath())
	}
	return state, nil
}

// autonomyKeyName returns the full name of the autonomy key.
func autonomyKeyName() string {
	return configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)
}

// localUnsetWayForward names the command that removes the autonomy level the local file of location's worktree sets.
func localUnsetWayForward(location *lymcwd.Location) string {
	return fmt.Sprintf("unset the local override with `lym config %s --layer local --unset %s` in %s",
		beamsetting.Module, beamsetting.AutonomyKey, location.AnchorPath())
}
