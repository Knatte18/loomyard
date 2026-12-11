//go:build !windows

// child_unix.go starts a tier's or the build's shell on Unix with core dumps off.
// It also lowers the CPU priority of a started process group.

package gaterun

import (
	"context"
	"os/exec"
	"runtime"
	"syscall"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// childNiceness is the default nice value of a process group a test run starts to build, list or test,
// so its processes yield the CPU to the default-priority processes of their own cgroup.
const childNiceness = 10

// coreDumpAbortLimit is the soft core file size limit, in bytes, a tier's or the build's shell starts under.
// The kernel ignores a limit of 0 for a core dump piped to a helper such as systemd-coredump.
// That helper then still logs the crash and hands it to the desktop's crash handler.
// At a limit of exactly 1 byte the kernel aborts the dump before it starts any helper.
// A shell's ulimit counts in blocks of 512 bytes, so only this process can set that limit.
const coreDumpAbortLimit = 1

// NewShellChild returns the command that runs command through the platform shell under ctx, inside confinement.
// The zero confinement runs command outside tenter.
// Each NAME=value entry of inside is set again inside tenter, to the value the returned command's environment holds.
// It first lowers this process's soft core file size limit to coreDumpAbortLimit, which the shell inherits.
// Every process the shell starts inherits it too,
// so a test that ends a child with a core-dumping signal on purpose leaves no core dump and wakes no crash handler.
func NewShellChild(ctx context.Context, command string, confinement tenting.Confinement, inside []string) *exec.Cmd {
	limitCoreDumps()
	shellName, shellFlag := verifyrun.ShellFor(runtime.GOOS)
	return exec.CommandContext(ctx, shellName, shellFlag, confinement.LineWithEnv(shell.Posix(), command, inside))
}

// limitCoreDumps sets this process's soft core file size limit to coreDumpAbortLimit, or to its hard limit when lower.
// The setting holds for the whole process and every process it starts afterwards.
// The hard limit stays as it was, so a child may still raise its own soft limit up to it.
// A failure is logged and leaves the limit as it was, since a core dump costs a crash handler's time and judges no code.
func limitCoreDumps() {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		logger.Debug("gate test: could not read the core file size limit", "cause", err)
		return
	}
	limit.Cur = min(coreDumpAbortLimit, limit.Max)
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		logger.Debug("gate test: could not lower the core file size limit", "limit", limit.Cur, "cause", err)
	}
}

// startInLowPriorityClass does nothing on Unix, where a process group's priority is lowered once it runs.
func startInLowPriorityClass(*exec.Cmd) {}

// lowerGroupPriority sets the nice value of every process in the process group pgid to niceness.
// A niceness of 0 stands for childNiceness.
// The group holds every process started in it before the call, and every later one inherits the value.
// A group whose nice value already stands higher keeps it, since an unprivileged process may not lower one.
func lowerGroupPriority(pgid, niceness int) {
	if niceness == 0 {
		niceness = childNiceness
	}
	if err := syscall.Setpriority(syscall.PRIO_PGRP, pgid, niceness); err != nil {
		logger.Debug("gate test: could not lower the CPU priority of a process group", "pgid", pgid, "niceness", niceness, "cause", err)
	}
}
