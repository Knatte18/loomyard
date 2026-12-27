// child.go runs a tier's or the build's shell as a child tied to this process, in a low-CPU-weight scope.
// It runs a `go` command at low CPU priority.
// It ends what a shell leaves behind and names the signals that end the verb early.

package gaterun

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// DefaultPipeWaitDelay is how long a tier's or the build's output is still read after its shell exits.
const DefaultPipeWaitDelay = 10 * time.Second

// ChildMarkerPrefix opens the name of the environment variable that marks every process of one tied child.
// The name carries this process's pid, its token and the child's number, so a nested gate's marker never replaces it.
const ChildMarkerPrefix = "LYM_GATE_CHILD_"

// childMarkerToken is drawn at random once per process.
// A pid repeats across PID namespaces, so a process may inherit the marker of a gate elsewhere whose pid equals its own.
// The token keeps this process's markers apart from that one, which would otherwise mark the caller as its own child.
var childMarkerToken = rand.Text()

// childCount numbers the tied children this process starts.
var childCount atomic.Int64

// newChildMarker returns a `NAME=1` environment entry no other tied child of any process carries.
func newChildMarker() string {
	return fmt.Sprintf("%s%d_%s_%d=1", ChildMarkerPrefix, os.Getpid(), childMarkerToken, childCount.Add(1))
}

// TerminatingSignals lists the signals that `lym gate test` catches and that end it early.
// On Windows only the interrupt is delivered; the others are ignored.
var TerminatingSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

// RunTiedChild starts cmd tied to this process's life, waits for it and returns Wait's error.
// A cancelled context kills the child's whole tree, logging the kill.
// Once the child exits, its output is read for at most pipeWaitDelay.
// A process it left behind that holds the output pipe cannot hang the call;
// a zero exit cut short that way returns nil, and a failing exit keeps its own error.
// What is left of the child's process group, on Windows of its tree, is then killed.
// So is every process that carries the child's marker, an environment entry cmd gets on top of its own.
// That reaches a process of the tree that left the group, such as a test host in a session of its own.
// In a scope of the child's own, a process that also cleared its environment is killed as well.
// Once the child runs, the CPU priority of its process group is lowered to niceness, 0 for the default.
// A non-nil started is called with the child's pid once it is running, before the wait.
// The child runs in a scope of its own at a low CPU weight where the host can start one,
// so a program of another cgroup wins the CPU over it, which no nice value achieves.
// A memoryLimit above 0 caps the memory of the child's tree at that many bytes,
// and a memoryLimit of 0 keeps the memory cap of the cgroup this process runs in.
// capKilled reports that the kernel killed a process of the tree at a memoryLimit above 0.
// carriedCapKilled reports that it killed one at the cap a memoryLimit of 0 kept.
// An error wrapping `proc.ErrMemoryCap` reports a scope or cap that could not be set, in which the child never ran.
// A scope whose leftovers could not be killed is logged as a warning and left out of the returned error.
func RunTiedChild(cmd *exec.Cmd, pipeWaitDelay time.Duration, niceness int, memoryLimit int64, started func(pid int)) (capKilled, carriedCapKilled bool, err error) {
	cmd.WaitDelay = pipeWaitDelay
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	marker := newChildMarker()
	cmd.Env = append(slices.Clone(env), marker)
	var tied atomic.Pointer[proc.Tied]
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		logger.Info("gate test: killing go test process group", "pid", pid)
		// A cancel racing the return of StartTied finds no handle yet.
		// The child leads a process group of its own from its start, so a kill of that group still ends what it started;
		// a process left running would hold the output pipe through the whole wait delay.
		// Where there is no process group, as on Windows, the child alone is killed.
		handle := tied.Load()
		if handle == nil {
			startTime, _ := proc.StartTime(pid)
			// An unread start time ends in the !killed case below, not in an error.
			killed, err := proc.KillTree(proc.TreeRecord{PID: pid, PGID: pid, StartTime: startTime})
			switch {
			case err != nil:
				logger.Warn("gate test: process group kill failed", "pid", pid, "cause", err)
			case !killed:
				logger.Warn("gate test: no process group was killed, only the child is", "pid", pid)
			}
			return cmd.Process.Kill()
		}
		err := handle.Kill()
		if err != nil {
			logger.Warn("gate test: process group kill failed", "pid", pid, "cause", err)
		}
		return err
	}
	start := func(cmd *exec.Cmd) (func() error, error) {
		handle, err := proc.StartTied(cmd)
		if err != nil {
			return nil, err
		}
		tied.Store(handle)
		lowerGroupPriority(handle.Record().PGID, niceness)
		if started != nil {
			started(cmd.Process.Pid)
		}
		return handle.Wait, nil
	}
	treeKilled, waitErr := proc.RunScopedVia(cmd, memoryLimit, start)
	capKilled = treeKilled && memoryLimit > 0
	carriedCapKilled = treeKilled && memoryLimit == 0
	if handle := tied.Load(); handle != nil {
		killLeftovers(handle.Record())
	}
	killMarkedLeftovers(marker)
	if errors.Is(waitErr, proc.ErrScopeLeftovers) {
		logger.Warn("gate test: could not kill what the shell left in its scope", "pid", cmd.Process.Pid, "cause", waitErr)
		waitErr = withoutScopeLeftovers(waitErr)
	}
	if errors.Is(waitErr, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		// Wait reports the delay only after a zero exit: a failing exit's own error wins over it.
		logger.Warn("gate test: a process the shell left behind held its output past the wait delay", "pid", cmd.Process.Pid, "delay", pipeWaitDelay)
		return capKilled, carriedCapKilled, nil
	}
	return capKilled, carriedCapKilled, waitErr
}

// withoutScopeLeftovers returns err, a join of errors, without those that wrap proc.ErrScopeLeftovers.
// It returns nil when none other is joined, and an error that joins none unchanged.
func withoutScopeLeftovers(err error) error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return err
	}
	return errors.Join(slices.DeleteFunc(slices.Clone(joined.Unwrap()), func(part error) bool {
		return errors.Is(part, proc.ErrScopeLeftovers)
	})...)
}

// RunAtLowPriority runs cmd as cmd.Run does, at the low CPU priority.
// The caller must make cmd start in a process group of its own, as `proc.ConfigureGroupKill` does,
// so the priority reaches all it starts.
func RunAtLowPriority(cmd *exec.Cmd) error {
	startInLowPriorityClass(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	lowerGroupPriority(cmd.Process.Pid, 0)
	return cmd.Wait()
}

// killLeftovers kills what a tied child's shell left in its process group,
// so no leftover goes on holding the output pipe or running inside the slots.
// The kill reaches nothing on Windows, where closing the child's job has already ended its tree.
func killLeftovers(record proc.TreeRecord) {
	killed, err := proc.KillTree(record)
	switch {
	case err != nil:
		logger.Warn("gate test: could not kill what the shell left in its process group", "pid", record.PID, "cause", err)
	case killed:
		logger.Info("gate test: killed what the shell left in its process group", "pid", record.PID)
	}
}

// killMarkedLeftovers kills with SIGKILL every process whose environment holds marker, a tied child's whole entry.
// It reaches what left the child's process group, which no group kill reaches.
// Where no process's environment is readable, as on Windows, it kills nothing: the child's job has ended its tree there.
func killMarkedLeftovers(marker string) {
	pids, err := proc.PIDsWithEnv(marker)
	if errors.Is(err, errors.ErrUnsupported) {
		return
	}
	if err != nil {
		logger.Warn("gate test: could not list the processes the shell left outside its process group", "marker", marker, "cause", err)
		return
	}
	for _, pid := range pids {
		if err := proc.SignalProcess(pid, true); err != nil {
			logger.Debug("gate test: could not kill a process the shell left outside its process group", "pid", pid, "cause", err)
		}
	}
	if len(pids) > 0 {
		logger.Info("gate test: killed what the shell left outside its process group", "processes", len(pids))
	}
}
