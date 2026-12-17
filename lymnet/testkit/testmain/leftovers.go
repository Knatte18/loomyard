// leftovers.go finds and kills the processes a test run leaves behind.

package testmain

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// leftoverPoll is the pause between two scans while a process still has time to exit.
const leftoverPoll = 50 * time.Millisecond

// leftover is a process that refers to the run directory.
type leftover struct {
	pid  int
	argv []string
}

// killLeftovers waits up to grace for every other process that refers to dir to exit.
// It kills those still running, names each on stderr and reports whether there was one.
// The scan reads `/proc`, so it finds none off Linux.
func killLeftovers(stderr io.Writer, dir string, grace time.Duration) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	deadline := time.Now().Add(grace)
	left := processesReferring(dir)
	for len(left) > 0 && time.Now().Before(deadline) {
		time.Sleep(leftoverPoll)
		left = processesReferring(dir)
	}
	for _, l := range left {
		fmt.Fprintf(stderr, "testmain: process %d left running by the package: %q\n", l.pid, l.argv)
		process, err := os.FindProcess(l.pid)
		if err == nil {
			err = process.Kill()
		}
		if err != nil {
			fmt.Fprintf(stderr, "testmain: kill process %d: %v\n", l.pid, err)
		}
	}
	return len(left) > 0
}

// processesReferring returns every process other than the caller that refers to dir.
// Its working directory or executable is dir or lies under it, or its argument vector holds dir's path.
func processesReferring(dir string) []leftover {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var found []leftover
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		proc := filepath.Join("/proc", entry.Name())
		// A process that is gone or unreadable answers an error and refers to nothing.
		cmdline, err := os.ReadFile(filepath.Join(proc, "cmdline"))
		if err != nil {
			continue
		}
		argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
		cwd, _ := os.Readlink(filepath.Join(proc, "cwd"))
		exe, _ := os.Readlink(filepath.Join(proc, "exe"))
		holds := func(text string) bool { return holdsPath(text, dir) }
		if holds(cwd) || holds(exe) || slices.ContainsFunc(argv, holds) {
			found = append(found, leftover{pid: pid, argv: argv})
		}
	}
	return found
}

// holdsPath reports whether text holds the path dir, ending there or followed by a separator,
// so that a directory whose name merely starts with dir's does not count.
func holdsPath(text, dir string) bool {
	for {
		_, after, found := strings.Cut(text, dir)
		if !found {
			return false
		}
		if after == "" || after[0] == filepath.Separator {
			return true
		}
		text = after
	}
}
