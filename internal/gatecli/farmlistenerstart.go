// farmlistenerstart.go starts the hub's farm listener detached and waits for the one it replaces.

package gatecli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/lymnet/farmlisten"
)

// listenerStartBound is how long a start waits for the started listener to record itself.
// listenerStartPoll is how often it looks.
const (
	listenerStartBound = 30 * time.Second
	listenerStartPoll  = 20 * time.Millisecond //lym:one-shot polls one start, which listenerStartBound ends
)

// The first period and the ceiling of the wait for a replaced listener to drain, which doubles in between.
const (
	listenerDrainWaitBase    = time.Second
	listenerDrainWaitCeiling = 8 * time.Second
)

// startFarmListener starts the farm listener of the hub of location as a detached process and returns once it is bound.
// Concurrent calls start one listener.
// It starts none when one is live with the hub's token and the hub's live peers.
// A listener live on another token or other peers is ended first when it records no active run.
// One with an active run is instead waited for until it has drained, so no run in flight is cut.
// It fails when the started listener cannot bind, exits or records nothing within bound.
func startFarmListener(location *lymcwd.Location, bound time.Duration) error {
	lockPath, err := farmListenerStartLockPath(location)
	if err != nil {
		return err
	}
	starting, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("lock the farm listener's start: %w", err)
	}
	defer starting.Release()
	return startFarmListenerUnderStartLock(location, bound)
}

// farmListenerStartLockPath returns the lock file that serializes the farm listener's starts in the hub of location.
// It creates the directory that holds it.
func farmListenerStartLockPath(location *lymcwd.Location) (string, error) {
	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(farmDir, lymdirs.FarmListenerStartLockName), nil
}

// startFarmListenerUnderStartLock starts the farm listener of the hub of location for a caller that holds its start lock.
// It starts none when one is live with the hub's token and the hub's live peers.
// A listener live on another token or other peers is ended first, or waited for while it records an active run.
// The started listener must be bound within bound.
func startFarmListenerUnderStartLock(location *lymcwd.Location, bound time.Duration) error {
	paths := farmPaths(location)
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return err
	}
	peer := choosePeerFarm(cfg)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	if live {
		token, err := readFarmToken(farmTokenPath(location))
		if err != nil {
			return err
		}
		if record.TokenSHA256 == farmlisten.TokenDigest(token) && servesPeers(record, peer) {
			return nil
		}
		if record.ActiveRuns > 0 {
			if err := awaitListenerDrain(paths, record); err != nil {
				return fmt.Errorf("wait for the listener, pid %d, to drain: %w", record.PID, err)
			}
		} else if _, err := runproc.EndRole(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			return fmt.Errorf("end the listener, pid %d: %w", record.PID, err)
		}
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(paths.Log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, "gate", "farm", "listen")
	cmd.Dir = location.AnchorPath()
	// A refusal is an envelope on stdout, so the log takes both streams.
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started the farm listener", "pid", cmd.Process.Pid, "log", paths.Log)
	// The wait also reaps a listener that exits while the caller still runs.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return awaitFarmListener(paths, cmd.Process.Pid, exited, bound)
}

// awaitListenerDrain says on stderr that it waits, and returns once the listener that wrote record has exited.
// The listener starts its own drain on a changed token or other live peers, which bounds the wait.
// It reads the listener's lock on a wait that doubles while the lock stays held, and spawns nothing.
// A test wait in the environment replaces the wait's first period and its ceiling alike.
func awaitListenerDrain(paths farmlisten.Paths, record farmlisten.State) error {
	printLine(os.Stderr, fmt.Sprintf("gate farm: waiting for the farm listener, pid %d, to end its %d active runs before the new one starts", record.PID, record.ActiveRuns))
	wait, ceiling := listenerDrainWaitBase, listenerDrainWaitCeiling
	if test := farmlisten.TestWait(); test > 0 {
		wait, ceiling = test, test
	}
	for {
		held, err := farmlisten.Held(paths)
		if err != nil || !held {
			return err
		}
		time.Sleep(wait)
		wait = min(2*wait, ceiling)
	}
}

// awaitFarmListener waits until the listener with pid records itself in paths, and returns its bind failure, if any.
// It fails once exited delivers with no such record, or once bound passes.
func awaitFarmListener(paths farmlisten.Paths, pid int, exited <-chan error, bound time.Duration) error {
	expired := time.After(bound)
	ended := false
	for {
		record, recorded, err := farmlisten.ReadState(paths)
		if err != nil {
			return err
		}
		if recorded && record.PID == pid {
			if record.BindCause != "" {
				return errors.New(record.BindCause)
			}
			return nil
		}
		if ended {
			return fmt.Errorf("the listener, pid %d, exited before it recorded itself; its output is in %s", pid, paths.Log)
		}
		select {
		case <-exited:
			// One more read follows, for a record written just before the exit.
			ended = true
		case <-expired:
			return fmt.Errorf("the listener, pid %d, recorded nothing within %s; its output is in %s", pid, bound, paths.Log)
		case <-time.After(listenerStartPoll):
		}
	}
}
