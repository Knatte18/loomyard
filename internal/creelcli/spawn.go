// spawn.go starts the detached creel daemon.
// It also opens the log file its stderr goes to.

package creelcli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// ErrDaemonNotSpawnedUnderTest is the refusal returned instead of starting the daemon when the code runs in a test binary.
var ErrDaemonNotSpawnedUnderTest = errors.New("creel: the daemon is not spawned under go test")

// daemonLogCap is the size above which a spawn truncates the daemon log before appending to it.
const daemonLogCap = 1 << 20

// openDaemonLog opens the daemon log at path for append, creating it and its directory.
// A log larger than daemonLogCap is truncated first.
// It returns the file, or nil with the error; a failure is only logged at Warn.
func openDaemonLog(path string) (*os.File, error) {
	file, err := openAppendCapped(path)
	if err != nil {
		logger.Warn("creel: the daemon log cannot be opened, the daemon's stderr stays null", "log", path, "error", err)
		return nil, err
	}
	return file, nil
}

// openAppendCapped opens the file at path for append, creating it and its directory.
// A file larger than daemonLogCap is truncated first.
// It returns the file, or nil with the error.
func openAppendCapped(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create the daemon log directory: %w", err)
	}
	if info, err := os.Stat(path); err == nil && info.Size() > daemonLogCap {
		if err := os.Truncate(path, 0); err != nil {
			return nil, fmt.Errorf("truncate the daemon log: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open the daemon log: %w", err)
	}
	return file, nil
}

// startDaemon starts the daemon of the hub at hubPath, with its stderr appended to the log at logPath.
// In a process that agentname.TentEnv marks as inside a tent it starts nothing and returns creelengine.ErrStartWithheld.
func startDaemon(hubPath, logPath string) (creelengine.Spawn, error) {
	if os.Getenv(agentname.TentEnv) != "" {
		return creelengine.Spawn{}, creelengine.ErrStartWithheld
	}
	return seam.spawn(hubPath, logPath)
}

// HubDaemonAnswers reports whether the daemon of the location's hub answers on its socket.
// location must lie inside a hub.
func HubDaemonAnswers(location *lymcwd.Location) (bool, error) {
	geometry, _, err := hubGeometry(location.HubPath)
	if err != nil {
		return false, err
	}
	return daemonAnswers(geometry.SocketPath), nil
}

// StartHubDaemon starts the daemon of the location's hub without waiting for it to answer.
// location must lie inside a hub.
func StartHubDaemon(location *lymcwd.Location) error {
	geometry, _, err := hubGeometry(location.HubPath)
	if err != nil {
		return err
	}
	_, err = startDaemon(location.HubPath, geometry.DaemonLogPath)
	return err
}

// spawnDaemon starts `<this binary> creel daemon --hub-path <hub>` detached from the hub directory.
// Its stdin and stdout are null,
// and its stderr is appended to the log at logPath.
// It returns the daemon's pid with the channel that reports its exit.
// A log that cannot be opened leaves the daemon's stderr null.
// In a test binary it starts nothing and returns ErrDaemonNotSpawnedUnderTest, so no test re-executes the test binary.
func spawnDaemon(hubPath, logPath string) (creelengine.Spawn, error) {
	if testing.Testing() {
		return creelengine.Spawn{}, ErrDaemonNotSpawnedUnderTest
	}
	exe, err := selfexec.LymBinary()
	if err != nil {
		return creelengine.Spawn{}, fmt.Errorf("creel: resolve this binary: %w", err)
	}
	cmd := exec.Command(exe, "creel", "daemon", "--hub-path", hubPath)
	cmd.Dir = hubPath
	if logFile, _ := openDaemonLog(logPath); logFile != nil {
		defer logFile.Close()
		cmd.Stderr = logFile
	}
	proc.Detach(cmd)
	logger.Info("creel: spawning the detached hub daemon", "exe", exe, "hub", hubPath, "log", logPath)
	if err := cmd.Start(); err != nil {
		return creelengine.Spawn{}, fmt.Errorf("start %s: %w", exe, err)
	}
	return creelengine.Spawn{PID: cmd.Process.Pid, Exited: reapDaemon(cmd)}, nil
}

// reapDaemon returns the channel that receives one SpawnExit when the started command exits.
// It also logs the exit with the pid and the exit status.
// LostRace is true exactly when the exit status is 0 and the wait reports no error.
// The daemon exits 0 when another holds the lock or it stops cleanly, and 1 when its start fails.
func reapDaemon(cmd *exec.Cmd) <-chan creelengine.SpawnExit {
	exited := make(chan creelengine.SpawnExit, 1)
	pid := cmd.Process.Pid
	go func() {
		waitErr := cmd.Wait()
		status := cmd.ProcessState.ExitCode()
		logger.Info("creel: the detached hub daemon exited", "pid", pid, "status", status, "error", waitErr)
		exited <- creelengine.SpawnExit{LostRace: waitErr == nil && status == 0}
	}()
	return exited
}
