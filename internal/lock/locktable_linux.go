// locktable_linux.go reads which files running processes hold locked, and who waits for them, from /proc.

package lock

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// lockTableBelow returns the exclusive file locks held on files below root, an absolute path with no symlink in it.
// A process that ends during the read, or whose open files the caller may not read, counts as holding none.
func lockTableBelow(root string) ([]lockEntry, error) {
	table, err := os.ReadFile("/proc/locks")
	if err != nil {
		return nil, fmt.Errorf("lock: read the kernel's lock table: %w", err)
	}
	var holders []int
	waiters := map[string][]int{}
	for text := range strings.Lines(string(table)) {
		line, ok := parseLockLine(text)
		switch {
		case !ok:
		case line.waits:
			if !slices.Contains(waiters[line.file], line.pid) {
				waiters[line.file] = append(waiters[line.file], line.pid)
			}
		case line.exclusive && !slices.Contains(holders, line.pid):
			holders = append(holders, line.pid)
		}
	}
	var entries []lockEntry
	for _, pid := range holders {
		for path, file := range exclusiveLocksOf(pid, root) {
			entries = append(entries, lockEntry{path: path, pid: pid, waiters: waiters[file]})
		}
	}
	return entries, nil
}

// exclusiveLocksOf returns the files below root that the process pid holds an exclusive lock on.
// Each path maps to the name the kernel's lock table gives the file.
func exclusiveLocksOf(pid int, root string) map[string]string {
	processDir := filepath.Join("/proc", strconv.Itoa(pid))
	// ReadDir returns the entries it read before a failure, so those are used either way.
	descriptors, _ := os.ReadDir(filepath.Join(processDir, "fd"))
	locked := map[string]string{}
	for _, descriptor := range descriptors {
		path, err := os.Readlink(filepath.Join(processDir, "fd", descriptor.Name()))
		if err != nil || !strings.HasPrefix(path, root+"/") {
			continue
		}
		info, err := os.ReadFile(filepath.Join(processDir, "fdinfo", descriptor.Name()))
		if err != nil {
			continue
		}
		for text := range strings.Lines(string(info)) {
			lockText, isLock := strings.CutPrefix(text, "lock:")
			if !isLock {
				continue
			}
			if line, ok := parseLockLine(lockText); ok && line.exclusive && line.pid == pid {
				locked[path] = line.file
			}
		}
	}
	return locked
}

// lockLine is one line of the kernel's lock table about a whole-file lock.
type lockLine struct {
	// waits reports that the process waits for the lock and does not hold it.
	waits     bool
	exclusive bool
	pid       int
	// file names the locked file by its device and inode numbers.
	file string
}

// parseLockLine reads a line such as `5: -> FLOCK  ADVISORY  WRITE 4044065 103:02:45482245 0 EOF`.
// It reports false for a lock of another kind and for one of a process the caller does not see.
func parseLockLine(text string) (lockLine, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return lockLine{}, false
	}
	fields = fields[1:]
	waits := len(fields) > 0 && fields[0] == "->"
	if waits {
		fields = fields[1:]
	}
	if len(fields) < 5 || fields[0] != "FLOCK" {
		return lockLine{}, false
	}
	pid, err := strconv.Atoi(fields[3])
	if err != nil || pid <= 0 {
		return lockLine{}, false
	}
	return lockLine{waits: waits, exclusive: fields[2] == "WRITE", pid: pid, file: fields[4]}, true
}
