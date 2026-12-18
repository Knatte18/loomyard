// proc.go holds the kit's read-only /proc probes for processes and the recognizer for a reed watchdog daemon.
// Each probe reports nothing where /proc does not exist.

package testmain

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Pids returns every numeric entry under /proc.
func Pids() []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	pids := make([]int, 0, len(entries))
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// ProcArgv reads pid's argv from /proc/<pid>/cmdline.
// The bool is false when the process is gone or unreadable;
// a process with an empty command line answers a nil slice and true.
func ProcArgv(pid int) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return nil, false
	}
	trimmed := strings.TrimSuffix(string(raw), "\x00")
	if trimmed == "" {
		return nil, true
	}
	return strings.Split(trimmed, "\x00"), true
}

// ProcCwd reads pid's current working directory from the /proc/<pid>/cwd link.
func ProcCwd(pid int) (string, bool) {
	return readProcLink(pid, "cwd")
}

// ProcExe reads pid's executable path from the /proc/<pid>/exe link.
func ProcExe(pid int) (string, bool) {
	return readProcLink(pid, "exe")
}

// procStatFields returns the fields of /proc/<pid>/stat after the command name: state, ppid, pgrp, session and on.
// The command name in field 2 may hold spaces or parentheses, so the fields are counted after the last ')'.
// The bool is false when the process is gone or its stat cannot be parsed.
func procStatFields(pid int) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return nil, false
	}
	stat := string(raw)
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return nil, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 4 {
		return nil, false
	}
	return fields, true
}

// procSession reads pid's session id, field 6 of /proc/<pid>/stat.
// The bool is false when the process is gone or its stat cannot be parsed.
func procSession(pid int) (int, bool) {
	fields, ok := procStatFields(pid)
	if !ok {
		return 0, false
	}
	session, err := strconv.Atoi(fields[3])
	if err != nil {
		return 0, false
	}
	return session, true
}

// procStartTicks reads pid's start time in clock ticks since boot, field 22 of /proc/<pid>/stat.
// The bool is false when the process is gone or its stat cannot be parsed.
func procStartTicks(pid int) (uint64, bool) {
	fields, ok := procStatFields(pid)
	if !ok || len(fields) < 20 {
		return 0, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return ticks, true
}

// ProcPPID reads pid's parent pid, field 4 of /proc/<pid>/stat.
// The bool is false when the process is gone or its stat cannot be parsed.
func ProcPPID(pid int) (int, bool) {
	fields, ok := procStatFields(pid)
	if !ok {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
}

// ProcState reads pid's state letter, field 3 of /proc/<pid>/stat.
// The bool is false when the process is gone or its stat cannot be parsed.
func ProcState(pid int) (string, bool) {
	fields, ok := procStatFields(pid)
	if !ok {
		return "", false
	}
	return fields[0], true
}

// ProcComm reads pid's command name from /proc/<pid>/comm, without its trailing newline.
// The bool is false when the process is gone or unreadable.
func ProcComm(pid int) (string, bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm"))
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(string(raw), "\n"), true
}

func readProcLink(pid int, name string) (string, bool) {
	target, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), name))
	if err != nil {
		return "", false
	}
	return target, true
}

// IsWatchdog reports whether argv is a `lym reed watchdog` daemon: an adjacent `reed`, `watchdog` pair.
// The daemon detaches into its own session and idles out on its own production schedule,
// so it outlives the test that spawned it.
func IsWatchdog(argv []string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "reed" && argv[i+1] == "watchdog" {
			return true
		}
	}
	return false
}
