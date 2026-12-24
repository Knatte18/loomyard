// spawnwatchdog.go owns the detached spawn of the per-hub watchdog daemon.
// The daemon outlives any one worktree's Engine, so SpawnWatchdog is a package-level function.

package reedengine

import (
	"os"
	"os/exec"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// SpawnWatchdog attempts to spawn the per-hub watchdog daemon detached, best-effort.
// A spawn failure is only logged, and is never fatal to the caller's own operation.
// The operator can always start the daemon by hand with `lym reed watchdog` in the foreground.
//
// It does nothing when suppress is set, or when hubPath is empty.
// Set suppress in a test binary, because re-executing os.Executable() there would run the whole suite recursively.
// Do not refuse an empty shellPath: that would silently cost the hub its whole watchdog daemon,
// while an empty shell costs only the descendant half of a reap on Windows.
//
// The daemon's stdio is the null device,
// and its environment drops LYM_LOG_FILE so the operator's log file cannot reroute the daemon's stderr half.
// LYM_LOG_LEVEL passes on unchanged, so a spawn run at Debug verbosity starts a daemon at Debug.
func SpawnWatchdog(hubPath, tmuxPath, shellPath string, suppress bool) {
	if suppress || hubPath == "" {
		return
	}

	// Taking a lock does not create the lock file's parent directory,
	// and a hub that has never booted a reed server may not have its scratch directory yet.
	scratchDir := fabriclayout.HubScratchDir(hubPath)
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		logger.Warn("reed: could not create hub scratch dir, skipping watchdog spawn", "hub", hubPath, "path", scratchDir, "err", err)
		return
	}

	exe, err := selfexec.LymBinary()
	if err != nil {
		logger.Warn("reed: could not resolve this binary, skipping watchdog spawn", "hub", hubPath, "err", err)
		return
	}

	cmd := exec.Command(exe, "reed", "watchdog", "--hub-path", hubPath, "--tmux", tmuxPath, "--shell", shellPath)
	// The daemon is per-hub and outlives the worktree that spawned it.
	// On Windows a held cwd handle on a worktree directory blocks that directory's deletion.
	// That would break fabric teardown, so the daemon's cwd is the hub.
	cmd.Dir = hubPath
	cmd.Env = spawnWatchdogEnv(os.Environ())
	// Leave stdin/stdout/stderr nil so no parent handles are inherited.
	proc.Detach(cmd)

	logger.Info("reed: spawning detached per-hub watchdog", "exe", exe, "hub", hubPath, "tmux", tmuxPath, "shell", shellPath)
	// A detached spawn logs the spawn alone, since there is no teardown to log.
	if err := cmd.Start(); err != nil {
		logger.Warn("reed: watchdog spawn failed", "exe", exe, "hub", hubPath, "err", err)
		return
	}
	proc.Reap(cmd)
}

// spawnWatchdogEnv returns environ without any entry whose key is exactly LYM_LOG_FILE.
func spawnWatchdogEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		if strings.SplitN(entry, "=", 2)[0] == "LYM_LOG_FILE" {
			continue
		}
		out = append(out, entry)
	}
	return out
}
