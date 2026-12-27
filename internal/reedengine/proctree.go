// proctree.go holds the build-tag-free process-tree logic: /proc stat and auxiliary vector parsing, process ages,
// descendant closures over a pid-to-ppid map, and socket cmdline matching.
// None of it touches the OS, so it is unit-testable on the Windows host.

package reedengine

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ProcCmdline is one process's pid and parsed argv.
type ProcCmdline struct {
	PID  int
	Argv []string
}

// socketServer is one live process that serves a `-L` key.
type socketServer struct {
	PID int
	// StartTime tells the process from a later one under the same pid; empty where it cannot be read.
	StartTime string
	// SocketPath is the path of the socket the process listens on, whether or not the file still exists.
	SocketPath string
	// HostsNone is true only for a process proven to host no session when it was found.
	// A multiplexer's unclaimed standby server is such a process.
	HostsNone bool
}

// unixListenFlag is the bit of the flags column of /proc/net/unix that marks a listening socket.
const unixListenFlag = 0x10000

// listeningSocketPaths returns the path of each listening socket in the content of a /proc/net/unix table, by inode.
// A socket with no path is left out.
func listeningSocketPaths(table string) map[string]string {
	paths := make(map[string]string)
	for line := range strings.Lines(table) {
		// The columns are Num, RefCount, Protocol, Flags, Type, St, Inode and Path, and only Path may hold spaces.
		rest := strings.TrimSuffix(line, "\n")
		var columns []string
		for len(columns) < 7 {
			column, after, found := strings.Cut(strings.TrimLeft(rest, " "), " ")
			if !found {
				break
			}
			columns, rest = append(columns, column), after
		}
		if len(columns) < 7 {
			continue
		}
		flags, err := strconv.ParseUint(columns[3], 16, 64)
		if err == nil && flags&unixListenFlag != 0 && rest != "" {
			paths[columns[6]] = rest
		}
	}
	return paths
}

// parseStat extracts the parent pid (field 4) and the session id (field 6) from /proc/<pid>/stat.
// A comm with embedded parens or spaces parses.
func parseStat(stat string) (ppid, session int, err error) {
	idx := strings.LastIndex(stat, ")")
	if idx == -1 {
		return 0, 0, fmt.Errorf("parse stat line: no closing paren found: %q", stat)
	}
	fields := strings.Fields(stat[idx+1:])
	if len(fields) < 4 {
		return 0, 0, fmt.Errorf("parse stat line: expected state, ppid, pgrp and session after comm, got %d fields: %q", len(fields), stat)
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse stat line: non-numeric ppid %q: %w", fields[1], err)
	}
	session, err = strconv.Atoi(fields[3])
	if err != nil {
		return 0, 0, fmt.Errorf("parse stat line: non-numeric session %q: %w", fields[3], err)
	}
	return ppid, session, nil
}

// processAge returns how long a process has run, from the system uptime and the process's /proc/<pid>/stat line.
// uptime is the content of /proc/uptime, whose first field is the seconds since boot;
// the process start time is field 22 of stat, in clock ticks since boot, and ticksPerSecond converts it.
// A comm with embedded parens or spaces parses.
func processAge(uptime, stat string, ticksPerSecond int64) (time.Duration, error) {
	if ticksPerSecond <= 0 {
		return 0, fmt.Errorf("process age: non-positive clock tick rate %d", ticksPerSecond)
	}
	uptimeFields := strings.Fields(uptime)
	if len(uptimeFields) == 0 {
		return 0, fmt.Errorf("process age: empty uptime")
	}
	uptimeSeconds, err := strconv.ParseFloat(uptimeFields[0], 64)
	if err != nil {
		return 0, fmt.Errorf("process age: non-numeric uptime %q: %w", uptimeFields[0], err)
	}
	idx := strings.LastIndex(stat, ")")
	if idx == -1 {
		return 0, fmt.Errorf("process age: no closing paren found in stat: %q", stat)
	}
	// Field 3 (state) is the first after comm, so field 22 is index 19.
	fields := strings.Fields(stat[idx+1:])
	if len(fields) < 20 {
		return 0, fmt.Errorf("process age: expected 20 fields after comm, got %d: %q", len(fields), stat)
	}
	startTicks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("process age: non-numeric start time %q: %w", fields[19], err)
	}
	startSeconds := float64(startTicks) / float64(ticksPerSecond)
	if startSeconds > uptimeSeconds {
		return 0, fmt.Errorf("process age: start %.2fs is later than uptime %.2fs", startSeconds, uptimeSeconds)
	}
	return time.Duration((uptimeSeconds - startSeconds) * float64(time.Second)), nil
}

// auxvClockTicksKey is the ELF auxiliary vector key AT_CLKTCK, the kernel's clock tick rate.
const auxvClockTicksKey = 17

// defaultClockTicksPerSecond is the rate a C library reports when the auxiliary vector holds no AT_CLKTCK entry.
const defaultClockTicksPerSecond = 100

// clockTicksFromAuxv returns the clock tick rate that the auxiliary vector auxv declares.
// The rate is the unit of a /proc/<pid>/stat start time.
// Do not read the rate through cgo: a cgo file would bake the checkout path into the cached build output.
// It returns defaultClockTicksPerSecond when auxv holds no positive AT_CLKTCK entry, as sysconf(_SC_CLK_TCK) does.
func clockTicksFromAuxv(auxv [][2]uintptr) int64 {
	for _, entry := range auxv {
		if entry[0] == auxvClockTicksKey && entry[1] > 0 {
			return int64(entry[1])
		}
	}
	return defaultClockTicksPerSecond
}

// descendantClosure returns roots plus every transitive descendant.
func descendantClosure(pidToPPID map[int]int, roots []int) []int {
	accepted := make(map[int]bool, len(roots))
	for _, r := range roots {
		accepted[r] = true
	}
	maxPasses := len(pidToPPID) + 1
	for pass := 0; pass < maxPasses; pass++ {
		changed := false
		for pid, ppid := range pidToPPID {
			if accepted[pid] {
				continue
			}
			if accepted[ppid] {
				accepted[pid] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	out := make([]int, 0, len(accepted))
	for pid := range accepted {
		out = append(out, pid)
	}
	return out
}

// matchSocketCmdlines returns the pids whose argv names the binary (by base name) and an adjacent "-L" socket pair.
func matchSocketCmdlines(procs []ProcCmdline, binary, socket string) []int {
	var out []int
	for _, p := range procs {
		if argvNamesBinaryAndSocket(p.Argv, binary, socket) {
			out = append(out, p.PID)
		}
	}
	return out
}

// argvNamesBinaryAndSocket reports whether argv contains binary (by base name) and an adjacent "-L" socket pair.
func argvNamesBinaryAndSocket(argv []string, binary, socket string) bool {
	wantBase := filepath.Base(binary)
	hasBinary := false
	hasSocket := false
	for i, arg := range argv {
		if filepath.Base(arg) == wantBase {
			hasBinary = true
		}
		if arg == "-L" && i+1 < len(argv) && argv[i+1] == socket {
			hasSocket = true
		}
	}
	return hasBinary && hasSocket
}
