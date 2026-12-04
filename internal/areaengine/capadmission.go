// capadmission.go judges which processes the supervisor may move into a memory-capped scope of its area.

package areaengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// statFile is the proc file that names a process's parent.
const statFile = "stat"

// CapAdmission refuses to cap the memory of the process pid unless all of these hold:
// it carries a seccomp filter, it descends from the process supervisorPID,
// and it sits in a pane or run scope of the area of the hub keyed hubKey, or in that area's supervisor scope.
// In the supervisor scope, the processes launcherPID and serverPID are refused.
// A serverPID of 0 or below means the tmux server cannot be told, and then every process of that scope is refused.
// The error names the check that failed.
// The caller holds a pidfd of pid across the call, so the checks name one process.
func (p Proc) CapAdmission(pid, supervisorPID, launcherPID, serverPID int, hubKey string) error {
	filters, err := p.seccompFilters(pid)
	if err != nil {
		return fmt.Errorf("area: cannot read the seccomp filters of process %d: %w", pid, err)
	}
	if filters < 1 {
		return fmt.Errorf("area: process %d carries no seccomp filter, so it is no process of the area", pid)
	}
	if err := p.descendsFrom(pid, supervisorPID); err != nil {
		return err
	}
	scope, err := p.scope(pid)
	if err != nil {
		return fmt.Errorf("area: cannot read the scope of process %d: %w", pid, err)
	}
	scope = strings.TrimSuffix(scope, deletedSuffix)
	if scope == SupervisorScope(hubKey) {
		switch {
		case pid == launcherPID:
			return fmt.Errorf("area: process %d is the area's launcher, which no cap moves", pid)
		case serverPID <= 0:
			return fmt.Errorf("area: process %d sits in the supervisor's scope, and the area's tmux server cannot be told from it", pid)
		case pid == serverPID:
			return fmt.Errorf("area: process %d is the area's tmux server, which no cap moves", pid)
		}
		return nil
	}
	kind, found := kindOfScope(scope, hubKey)
	if !found {
		return fmt.Errorf("area: process %d sits in the scope %s, which is no scope of the area", pid, scope)
	}
	if kind == KindAttach {
		return fmt.Errorf("area: process %d sits in the attach scope %s, which no cap moves a process out of", pid, scope)
	}
	return nil
}

// descendsFrom refuses unless the parent chain of pid reaches ancestor.
func (p Proc) descendsFrom(pid, ancestor int) error {
	seen := map[int]bool{}
	for current := pid; !seen[current]; {
		seen[current] = true
		parent, err := p.parentPID(current)
		if err != nil {
			return fmt.Errorf("area: cannot tell whether process %d descends from the supervisor: %w", pid, err)
		}
		if parent == ancestor {
			return nil
		}
		if parent <= 1 {
			break
		}
		current = parent
	}
	return fmt.Errorf("area: process %d does not descend from the supervisor, process %d", pid, ancestor)
}

// parentPID answers the parent of the process pid, field 4 of its stat file.
func (p Proc) parentPID(pid int) (int, error) {
	path := filepath.Join(p.Root, strconv.Itoa(pid), statFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("area: read %s: %w", path, err)
	}
	// The command name in field 2 may hold spaces or parentheses, so count fields after the last ')'.
	stat := string(data)
	end := strings.LastIndexByte(stat, ')')
	fields := strings.Fields(stat[end+1:])
	if end < 0 || len(fields) < 2 {
		return 0, fmt.Errorf("area: %s is no stat line", path)
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, fmt.Errorf("area: %s names the parent %q, which is no pid: %w", path, fields[1], err)
	}
	return parent, nil
}
