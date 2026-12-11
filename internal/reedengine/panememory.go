// panememory.go moves a fresh strand pane into a memory-capped scope of the systemd user manager.
// It also decides the launch of a pane that scope could not take: uncapped, or refused when its strand requires it.

package reedengine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// defaultPaneMemoryMaxMiB is the pane memory cap, in MiB, a Config without a positive reed.pane_memory_max_mib takes.
const defaultPaneMemoryMaxMiB = 8192

// PaneScopeUnitPrefix starts the name of the scope a strand pane runs in; the pane's shell pid and ".scope" end it.
const PaneScopeUnitPrefix = "lym-pane-"

// ErrPaneScopeRequired is what a launch wraps when its strand requires the pane's scope and the scope did not start.
// The fresh pane is killed and nothing is typed into it.
var ErrPaneScopeRequired = errors.New("required pane scope not started")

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

// settleUncappedPaneLocked decides the launch of paneID, the fresh pane of s, kept out of its scope by cause.
// pid is the pane's shell, 0 when tmux named none.
// A strand that requires its scope is refused: the pane is killed, s loses its binding to it,
// and the error wraps ErrPaneScopeRequired and cause, and names the way forward.
// Any other pane launches uncapped, and the cause is logged at Warn.
// On a host with no user bus the cause is logged at Info, since such a host never caps a pane,
// and a warning on stderr would land in the output of a verb whose caller reads it as JSON.
func (e *Engine) settleUncappedPaneLocked(paneID string, pid int, s *Strand, cause error) error {
	if !s.ScopeRequired {
		logUncapped := logger.Warn
		if errors.Is(cause, proc.ErrNoUserBus) {
			logUncapped = logger.Info
		}
		logUncapped("reed: the pane runs with no memory cap", "strand", s.GUID, "name", s.Name, "pane", paneID, "pid", pid, "cause", cause)
		return nil
	}
	if err := e.tmux.run("kill-pane", "-t", paneID); err != nil {
		logger.Warn("reed: could not kill the pane whose required scope was not started", "strand", s.GUID, "pane", paneID, "err", err)
	}
	s.PaneID = ""
	return fmt.Errorf("%w: strand %q requires its pane to run in a scope of its own: %w; way forward: fix what the cause names, so the systemd user manager can start the pane's scope, then launch the strand again", ErrPaneScopeRequired, s.GUID, cause)
}
