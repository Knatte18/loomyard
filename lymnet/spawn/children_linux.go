// children_linux.go detaches a child, adopts the children of a re-executed process and reads a process's start time.

package spawn

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// Detach configures cmd to run in a new session and survive its parent's exit.
// The new session also leaves it unaffected by the parent's signal handling.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// StartTime returns the start time of the process identified by pid, which tells it apart from a later holder of the pid.
// It is field 22 of /proc/<pid>/stat, in clock ticks since boot.
// It reports false when the process does not exist or its stat cannot be parsed.
func StartTime(pid int) (string, bool) {
	fields, ok := statFieldsAfterName(pid)
	if !ok {
		return "", false
	}
	// The remainder starts at field 3, so field 22 is the 20th entry.
	return fields[19], true
}

// AdoptChildren waits in the background on every child the calling process has, and returns their pids.
// A process that re-execs itself keeps its children but loses the goroutines that waited on them,
// so the new image calls it before it starts a child of its own:
// every child it finds then is one the replaced image started.
// Calling it after the process has started a child of its own races the wait on that child.
func AdoptChildren() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("spawn: list /proc: %w", err)
	}
	self := strconv.Itoa(os.Getpid())
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// The remainder starts at field 3, so the parent is its 2nd entry.
		fields, ok := statFieldsAfterName(pid)
		if !ok || fields[1] != self {
			continue
		}
		child, err := os.FindProcess(pid)
		if err != nil {
			continue
		}
		logLine("spawn: adopted a process", "pid", pid)
		go func() { _, _ = child.Wait() }()
		pids = append(pids, pid)
	}
	return pids, nil
}

// statFieldsAfterName returns the fields of /proc/<pid>/stat from field 3 on, through at least field 22.
func statFieldsAfterName(pid int) ([]string, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, false
	}
	// The command name in field 2 may hold spaces or parentheses, so count fields after the last ')'.
	stat := string(data)
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return nil, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 {
		return nil, false
	}
	return fields, true
}
