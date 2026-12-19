// tie_linux.go ties the capped redundancy process to the life of the process that started it.

package main

import (
	"os/exec"
	"runtime"
	"syscall"
)

// tieToThisProcess makes the kernel kill cmd's process when this process dies.
// The parent-death signal follows the thread that starts cmd.
// The calling goroutine therefore stays locked to its thread until it calls untie.
// It must start and wait for cmd itself.
func tieToThisProcess(cmd *exec.Cmd) (untie func()) {
	runtime.LockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return runtime.UnlockOSThread
}
