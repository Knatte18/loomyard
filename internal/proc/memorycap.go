// memorycap.go runs a command with the memory of its process tree capped, by whatever means the platform has.

package proc

import (
	"errors"
	"os/exec"
)

// StartFunc starts cmd and returns the wait that reaps it, standing in for cmd.Start and cmd.Wait.
type StartFunc func(cmd *exec.Cmd) (wait func() error, err error)

// ErrMemoryCap is wrapped by the error of a capped run whose cap could not be set or whose command never ran under it.
// An error that wraps it is no verdict on the command, and one that does not is the command's own or its start's.
var ErrMemoryCap = errors.New("the memory cap could not be set")

// ErrNoUserBus is wrapped, beside ErrMemoryCap, by the error of a cap asked for where no user bus is reachable.
// Such a host, as a headless or sandboxed one, never caps a process, so the error is its normal state and no fault.
var ErrNoUserBus = errors.New("no user bus is reachable")

// ErrScopeLeftovers is wrapped by the error of a run in a scope whose leftover processes could not be killed.
// It comes joined to the command's own error, so it says nothing of how the command ended.
var ErrScopeLeftovers = errors.New("the processes left in the scope could not be killed")

// RunMemoryCapped runs cmd as cmd.Run does, with a cap of limit bytes on the memory cmd and the processes it starts hold.
// It exists so a runaway command is ended alone, before it takes the memory of everything beside it.
// On Linux, cmd runs in a transient scope of the systemd user manager, with no swap.
// The kernel kills a command that passes the limit, and killed reports that kill.
// However cmd ends, every process left in the scope is then killed, and so it is when the calling process dies.
// A kill at the cap raises no desktop low-memory notice.
// cmd keeps its pid and process group there, so a cancel that kills the group still reaches it.
// On a Linux host whose user manager cannot cap a scope's memory, the data segment of each process is limited instead.
// On Windows, cmd runs in a job object, and a cancel ends the whole job.
// cmd joins the job a moment after it starts, so a process it starts in that moment is outside the limit and the cancel.
// Under those two an allocation past the limit fails in the process that asks for it, and killed stays false.
// In a scope cmd.ExtraFiles is replaced, so cmd sets none.
// The error is cmd.Run's, or wraps ErrMemoryCap for a cap that could not be set, a scope that never ran cmd included.
// When a process left in the scope could not be killed, it also wraps ErrScopeLeftovers.
func RunMemoryCapped(cmd *exec.Cmd, limit int64) (killed bool, err error) {
	killed, _, err = RunMemoryCappedVia(cmd, limit, startDirect)
	return killed, err
}

// RunMemoryCappedVia runs cmd capped at limit bytes as RunMemoryCapped does, starting it through start.
// It waits through the wait start returns, on the goroutine that called start,
// so a caller can tie the child to its own life or signal it once started.
// killed reports that the kernel ended cmd itself with SIGKILL when no cancel of cmd sent one, as at the cap.
// treeKilled reports that the kernel killed a process of cmd's tree at the scope's memory limit.
// That process may be cmd itself or one it started.
// It stays false where the cap fails an allocation instead of killing.
func RunMemoryCappedVia(cmd *exec.Cmd, limit int64, start StartFunc) (killed, treeKilled bool, err error) {
	return runMemoryCappedPlatform(cmd, limit, start)
}

// RunScopedVia runs cmd in a scope of its own at a low CPU weight.
// It starts cmd through start and waits through the wait start returns.
// It exists so a heavy command, such as a test run, yields the CPU to other cgroups' programs, a desktop's included.
// It lets a caller that ties its children to its own life, or watches them once started, keep doing so in the scope.
// A limit above 0 caps the memory of cmd's tree at limit bytes, by the means RunMemoryCapped uses.
// A limit of 0 keeps the cap of the cgroup cmd leaves:
// on Linux the scope's memory limit is the `memory.max` of the calling process's own cgroup, or none when that is max.
// Beside such a limit the scope's swap limit is that cgroup's `memory.swap.max`.
// A limit of 0 starts cmd in place, outside any scope, on Windows.
// It does so too on a Linux host whose user manager cannot cap a scope's memory.
// It also does so when cmd's environment names neither `DBUS_SESSION_BUS_ADDRESS` nor `XDG_RUNTIME_DIR`,
// which leaves the user manager out of reach.
// So it does when there is no cap to keep and no scope starts with cmd's environment.
// In a scope, every process cmd leaves is killed once cmd ends or the calling process dies.
// treeKilled reports that the kernel killed a process of cmd's tree at the scope's memory limit.
// That process may be cmd itself or one it started.
// It stays false where the cap fails an allocation instead of killing.
// The error is the wait's, or wraps ErrMemoryCap for a scope or cap that could not be set.
// A scope that never ran cmd is one such case.
// When a process left in the scope could not be killed, the error also wraps ErrScopeLeftovers.
func RunScopedVia(cmd *exec.Cmd, limit int64, start StartFunc) (treeKilled bool, err error) {
	return runScopedPlatform(cmd, limit, start)
}

// startDirect starts cmd with cmd.Start and returns cmd.Wait.
func startDirect(cmd *exec.Cmd) (func() error, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}

// startAndWait starts cmd through start and returns the error of the wait start returned.
func startAndWait(cmd *exec.Cmd, start StartFunc) error {
	wait, err := start(cmd)
	if err != nil {
		return err
	}
	return wait()
}

// MemoryCapCoversTree reports whether a memory cap bounds a command's whole process tree as one.
// It is false where the cap limits each process alone.
// The processes of one command can then hold the limit several times over,
// so only one capped command should run at a time.
func MemoryCapCoversTree() bool {
	return memoryCapCoversTreePlatform()
}
