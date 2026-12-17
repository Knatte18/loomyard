// Package spawn is the module's one owner of process starts and their logging.
// The program that imports the module hands in the function the log lines go to with SetLog.
package spawn

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"syscall"
)

// logger holds the function the log lines go to, nil until SetLog is called.
var logger atomic.Pointer[func(msg string, args ...any)]

// SetLog hands in the function that receives each line about a process start and end.
// Its args are alternating keys and values.
// Until it is called, the lines go nowhere.
func SetLog(log func(msg string, args ...any)) {
	logger.Store(&log)
}

// Command returns an unstarted command that runs program with args and is bound to ctx.
// A caller inside the module starts the command only through spawn.Run.
// A caller outside the module that starts it itself logs the start and the end.
func Command(ctx context.Context, program string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, program, args...)
}

// Run runs cmd to its end and logs the start and the end, both naming the process what.
// It returns the error of cmd.Run unwrapped.
func Run(cmd *exec.Cmd, what string) error {
	logLine("spawn: starting a process", "what", what, "program", cmd.Path)
	err := cmd.Run()
	logLine("spawn: a process ended", "what", what, "program", cmd.Path, "error", err)
	return err
}

// IsBusy reports whether err is a refusal to start a process because its executable was open for writing.
// The refusal comes before the program runs, so a caller may start the same command again without running it twice.
func IsBusy(err error) bool {
	return errors.Is(err, syscall.ETXTBSY)
}

func logLine(msg string, args ...any) {
	if log := logger.Load(); log != nil {
		(*log)(msg, args...)
	}
}
