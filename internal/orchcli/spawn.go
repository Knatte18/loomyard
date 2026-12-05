// spawn.go starts the orch's detached lym children:
// the `lym orch watch` watcher that `start` launches,
// and the `lym orch move-account` relaunch that an account change, or a bring-up in the orch's own pane, hands off.
// Each outlives the command that began it.

package orchcli

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// spawnWatcherProcess starts `<lym> orch watch` detached, with its output appended to the watch log.
// The child runs from the prime's anchor so its own cwd resolution finds the prime.
// It is a no-op under `go test`, since the running binary there is the test binary.
func (c *orchCLI) spawnWatcherProcess() error {
	if testing.Testing() {
		return nil
	}
	pid, err := startDetached(c.location.AnchorPath(), c.paths.WatchLogPath, "orch", "watch")
	if err != nil {
		return fmt.Errorf("orch: start watcher: %w", err)
	}
	logger.Info("orch: spawned detached watcher", "pid", pid, "log", c.paths.WatchLogPath)
	return nil
}

// startDetached starts `<lym> args...` detached in dir and returns its pid.
// The child's output is appended to the log at logPath.
// The child is reaped in the background, so one that exits while this process lives is not left a zombie.
func startDetached(dir, logPath string, args ...string) (int, error) {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return 0, fmt.Errorf("resolve executable: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open log %s: %w", logPath, err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, err
	}
	// The child holds its own duplicated descriptor from Start.
	_ = logFile.Close()
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}
