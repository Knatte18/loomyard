// remotecontrol.go holds the RC button's pane mark.
// The mark shows that an agent's session recorded its remote control connecting.
// It holds the engine-less pane read a click on the RC button runs.
// It also holds the engine ops that read a named strand's mark and set the mark once a session's connection is recorded.

package reedengine

import (
	"fmt"
	"strings"
)

// remoteControlPaneOption is the pane user option marking that the pane's session recorded its remote control connecting.
// A request the provider refused sets no mark.
// The RC button is lit while the window's active pane carries it, and the mark dies with the pane.
const remoteControlPaneOption = "@lym_rc"

// remoteControlPaneMark is the value remoteControlPaneOption holds while it is set.
const remoteControlPaneMark = "1"

// AgentPane is the pane a click on the RC button acts on: the clicking client's active pane.
type AgentPane struct {
	// PaneID is the pane's tmux id.
	PaneID string
	// StrandName is the full name of the strand the pane runs, empty when it runs none.
	StrandName string
	// RemoteControlOn reports that the pane carries the RC mark.
	RemoteControlOn bool
}

// ClientAgentPane reads the active pane of client on the tmux server at socketPath.
// It reads nothing of reed's beyond the pane's own options.
func ClientAgentPane(tmuxPath, socketPath, client string) (AgentPane, error) {
	return clientAgentPaneVia(newTmuxCmdForSocketPath(tmuxPath, socketPath), client)
}

// clientAgentPaneVia reads the active pane of client's own session over cmd, so a test can replace the tmux command.
func clientAgentPaneVia(cmd TmuxCmd, client string) (AgentPane, error) {
	fields, err := readClientFormatsVia(cmd, client, "#{pane_id}", "#{"+strandNamePaneOption+"}", "#{"+remoteControlPaneOption+"}")
	if err != nil {
		return AgentPane{}, fmt.Errorf("reed: read the active pane of client %q: %w", client, err)
	}
	if fields[0] == "" {
		return AgentPane{}, fmt.Errorf("reed: client %q shows no active pane", client)
	}
	return AgentPane{PaneID: fields[0], StrandName: fields[1], RemoteControlOn: fields[2] != ""}, nil
}

// strandRemoteControlFormat is the list-panes row a strand's RC mark is read from: the strand's name, a tab, the mark.
const strandRemoteControlFormat = "#{" + strandNamePaneOption + "}\t#{" + remoteControlPaneOption + "}"

// StrandRemoteControl reports whether a pane on this engine's tmux server runs the strand strandName.
// It also reports whether that pane carries the RC mark.
// It reads every session of the server, so it finds a strand of any worktree of the hub.
// A server that is not running runs no strand.
func (e *Engine) StrandRemoteControl(strandName string) (running, marked bool, err error) {
	return strandRemoteControlVia(e.tmux, strandName)
}

// strandRemoteControlVia reads the RC mark of strandName's pane over cmd, so a test can replace the tmux command.
func strandRemoteControlVia(cmd TmuxCmd, strandName string) (running, marked bool, err error) {
	out, err := cmd.output("list-panes", "-a", "-F", strandRemoteControlFormat)
	switch {
	case IsNoServer(err):
		return false, false, nil
	case err != nil:
		return false, false, fmt.Errorf("reed: list the panes to read the RC mark of %s: %w", strandName, err)
	}
	for _, line := range strings.Split(out, "\n") {
		name, mark, _ := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		if name == strandName {
			return true, mark != "", nil
		}
	}
	return false, false, nil
}

// markPaneRemoteControlOnVia sets the RC mark on paneID over cmd, so a test can replace the tmux command.
func markPaneRemoteControlOnVia(cmd TmuxCmd, paneID string) error {
	if err := cmd.run("set-option", "-p", "-t", paneID, remoteControlPaneOption, remoteControlPaneMark); err != nil {
		return fmt.Errorf("reed: set the RC mark on pane %s: %w", paneID, err)
	}
	return nil
}

// MarkRemoteControlOn sets the RC mark on the live pane of the strand guid in this session.
// Its caller calls it once the strand's session records its remote control connecting,
// so the RC button shows the strand lit.
// Nothing is persisted: a failed call returns an error for the caller to log.
func (e *Engine) MarkRemoteControlOn(guid string) error {
	return e.withOpLock(func() error {
		if err := e.requireSessionLocked(); err != nil {
			return err
		}
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		paneID, err := e.resolvePaneInThisSessionLocked(st, guid)
		if err != nil {
			return err
		}
		return markPaneRemoteControlOnVia(e.tmux, paneID)
	})
}
