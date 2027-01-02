// brieflocks.go lists the held exclusive locks that were taken for one short step, with their holders and waiters.

package lock

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/lock/oslock"
	"github.com/Knatte18/loomyard/internal/proc"
)

// Process is a running process, by the pid the caller sees and its command line, cut to a bounded length.
type Process struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
}

// HeldLock is an exclusive lock that a running process holds.
type HeldLock struct {
	// Path is the lock file, with every symlink followed.
	Path   string  `json:"path"`
	Holder Process `json:"holder"`
	// Since is when the holder took the lock.
	Since time.Time `json:"since"`
	// Waiters are the processes blocked on the lock.
	// A process that tries the lock again and again is not among them.
	Waiters []Process `json:"waiters,omitempty"`
}

// BriefLocksBelow returns the exclusive locks that running processes hold on files below dir, oldest first.
// A lock whose holder marked it as lasting is left out.
// So is one whose record does not say how long it is meant to be held, as a record of an older build does not.
// Locks are listed on Linux only, and only those of processes whose open files the caller may read.
func BriefLocksBelow(dir string) ([]HeldLock, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: resolve %s: %w", dir, err)
	}
	entries, err := lockTableBelow(root)
	if err != nil {
		return nil, err
	}
	var held []HeldLock
	for _, entry := range entries {
		holder, recorded := oslock.ReadHolder(entry.path)
		if !recorded || holder.Hold != oslock.HoldBrief {
			continue
		}
		// A record the present holder could not replace may still name an earlier one.
		if pid, visible := visiblePID(holder); !visible || pid != entry.pid || !stillRuns(holder, pid) {
			continue
		}
		held = append(held, HeldLock{
			Path:    entry.path,
			Holder:  Process{PID: entry.pid, Command: holder.Command},
			Since:   holder.Since,
			Waiters: runningProcesses(entry.waiters),
		})
	}
	slices.SortFunc(held, func(a, b HeldLock) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Path, b.Path))
	})
	return held, nil
}

// lockEntry is one held exclusive lock as the operating system lists it.
type lockEntry struct {
	path    string
	pid     int
	waiters []int
}

// runningProcesses returns the processes of pids that still run.
func runningProcesses(pids []int) []Process {
	var running []Process
	for _, pid := range pids {
		if arguments := proc.Arguments(pid); len(arguments) > 0 {
			running = append(running, Process{PID: pid, Command: oslock.CommandLine(arguments)})
		}
	}
	return running
}
