// proctree_windows.go implements the process-tree probes for Windows through the configured shell's Win32_Process table.
// That table is the only reliable tmux-server liveness and parent-walk signal here.
// Every tmux CLI probe exits the same with or without a server, so the CLI cannot serve as that signal.

package reedengine

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// descendantClosurePIDs expands roots to their transitive descendants.
// The full subtree matters, because the shell nests below the launcher.
// Falls back to bare roots on probe failure.
func (e *Engine) descendantClosurePIDs(roots []int) []int {
	if len(roots) == 0 {
		return nil
	}
	rootLiterals := make([]string, len(roots))
	for i, pid := range roots {
		rootLiterals[i] = strconv.Itoa(pid)
	}
	script := fmt.Sprintf(`$roots=@(%s)
$all=Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId
$acc=New-Object System.Collections.Generic.HashSet[int]
foreach($r in $roots){[void]$acc.Add([int]$r)}
$changed=$true
while($changed){$changed=$false;foreach($p in $all){if($acc.Contains([int]$p.ParentProcessId) -and -not $acc.Contains([int]$p.ProcessId)){[void]$acc.Add([int]$p.ProcessId);$changed=$true}}}
$acc`, strings.Join(rootLiterals, ","))
	logger.Debug("reedengine: spawning process-tree probe", "shell", e.cfg.Shell, "roots", roots)
	out, err := exec.Command(e.cfg.Shell, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return roots
	}
	var pids []int
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return roots
	}
	return pids
}

// PaneProcessAge returns 0 and false: Windows needs no pane age.
func PaneProcessAge(pid int) (time.Duration, bool) {
	return 0, false
}

// sessionMemberPIDs returns nil: Windows has no POSIX sessions,
// so a pane's processes are found only as its descendants.
func sessionMemberPIDs(sessions []int) []int {
	return nil
}

// tmuxProcessName returns the Windows process-table Name for binary: its base name, with ".exe" added if absent.
func tmuxProcessName(binary string) string {
	name := filepath.Base(binary)
	if !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return name
}

// warmHelperName is the session name psmux starts its idle helper under, which never hosts a session of a caller's.
const warmHelperName = "__warm__"

// askForNewSocket returns errors.ErrUnsupported: the multiplexer keeps no socket file on Windows.
func askForNewSocket(socketServer) error {
	return errors.ErrUnsupported
}

// socketServers returns the processes on this engine's socket, each with the path this engine resolves the key to.
// It returns an error when the query fails, so a caller can tell a failed query from no server.
func (e *Engine) socketServers() ([]socketServer, error) {
	// The Name filter must match the configured binary: any other name finds no server,
	// so the probe reports the socket as clear and the server leaks.
	script := fmt.Sprintf(
		`Get-CimInstance Win32_Process -Filter "Name='%s'" | Where-Object { $_.CommandLine -match [regex]::Escape('-L %s') } | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }`,
		tmuxProcessName(e.cfg.Tmux),
		e.Socket(),
	)
	logger.Debug("reedengine: spawning process-tree probe", "shell", e.cfg.Shell, "socket", e.Socket())
	out, err := exec.Command(e.cfg.Shell, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, fmt.Errorf("query the process table for socket %s: %w", e.Socket(), err)
	}
	var servers []socketServer
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, commandLine, _ := strings.Cut(strings.TrimSpace(line), " ")
		pid, err := strconv.Atoi(id)
		if err == nil && pid > 0 {
			servers = append(servers, socketServer{PID: pid, SocketPath: resolvedSocketPath(e.Socket()), HostsNone: strings.Contains(commandLine, warmHelperName)})
		}
	}
	return servers, nil
}
