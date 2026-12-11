// child_windows.go builds a tier's or the build's shell command on Windows.
// It starts that shell and other commands of a run in the below-normal priority class.

package gaterun

import (
	"context"
	"os/exec"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// NewShellChild returns the command that runs command through the platform shell under ctx.
// The shell starts in the below-normal priority class, which every process it starts inherits,
// so an interactive program wins the CPU over a gate run at once.
// It logs the shell and its priority class at debug level.
// tenter runs on Linux alone, so the confinement and the variables to set inside it are not applied here.
func NewShellChild(ctx context.Context, command string, _ tenting.Confinement, _ []string) *exec.Cmd {
	shellName, shellFlag := verifyrun.ShellFor(runtime.GOOS)
	cmd := exec.CommandContext(ctx, shellName, shellFlag, command)
	startInLowPriorityClass(cmd)
	logger.Debug("gate test: the shell starts in the below-normal priority class", "shell", shellName)
	return cmd
}

// startInLowPriorityClass makes cmd start in the below-normal priority class, replacing its SysProcAttr.
func startInLowPriorityClass(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.BELOW_NORMAL_PRIORITY_CLASS}
}

// lowerGroupPriority does nothing on Windows, where a process takes its low priority class as it starts.
func lowerGroupPriority(int, int) {}
