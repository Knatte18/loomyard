//go:build !windows

// child_unix.go starts a tier's or the build's shell on Unix with core dumps off.
// It also lowers the CPU priority of a started process group.

package gatecli

import (
	"context"
	"os/exec"
	"runtime"
	"syscall"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// childNiceness is the default nice value of a process group a test run starts to build, list or test,
// so its processes yield the CPU to the default-priority processes of their own cgroup.
const childNiceness = 10

// coreDumpsOffPrelude opens every tier's and build's shell command.
// It sets the shell's core file size limit to 0, which every process the shell starts inherits,
// so a test that ends a child with a core-dumping signal on purpose writes no core dump.
const coreDumpsOffPrelude = "ulimit -c 0; "

// newShellChild returns the command that runs command through the platform shell under ctx.
// The shell command opens with coreDumpsOffPrelude.
func newShellChild(ctx context.Context, command string) *exec.Cmd {
	shellName, shellFlag := verifyrun.ShellFor(runtime.GOOS)
	return exec.CommandContext(ctx, shellName, shellFlag, coreDumpsOffPrelude+command)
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
