// apply.go holds the pane-id sets of a window: the panes present in it, the panes not dead,
// and the panes whose strand's engine still runs.
// It also names why a strand reads not live.

package reedengine

import (
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// launchGrace is how long a pane's first process may show only its start shell before the strand reads dead.
// A pane just launched shows the shell until the engine takes the foreground.
const launchGrace = 30 * time.Second

// liveIDSet returns the set of pane ids in live, whether the pane runs or is dead and kept by remain-on-exit.
// A pane in this set is present in the window.
func liveIDSet(live []LivePane) map[string]bool {
	ids := make(map[string]bool, len(live))
	for _, p := range live {
		ids[p.ID] = true
	}
	return ids
}

// aliveIDSet returns the set of pane ids that are present and not dead.
// A pane that runs only its shell counts as healthy here.
// Strand liveness is a stricter judgment that discounts shell-only panes past the launch grace.
func aliveIDSet(live []LivePane) map[string]bool {
	ids := make(map[string]bool, len(live))
	for _, p := range live {
		if !p.Dead {
			ids[p.ID] = true
		}
	}
	return ids
}

// engineAliveIDs returns the set of pane ids in present whose strand's engine still runs.
// A dead pane is never in it, nor is a shell-only pane past the launch grace.
// A pane is shell-only when checkShell is true and both its commands are known, not empty, and name the same shell.
// It is past the grace when age reports its first process at least the launch grace old.
// An age that cannot be read counts as inside the grace, so a failed read never reads a pane dead.
func engineAliveIDs(present []LivePane, age func(pid int) (time.Duration, bool), checkShell bool) map[string]bool {
	ids := make(map[string]bool, len(present))
	for _, p := range present {
		if p.Dead {
			continue
		}
		if checkShell && p.StartCommand != "" && p.CurrentCommand != "" && shellBaseName(p.StartCommand) == shellBaseName(p.CurrentCommand) {
			if paneAge, ok := age(p.PID); ok && paneAge >= launchGrace {
				continue
			}
		}
		ids[p.ID] = true
	}
	return ids
}

// shellBaseName returns the executable name of a pane command.
// It trims spaces and one pair of surrounding quotes.
// It takes the base name of the first word and drops one leading '-'.
// So the login shell "-bash" and the pin "/bin/bash" (or "\"/usr/bin/zsh -l\"") name the same shell.
func shellBaseName(command string) string {
	command = strings.TrimSpace(command)
	if len(command) >= 2 && (command[0] == '"' || command[0] == '\'') && command[len(command)-1] == command[0] {
		command = command[1 : len(command)-1]
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(filepath.Base(fields[0]), "-")
}

// DownCause names why a strand reads not live.
type DownCause string

// The causes a strand reads not live for.
const (
	// DownPaneDead is a strand whose pane the session lists as dead.
	DownPaneDead DownCause = "pane-dead"
	// DownPaneUnlisted is a strand whose pane no listing carries, or that is bound to no pane.
	DownPaneUnlisted DownCause = "pane-unlisted"
	// DownPanePlacementUnread is a strand whose own-window pane is missing from the session,
	// and whose lookup across the reed server failed, so the pane may sit in another session or be gone.
	DownPanePlacementUnread DownCause = "pane-placement-unread"
	// DownPaneElsewhere is a strand whose pane sits in another session of the reed server.
	DownPaneElsewhere DownCause = "pane-elsewhere"
	// DownStartShell is a strand whose pane shows the shell it started with in the foreground past the launch grace.
	DownStartShell DownCause = "start-shell"
)

// downCause returns why the strand bound to paneID reads not live, and empty for a live strand.
// aliveIDs holds the panes whose engine runs.
// runningIDs holds the present panes that are not dead, and presentIDs holds every present pane.
// elsewhere is the placement of the pane in another session, empty when it sits in none.
// placementUnread reports that the pane's placement was looked up and the lookup failed.
func downCause(paneID string, aliveIDs, runningIDs, presentIDs map[string]bool, elsewhere string, placementUnread bool) DownCause {
	switch {
	case aliveIDs[paneID]:
		return ""
	case elsewhere != "":
		return DownPaneElsewhere
	case placementUnread:
		return DownPanePlacementUnread
	case !presentIDs[paneID]:
		return DownPaneUnlisted
	case !runningIDs[paneID]:
		return DownPaneDead
	default:
		return DownStartShell
	}
}

// engineAliveIDSet returns the set of pane ids whose strand's engine still runs.
// The shell-only rule is skipped on Windows, where a PowerShell cmdlet runs inside the shell.
func (e *Engine) engineAliveIDSet(present []LivePane) map[string]bool {
	return engineAliveIDs(present, e.paneAge, runtime.GOOS != "windows")
}
