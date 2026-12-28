// proctree_linux.go implements the process-tree probes for Linux by reading the kernel's process table under /proc.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/proc"
)

// PaneProcessAge returns the elapsed time of the process pid.
// It answers false for a pid of 0 or below and for anything unreadable.
func PaneProcessAge(pid int) (time.Duration, bool) {
	if pid <= 0 {
		return 0, false
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	// An unreadable auxiliary vector leaves the default clock-tick rate.
	auxv, _ := unix.Auxv()
	age, err := processAge(string(uptime), string(stat), clockTicksFromAuxv(auxv))
	if err != nil {
		return 0, false
	}
	return age, true
}

// descendantClosurePIDs expands roots to transitive descendants.
// Degrades to bare roots on read failure.
func (e *Engine) descendantClosurePIDs(roots []int) []int {
	if len(roots) == 0 {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return roots
	}
	pidToPPID := make(map[int]int, len(entries))
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			// /proc holds many non-numeric entries (self, cpuinfo, ...);
			// skip them rather than treating them as a read failure.
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			// A pid can exit between the ReadDir snapshot and this read —
			// a benign race, not a fatal condition for the whole probe.
			continue
		}
		ppid, _, err := parseStat(string(stat))
		if err != nil {
			continue
		}
		pidToPPID[pid] = ppid
	}
	if len(pidToPPID) == 0 {
		return roots
	}
	return descendantClosure(pidToPPID, roots)
}

// sessionMemberPIDs returns every process whose session id is one of sessions.
// Returns nil on read failure.
func sessionMemberPIDs(sessions []int) []int {
	if len(sessions) == 0 {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	wanted := make(map[int]bool, len(sessions))
	for _, sid := range sessions {
		wanted[sid] = true
	}
	var members []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		if _, session, err := parseStat(string(stat)); err == nil && wanted[session] {
			members = append(members, pid)
		}
	}
	return members
}

// askForNewSocket sends server the signal on which tmux makes its socket file again.
// It signals only while the process is still the one that was found.
func askForNewSocket(server socketServer) error {
	if started, ok := proc.StartTime(server.PID); !ok || started != server.StartTime {
		return fmt.Errorf("tmux server %d is gone", server.PID)
	}
	return unix.Kill(server.PID, unix.SIGUSR1)
}

// socketServers returns the live tmux servers of this engine's `-L` key, whatever directory their sockets lie in.
// A server is a process that listens on a socket named for the key, so a client is none.
// It returns an error when the process table cannot be read, so a caller can tell a failed scan from no server.
// A process that exits mid-scan is skipped.
// So is a process of another real user, since tmux keeps its sockets per user.
// A process that stays alive with sockets that cannot be read is an error, since it may be a server.
func (e *Engine) socketServers() ([]socketServer, error) {
	pids, err := e.socketProcesses()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(e.serverGrace)
	var servers []socketServer
	for _, pid := range pids {
		started, err := settledStartTime(pid, deadline)
		if err != nil {
			return nil, fmt.Errorf("read the start time of process %d: %w", pid, err)
		}
		if started == "" {
			continue
		}
		path, err := settledSocketPath(pid, started, e.Socket(), deadline)
		if err != nil {
			return nil, fmt.Errorf("read the sockets of process %d: %w", pid, err)
		}
		if path != "" {
			servers = append(servers, socketServer{PID: pid, StartTime: started, SocketPath: path})
		}
	}
	return servers, nil
}

// settledStartTime returns the start time of the process pid, empty when the process has exited.
// A failed read counts only once deadline has passed with the process still listed.
func settledStartTime(pid int, deadline time.Time) (string, error) {
	for ; ; time.Sleep(serverProbePoll) {
		if started, ok := proc.StartTime(pid); ok {
			return started, nil
		}
		if processUnlisted(pid) {
			return "", nil
		}
		if !time.Now().Before(deadline) {
			return "", errors.New("its stat file cannot be read")
		}
	}
}

// processUnlisted reports whether the process table holds no entry for pid.
// A failed lookup for any other cause reports false, since the caller may be the one that cannot read.
func processUnlisted(pid int) bool {
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return errors.Is(err, os.ErrNotExist)
}

// settledSocketPath returns the path of the socket named key that the process pid, started at started, listens on.
// The path is empty when there is no such socket, the process is another real user's, or the process has exited.
// A failed read counts only once deadline has passed with the process still alive.
func settledSocketPath(pid int, started, key string, deadline time.Time) (string, error) {
	for ; ; time.Sleep(serverProbePoll) {
		path, err := ownListeningSocketPath(pid, key)
		if err == nil {
			return path, nil
		}
		// The kernel refuses the open files of a process that has given up its memory on its way out.
		// It goes on refusing them while the process is a zombie.
		current, ok := proc.StartTime(pid)
		exited := ok && current != started || !ok && processUnlisted(pid)
		if exited || proc.IsZombie(pid) || errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
			return "", nil
		}
		if !time.Now().Before(deadline) {
			return "", err
		}
	}
}

// ownListeningSocketPath returns the path of the socket named key that the process pid listens on.
// The path is empty when there is no such socket or the process is another real user's.
func ownListeningSocketPath(pid int, key string) (string, error) {
	uid, err := realUserID(pid)
	if err != nil || uid != os.Getuid() {
		return "", err
	}
	return listeningSocketPath(pid, key)
}

// realUserID returns the real user id of the process pid.
func realUserID(pid int) (int, error) {
	// The owner of /proc/<pid> will not do: it is root for a process that is not dumpable.
	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(status)) {
		if value, found := strings.CutPrefix(line, "Uid:"); found {
			if ids := strings.Fields(value); len(ids) > 0 {
				return strconv.Atoi(ids[0])
			}
		}
	}
	return 0, errors.New("its status names no user id")
}

// listeningSocketPath returns the path of the socket named key that the process pid listens on, empty when there is none.
func listeningSocketPath(pid int, key string) (string, error) {
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	table, err := os.ReadFile(filepath.Join(dir, "net", "unix"))
	if err != nil {
		return "", err
	}
	listening := listeningSocketPaths(string(table))
	descriptors, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		return "", err
	}
	for _, descriptor := range descriptors {
		target, err := os.Readlink(filepath.Join(dir, "fd", descriptor.Name()))
		if err != nil {
			// The descriptor was closed after the listing.
			continue
		}
		inode, isSocket := strings.CutPrefix(target, "socket:[")
		if path := listening[strings.TrimSuffix(inode, "]")]; isSocket && filepath.Base(path) == key {
			return path, nil
		}
	}
	return "", nil
}

// socketProcesses returns OS pids of the processes whose command line names this engine's `-L` key, clients included.
// It returns an error when /proc cannot be listed.
// A process that exits mid-scan is skipped.
func (e *Engine) socketProcesses() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("list /proc: %w", err)
	}
	var procs []ProcCmdline
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		// /proc/<pid>/cmdline is NUL-separated argv with a trailing NUL;
		// trim it before splitting, so the split does not yield a spurious empty trailing element.
		argv := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		procs = append(procs, ProcCmdline{PID: pid, Argv: argv})
	}
	return matchSocketCmdlines(procs, e.cfg.Tmux, e.Socket()), nil
}
