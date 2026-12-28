// reap.go waits for processes to exit and force-kills the ones that outlive their wait.
// Each process is told from a later one under the same pid by its start time.

package reedengine

import (
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// forceKillExitGrace bounds how long to wait for a force-kill to land, which is asynchronous on Windows.
// Generous for CPU saturation.
const forceKillExitGrace = 5 * time.Second

// reapExitTimeout is the production bound on pane-child and server reaps before force-killing.
// Generous for CPU saturation.
const reapExitTimeout = 15 * time.Second

// processExitPoll is how often a pid's liveness is re-probed while waiting for it to exit.
// It polls rather than blocking on the kernel, because every pid reed waits on belongs to another process's child tree.
const processExitPoll = 50 * time.Millisecond

// reapTarget is one process to wait for and force-kill, identified by its pid and its start time.
// The zero value names no process.
type reapTarget struct {
	pid     int
	started string
}

// stampReapTarget returns the process that holds pid now.
// It returns the zero value when no start time can be read, as for a process already gone.
func stampReapTarget(pid int) reapTarget {
	started, ok := processStart(pid)
	if !ok {
		return reapTarget{}
	}
	return reapTarget{pid: pid, started: started}
}

// stampReapTargets returns the processes that hold pids now.
// It leaves out the calling process, and each process whose start time cannot be read.
func stampReapTargets(pids []int) []reapTarget {
	var targets []reapTarget
	for _, pid := range pids {
		// A process started from one of the panes would otherwise wait for its own exit and then kill itself.
		if pid == os.Getpid() {
			continue
		}
		if target := stampReapTarget(pid); target.pid != 0 {
			targets = append(targets, target)
		}
	}
	return targets
}

// processStart returns a text that differs between two processes that held pid one after the other.
func processStart(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	if started, ok := proc.StartTime(pid); ok {
		return started, true
	}
	created, ok := proc.CreationTime(pid)
	return created.Format(time.RFC3339Nano), ok
}

// running reports whether the process is still up, which a later process under its pid does not count as.
func (r reapTarget) running() bool {
	if r.pid <= 0 || !proc.IsAlive(r.pid) {
		return false
	}
	started, ok := processStart(r.pid)
	return ok && started == r.started
}

// pidReused reports whether another process holds the target's pid now.
func (r reapTarget) pidReused() bool {
	started, ok := processStart(r.pid)
	return ok && started != r.started
}

// reapTargetsBelow returns roots and their transitive descendants as they run now.
// It must run before the kill that ends roots.
func (e *Engine) reapTargetsBelow(roots []int) []reapTarget {
	return stampReapTargets(e.descendantClosurePIDs(roots))
}

// reapPaneChildren waits up to timeout for pane child processes to exit, force-killing stragglers.
// Pane-destroying ops must reap children to avoid worktree dir locks.
// targets is the descendant closure snapshotted before the kill.
// Every other process still in a session one of them led is reaped too, such as a command forked after the snapshot.
func reapPaneChildren(targets []reapTarget, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	reapBy(targets, deadline)

	snapshotted := make(map[int]bool, len(targets))
	var sessions []int
	for _, target := range targets {
		snapshotted[target.pid] = true
		// The kernel hands out a session's id again only once the session has no member left,
		// so a reused pid leads a session of strangers.
		if !target.pidReused() {
			sessions = append(sessions, target.pid)
		}
	}
	var late []int
	for _, pid := range sessionMemberPIDs(sessions) {
		if !snapshotted[pid] {
			late = append(late, pid)
		}
	}
	reapBy(stampReapTargets(late), deadline)
}

// reapBy waits until deadline for each of targets to exit, force-killing and confirming each one still up when it passes.
func reapBy(targets []reapTarget, deadline time.Time) {
	for _, target := range targets {
		if err := waitProcessExit(target, time.Until(deadline)); err == nil {
			continue
		}
		// The graceful window elapsed with the process still up:
		// a pane child that ignores or is out of reach of tmux's own SIGHUP cascade (a trapped SIGHUP, a detached session).
		if err := proc.KillPID(target.pid); err != nil {
			logger.Warn("reed: failed to force-kill a straggling process", "pid", target.pid, "err", err)
			continue
		}
		if err := waitProcessExit(target, forceKillExitGrace); err != nil {
			logger.Warn("reed: process survived force-kill", "pid", target.pid, "err", err)
		}
	}
}

// waitProcessExit blocks until target is no longer running, or errors after timeout.
// The zero target returns nil at once, and target need not be a child of this process.
//
// A not-yet-reaped zombie reads as running for a short while.
// A nil result is no proof that the process's resources are released; it shows only that the process no longer answers.
func waitProcessExit(target reapTarget, timeout time.Duration) error {
	// Do not replace this wait with os.Process.Wait: on a non-child it returns ECHILD at once,
	// so the process would be reported as already exited.
	deadline := time.Now().Add(timeout)
	for {
		if !target.running() {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("process %d still up %s after teardown", target.pid, timeout)
		}
		time.Sleep(processExitPoll)
	}
}
