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

// warmHelperName is the session name psmux starts its standby server under.
// A new session may claim that server, which keeps the name on its command line while it hosts the session.
const warmHelperName = "__warm__"

// askForNewSocket returns errors.ErrUnsupported: the multiplexer keeps no socket file on Windows.
func askForNewSocket(socketServer) error {
	return errors.ErrUnsupported
}

// socketServers returns the processes on this engine's socket, each with the path this engine resolves the key to.
// It returns an error when the query fails, so a caller can tell a failed query from no server.
// A process is marked as hosting no session only when it is proven to be the unclaimed standby server.
// Its command line holds warmHelperName, and it owns the listening TCP port that the standby port file of the key names.
// No other port file of the key names that port.
// A claim writes a port file for its session with the same port, and can leave the standby file behind.
// A proof that cannot be read leaves the process unmarked.
func (e *Engine) socketServers() ([]socketServer, error) {
	// The Name filter must match the configured binary: any other name finds no server,
	// so the probe reports the socket as clear and the server leaks.
	script := fmt.Sprintf(
		`$standby=@()
$dir=Join-Path $env:USERPROFILE '.psmux'
$file=Join-Path $dir '%[2]s__%[3]s.port'
if(Test-Path -LiteralPath $file){try{$port=(Get-Content -LiteralPath $file -Raw -ErrorAction Stop) -as [int]
$claimed=@(Get-ChildItem -LiteralPath $dir -Filter '%[2]s__*.port' -ErrorAction Stop | Where-Object { $_.Name -ne '%[2]s__%[3]s.port' } | ForEach-Object { (Get-Content -LiteralPath $_.FullName -Raw -ErrorAction Stop) -as [int] })
if($port -and $claimed -notcontains $port){$standby=@(Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue).OwningProcess}}catch{$standby=@()}}
Get-CimInstance Win32_Process -Filter "Name='%[1]s'" | Where-Object { $_.CommandLine -match [regex]::Escape('-L %[2]s') } | ForEach-Object { "$($_.ProcessId) $([int]($_.CommandLine.Contains('%[3]s') -and $standby -contains $_.ProcessId))" }`,
		tmuxProcessName(e.cfg.Tmux),
		e.Socket(),
		warmHelperName,
	)
	logger.Debug("reedengine: spawning process-tree probe", "shell", e.cfg.Shell, "socket", e.Socket())
	out, err := exec.Command(e.cfg.Shell, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, fmt.Errorf("query the process table for socket %s: %w", e.Socket(), err)
	}
	var servers []socketServer
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, standby, _ := strings.Cut(strings.TrimSpace(line), " ")
		pid, err := strconv.Atoi(id)
		if err == nil && pid > 0 {
			servers = append(servers, socketServer{PID: pid, SocketPath: resolvedSocketPath(e.Socket()), HostsNone: standby == "1"})
		}
	}
	return servers, nil
}
