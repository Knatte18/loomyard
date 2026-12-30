// panememory.go moves a fresh strand pane into a memory-capped scope of the systemd user manager.

package reedengine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// defaultPaneMemoryMaxMiB is the pane memory cap, in MiB, when reed.pane_memory_max_mib is not positive.
const defaultPaneMemoryMaxMiB = 8192

// PaneScopeUnitPrefix starts the name of the scope a strand pane runs in;
// the pane's shell pid and ".scope" end it.
const PaneScopeUnitPrefix = "lym-pane-"

// paneShellTimeout bounds the wait for a fresh pane's process to run the pane's shell.
// It outlasts the second tmux gives the scope it starts for the pane.
const paneShellTimeout = 5 * time.Second

// paneMemoryMax returns cfg's pane memory cap in bytes, floored to the default for a zero or negative value.
func paneMemoryMax(cfg Config) int64 {
	mib := cfg.PaneMemoryMaxMiB
	if mib <= 0 {
		mib = defaultPaneMemoryMaxMiB
	}
	return int64(mib) << 20
}

// capPaneMemoryLocked moves the shell of paneID, the fresh pane of s, into a scope capped at the configured bytes.
// A runaway process the pane starts is then killed inside the scope, before the host runs out of memory,
// and the pane and its other processes live on.
// It answers the pid of the pane's shell, the pane's process tmux reports, 0 when tmux named none.
// It also answers why the pane is not in the scope, nil once it is.
func (e *Engine) capPaneMemoryLocked(paneID string, s *Strand) (int, error) {
	out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_pid}")
	if err != nil {
		return 0, fmt.Errorf("its shell's pid could not be read: %w", err)
	}
	answer := strings.TrimSpace(out)
	pid, err := strconv.Atoi(answer)
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("tmux named no shell pid for it, answering %q", answer)
	}
	limit := paneMemoryMax(e.cfg)
	unit := fmt.Sprintf("%s%d.scope", PaneScopeUnitPrefix, pid)
	logger.Info("reed: moving the pane's shell into a memory-capped scope through busctl", "strand", s.GUID, "pane", paneID, "pid", pid, "scope", unit, "bytes", limit)
	cgroup, err := e.capMemory(pid, unit, limit)
	if err != nil {
		return pid, err
	}
	logger.Info("reed: the pane runs in a memory-capped scope", "strand", s.GUID, "pane", paneID, "cgroup", cgroup, "bytes", limit)
	return pid, nil
}

// capFreshPaneProcess moves pid, the process of a pane tmux has just made, into the scope unit capped at limit bytes.
// It returns the scope's cgroup.
func capFreshPaneProcess(pid int, unit string, limit int64) (cgroup string, err error) {
	// A tmux built with systemd support moves the pane's process into a scope of its own before that process runs the shell.
	// That move would take a process capped earlier back out of its cap.
	if !proc.AwaitExec(pid, paneShellTimeout) {
		logger.Warn("reed: the pane's shell has not started, so tmux may still move the pane out of its memory cap", "pid", pid, "scope", unit)
	}
	return proc.CapProcessMemory(pid, unit, limit)
}

// logUncappedPane logs that paneID, the fresh pane of s, runs with no memory cap, for the reason cause.
// pid is the pane's shell, 0 when tmux named none.
// The line is a Warn, or an Info when cause is a host with no user bus.
func logUncappedPane(paneID string, pid int, s *Strand, cause error) {
	logUncapped := logger.Warn
	if errors.Is(cause, proc.ErrNoUserBus) {
		// Such a host never caps a pane, and a warning on stderr would land in output that is read as JSON.
		logUncapped = logger.Info
	}
	logUncapped("reed: the pane runs with no memory cap", "strand", s.GUID, "name", s.Name, "pane", paneID, "pid", pid, "cause", cause)
}
