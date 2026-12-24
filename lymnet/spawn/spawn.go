// Package spawn is the module's one owner of process starts and their logging.
// The program that imports the module hands in the functions the log lines go to with SetLog and SetQuietLog.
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

// quietLogger holds the function a quiet start's log lines go to, nil until SetQuietLog is called.
var quietLogger atomic.Pointer[func(msg string, args ...any)]

// SetLog hands in the function that receives each line about a process start and end, a quiet start's excepted.
// Its args are alternating keys and values.
// Until it is called, the lines go nowhere.
func SetLog(log func(msg string, args ...any)) {
	logger.Store(&log)
}

// SetQuietLog hands in the function that receives each line about the start and end of a process run by OutputQuiet.
// Its args are alternating keys and values.
// Until it is called, those lines go nowhere.
func SetQuietLog(log func(msg string, args ...any)) {
	quietLogger.Store(&log)
}

// Command returns an unstarted command that runs program with args and is bound to ctx.
// A caller inside the module starts the command only through spawn.Run, spawn.Output, spawn.OutputQuiet or spawn.Start.
// A caller outside the module that starts it itself logs the start and the end.
func Command(ctx context.Context, program string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, program, args...)
}

// Run runs cmd to its end and logs the start and the end, both naming the process what.
// It returns the error of cmd.Run unwrapped.
func Run(cmd *exec.Cmd, what string) error {
	logStarting(cmd, what)
	err := cmd.Run()
	logEnd(cmd, what, err)
	return err
}

// Output runs cmd to its end, returns its standard output, and logs the start and the end, both naming the process what.
// It returns the error of cmd.Output unwrapped, exec.ErrWaitDelay included.
func Output(cmd *exec.Cmd, what string) ([]byte, error) {
	return output(&logger, cmd, what)
}

// OutputQuiet runs cmd to its end and returns its standard output, for a program that is run over and over.
// It logs the start and the end, both naming the process what, to the function handed in for quiet starts.
// It returns the error of cmd.Output unwrapped, exec.ErrWaitDelay included.
func OutputQuiet(cmd *exec.Cmd, what string) ([]byte, error) {
	return output(&quietLogger, cmd, what)
}

// output runs cmd to its end, returns its standard output, and logs the start and the end to the function sink holds.
func output(sink *atomic.Pointer[func(msg string, args ...any)], cmd *exec.Cmd, what string) ([]byte, error) {
	logStartingTo(sink, cmd, what)
	out, err := cmd.Output()
	logEndTo(sink, cmd, what, err)
	return out, err
}

// Start starts cmd and logs the start with its pid, or the failure, naming the process what.
// It returns the error of cmd.Start unwrapped.
// The caller waits on a started process.
func Start(cmd *exec.Cmd, what string) error {
	if err := cmd.Start(); err != nil {
		logLine("spawn: a process did not start", "what", what, "program", cmd.Path, "error", err)
		return err
	}
	logLine("spawn: started a process", "what", what, "program", cmd.Path, "pid", cmd.Process.Pid)
	return nil
}

// Wait waits on the started cmd and logs the end, naming the process what.
// It returns the error of cmd.Wait unwrapped.
func Wait(cmd *exec.Cmd, what string) error {
	err := cmd.Wait()
	logEnd(cmd, what, err)
	return err
}

// Reap waits on the started cmd in the background and logs the end, naming the process what.
// It is for a child its starter never waits on, which would otherwise stay a zombie once it exits.
// When the starter exits first, the system reaps the child.
func Reap(cmd *exec.Cmd, what string) {
	go func() { _ = Wait(cmd, what) }()
}

// IsBusy reports whether err is a refusal to start a process because its executable was open for writing.
// The refusal comes before the program runs, so a caller may start the same command again without running it twice.
func IsBusy(err error) bool {
	return errors.Is(err, syscall.ETXTBSY)
}

// logStarting logs that cmd is starting, naming the process what, to the function for starts that are not quiet.
func logStarting(cmd *exec.Cmd, what string) {
	logStartingTo(&logger, cmd, what)
}

// logEnd logs that cmd ended with err, naming the process what, to the function for starts that are not quiet.
func logEnd(cmd *exec.Cmd, what string, err error) {
	logEndTo(&logger, cmd, what, err)
}

// logStartingTo logs that cmd is starting, naming the process what, to the function sink holds.
func logStartingTo(sink *atomic.Pointer[func(msg string, args ...any)], cmd *exec.Cmd, what string) {
	logLineTo(sink, "spawn: starting a process", "what", what, "program", cmd.Path)
}

// logEndTo logs that cmd ended with err, naming the process what, to the function sink holds.
func logEndTo(sink *atomic.Pointer[func(msg string, args ...any)], cmd *exec.Cmd, what string, err error) {
	logLineTo(sink, "spawn: a process ended", "what", what, "program", cmd.Path, "error", err)
}

// logLine logs msg and args, which are alternating keys and values, to the function for starts that are not quiet.
func logLine(msg string, args ...any) {
	logLineTo(&logger, msg, args...)
}

// logLineTo logs msg and args, which are alternating keys and values, to the function sink holds.
// While sink holds none, the line goes nowhere.
func logLineTo(sink *atomic.Pointer[func(msg string, args ...any)], msg string, args ...any) {
	if log := sink.Load(); log != nil {
		(*log)(msg, args...)
	}
}
