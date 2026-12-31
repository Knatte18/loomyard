// envmarker_linux.go finds processes by an entry of their environment, read from /proc.
// It also reads what one process was started with: a variable of its environment and its command line.

package proc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// environRecordLimit is how long a scan waits in all for processes that are just starting their program.
	environRecordLimit = 10 * time.Second
	// environRecordPoll is the pause between two reads of such a process.
	environRecordPoll = time.Millisecond
	// environRereadLimit is how often an environment that is empty despite a recorded range is read again at once.
	environRereadLimit = 10
)

// environState says what one read of a process's environment tells.
type environState int

const (
	// environFinal means that the read gave the environment the process has.
	environFinal environState = iota
	// environStarting means that the process was starting a program that has not recorded its environment.
	environStarting
	// environEmptyInRange means that the environment read as empty although its recorded range is not.
	environEmptyInRange
)

// PIDsWithEnv returns every process whose environment holds entry, a whole `NAME=value` string.
// A process keeps the environment it started with, so a marker set for a run follows each of its processes.
// That includes one that left the run's process tree, and one whose start has only just returned.
// A process whose environment the caller may not read, or that ends during the scan, is skipped.
// So is one that takes more than ten seconds to start its program.
func PIDsWithEnv(entry string) ([]int, error) {
	var pids []int
	err := scanEnvirons(func(pid int, environ []byte) {
		if environHolds(environ, entry) {
			pids = append(pids, pid)
		}
	})
	return pids, err
}

// PIDsByEnv returns the value of the variable name for every process whose environment holds it, by pid.
// Only a process of the caller's own PID namespace counts, so none that a container or a tent holds does.
// It skips the processes that PIDsWithEnv skips, and one whose namespace the caller may not read.
func PIDsByEnv(name string) (map[int]string, error) {
	own, known := PIDNamespace()
	if !known {
		return nil, errors.New("proc: the caller's own PID namespace cannot be read")
	}
	values := map[int]string{}
	err := scanEnvirons(func(pid int, environ []byte) {
		value, found := environValue(environ, name)
		if !found {
			return
		}
		if namespace, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/pid"); err == nil && namespace == own {
			values[pid] = value
		}
	})
	return values, err
}

// scanEnvirons calls visit with the environment of each process, as NUL-terminated entries.
// A process that takes too long to start its program is left out.
func scanEnvirons(visit func(pid int, environ []byte)) error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return fmt.Errorf("proc: list /proc: %w", err)
	}
	var starting []int
	for _, dirEntry := range entries {
		pid, err := strconv.Atoi(dirEntry.Name())
		if err != nil {
			continue
		}
		if environ, recorded := readEnviron(pid); recorded {
			visit(pid, environ)
		} else {
			starting = append(starting, pid)
		}
	}
	for deadline := time.Now().Add(environRecordLimit); len(starting) > 0 && time.Now().Before(deadline); {
		time.Sleep(environRecordPoll)
		starting = slices.DeleteFunc(starting, func(pid int) bool {
			environ, recorded := readEnviron(pid)
			if recorded {
				visit(pid, environ)
			}
			return recorded
		})
	}
	return nil
}

// StartedWithEnv returns the value of the variable name in the environment the process pid started with.
// It reports false when that holds no such variable or cannot be read.
func StartedWithEnv(pid int, name string) (string, bool) {
	environ, _ := readEnviron(pid)
	return environValue(environ, name)
}

// environValue returns the value of the variable name in environ, NUL-terminated entries, and whether it is there.
func environValue(environ []byte, name string) (string, bool) {
	for field := range bytes.SplitSeq(environ, []byte{0}) {
		if value, found := bytes.CutPrefix(field, []byte(name+"=")); found {
			return string(value), true
		}
	}
	return "", false
}

// Arguments returns the command line of the process pid, its program name first.
// It is empty for a process that is gone or that has none.
func Arguments(pid int) []string {
	line, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(line) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(line), "\x00"), "\x00")
}

// readEnviron returns the environment of the process identified by pid, as NUL-terminated entries.
// It reports false when the process was starting a program, so its environment must be read again.
// The environment is empty for a process that has none, is gone or may not be read by the caller.
// It is also empty for a process that may have released the memory that held it.
func readEnviron(pid int) ([]byte, bool) {
	// An exec that replaces the memory under a read leaves it empty once, so a next read gives another answer.
	// A process that released the memory reads as empty every time, and waiting for it would be in vain.
	for reread := 0; reread <= environRereadLimit; reread++ {
		environ, state := readEnvironOnce(pid)
		if state != environEmptyInRange {
			return environ, state == environFinal
		}
	}
	return nil, true
}

// readEnvironOnce reads the environment of the process identified by pid once.
// It returns what the read gave, as NUL-terminated entries, and what that tells.
func readEnvironOnce(pid int) ([]byte, environState) {
	path := "/proc/" + strconv.Itoa(pid) + "/environ"
	environ, err := readInOneCall(path)
	// The kernel may refuse a caller without privileges its own process for a moment during an exec.
	if errors.Is(err, os.ErrPermission) && runsAsCaller(pid) {
		if loadingProgram(pid) {
			return nil, environStarting
		}
		// The exec may have ended since the refusal.
		environ, err = readInOneCall(path)
	}
	if err != nil || len(environ) > 0 {
		return environ, environFinal
	}
	// An exec closes the close-on-exec files, which tells the parent that the start succeeded.
	// Only later does it record where the environment lies.
	// Until then environ reads as empty, and it also does when an exec replaces the memory under the read.
	// The remainder starts at field 3, so field 23 (virtual memory) is entry 20 and field 26 (start of code) is entry 23.
	// Fields 50 and 51 (start and end of the environment) are entries 47 and 48.
	fields, ok := statFieldsAfterName(pid)
	// A kernel thread and a zombie have no memory, and never get an environment.
	if !ok || len(fields) < 49 || fields[20] == "0" {
		return nil, environFinal
	}
	// The start of code is set after the environment's range, which is empty for a moment while it is recorded.
	switch {
	case fields[23] == "0":
		return nil, environStarting
	case fields[47] == fields[48]:
		return nil, environFinal
	default:
		return nil, environEmptyInRange
	}
}

// runsAsCaller reports whether the process identified by pid has the caller's effective user.
func runsAsCaller(pid int) bool {
	info, err := os.Stat("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(owner.Uid) == os.Geteuid()
}

// loadingProgram reports whether the process identified by pid is in an exec whose program has no code in memory yet.
// It needs no right to read the process's memory.
func loadingProgram(pid int) bool {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(status)) {
		if size, isCodeSize := strings.CutPrefix(line, "VmExe:"); isCodeSize {
			return strings.TrimSpace(size) == "0 kB"
		}
	}
	return false
}

// readInOneCall returns the content of the file at path as one read call gave it.
// It is for a /proc file whose content may end early when a process changes between two reads.
func readInOneCall(path string) ([]byte, error) {
	for size := 16 << 10; ; size *= 2 {
		content, err := readOnce(path, size)
		// A full buffer may have cut the content.
		if err != nil || len(content) < size {
			return content, err
		}
	}
}

// readOnce opens the file at path and returns what a single read of at most size bytes gives, empty at its end.
func readOnce(path string, size int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	buffer := make([]byte, size)
	n, err := file.Read(buffer)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	return buffer[:n], err
}

// environHolds reports whether environ, NUL-terminated entries, holds entry whole.
func environHolds(environ []byte, entry string) bool {
	want := []byte(entry)
	for field := range bytes.SplitSeq(environ, []byte{0}) {
		if bytes.Equal(field, want) {
			return true
		}
	}
	return false
}
