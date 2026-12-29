//go:build unix

// jobs.go stands in for the job interface by running a job's commands directly, under no guard and with no prebuild.

package farmstart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// holdSuffix ends the name of the lock file that marks a hold on a prebuilt binary.
const holdSuffix = ".hold"

// goFlagsEnvName is the variable whose flags every go command of a child adds to its own.
const goFlagsEnvName = "GOFLAGS"

// crashSignals are the signals a test runner dies of when it crashes, as opposed to being stopped from outside.
var crashSignals = map[syscall.Signal]bool{
	syscall.SIGABRT: true,
	syscall.SIGILL:  true,
	syscall.SIGTRAP: true,
	syscall.SIGBUS:  true,
	syscall.SIGSEGV: true,
	syscall.SIGFPE:  true,
}

var _ farmjob.Jobs = Jobs{}

// Jobs runs a job's commands directly and in order, for a test of a farm that needs no guard and no prebuild.
// The zero value is ready to use.
type Jobs struct{}

// Run implements farmjob.Jobs.
// Each command runs in `sh -c`, in a process group of its own.
// The first that fails stops the job, unless the job keeps going.
// A command whose shell cannot start refuses the job.
// After a failed command it ends the job instead, and the refusal goes to output.
// A job that asks for the CPU watchdog, the memory guard or a prebuild is refused.
// Of the other guards it applies the pipe wait delay alone.
func (Jobs) Run(ctx context.Context, job farmjob.Job, output io.Writer) farmwire.RunResult {
	if job.Guards.Watching || job.Guards.MemoryGuarding || job.Prebuild != nil {
		return farmwire.RunResult{Refusal: "farmstart: the job stand-in runs no guard and no prebuild; " +
			"way forward: move the test into lym, beside the tests that run gaterun"}
	}
	bounded, cancel := context.WithTimeout(ctx, job.Timeout)
	defer cancel()

	var result farmwire.RunResult
	started := time.Now()
	completed := 0
	for i, command := range job.Commands {
		netlog.Info("farmstart: spawning tier command", "tier", job.Tier)
		cmd := spawn.Command(bounded, "sh", "-c", command.Line)
		cmd.Dir = command.Dir
		cmd.Env = applyOverrides(command.Env, job.Final)
		cmd.Stdout, cmd.Stderr = output, output
		cmd.WaitDelay = job.Guards.PipeWaitDelay
		err := runInGroup(cmd)
		result.Started = cmd.Process != nil
		exit := exitCodeOf(err)
		failedBefore := result.ExitCode != 0
		if !failedBefore {
			result.ExitCode = exit
		}
		if !result.Started && bounded.Err() == nil {
			refusal := fmt.Sprintf("farmstart: could not start the shell for %s in %s: %v; "+
				"way forward: make the command's directory an existing directory and put sh on PATH", job.Tier, command.Dir, err)
			if !failedBefore {
				return farmwire.RunResult{Refusal: refusal}
			}
			// A refusal would drop the earlier failure from the result.
			fmt.Fprintln(output, refusal)
			result.Started = true
			break
		}
		if exit == 0 {
			completed++
		}
		awaited := i == 0 && job.FirstPassed != nil
		if awaited && exit == 0 && bounded.Err() == nil {
			job.FirstPassed()
		}
		if bounded.Err() != nil {
			break
		}
		result.AllRan = i == len(job.Commands)-1
		if exit != 0 && (awaited || !job.KeepGoing) {
			break
		}
	}
	result.CommandSeconds = time.Since(started).Seconds()

	// A context that ended between two commands leaves the rest unrun, which is no pass.
	unfinished := result.ExitCode != 0 || completed < len(job.Commands)
	if ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) && unfinished {
		result.TimedOut = true
		result.ExitCode = 1
	}
	if ctx.Err() != nil && unfinished {
		result.ExitCode = 1
	}
	return result
}

// RemovePrebuilt implements farmjob.Jobs.
// A binary is held while the lock of the file beside it, named with the suffix ".hold", cannot be taken exclusive.
func (Jobs) RemovePrebuilt(path string) bool {
	holdPath := path + holdSuffix
	hold, free, err := filelock.TryAcquire(holdPath)
	if err != nil {
		netlog.Warn("farmstart: could not check the hold on a prebuilt binary", "path", path, "error", err)
		return false
	}
	if !free {
		return false
	}
	if err := errors.Join(hold.Release(), os.RemoveAll(path), os.RemoveAll(holdPath)); err != nil {
		netlog.Warn("farmstart: could not remove a prebuilt binary", "path", path, "error", err)
		return false
	}
	return true
}

// IsPrebuiltHold implements farmjob.Jobs.
func (Jobs) IsPrebuiltHold(path string) bool {
	return strings.HasSuffix(path, holdSuffix)
}

// runInGroup runs cmd in a process group of its own and ends what the command left in that group.
// A command that exited 0 while a process it left behind held its output past the wait delay passed.
func runInGroup(cmd *exec.Cmd) error {
	killGroupOnCancel(cmd)
	if err := spawn.Start(cmd, "farmstart: tier command"); err != nil {
		return err
	}
	err := spawn.Wait(cmd, "farmstart: tier command")
	// A group with no process left answers an error, which leaves nothing to do.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		return nil
	}
	return err
}

// exitCodeOf returns the exit code of a command from the error of running it, 0 when it is nil.
// A command a crash signal ended reads as 128 plus the signal's number, as a shell reports it.
// Any other command that did not exit normally reads as 1.
func exitCodeOf(runErr error) int {
	if runErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return 1
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() && crashSignals[status.Signal()] {
		return 128 + int(status.Signal())
	}
	return 1
}

// applyOverrides returns a copy of env with the job's overrides applied.
// The copy holds env's entries but those Set or Unset name, in their order.
// With GoFlags it then holds one GOFLAGS entry: the value of env's last GOFLAGS entry, which a child sees, then GoFlags.
// The entries of Set come last.
func applyOverrides(env []string, overrides farmjob.Overrides) []string {
	dropped := map[string]bool{}
	for _, entry := range overrides.Set {
		name, _, _ := strings.Cut(entry, "=")
		dropped[name] = true
	}
	for _, name := range overrides.Unset {
		dropped[name] = true
	}
	if len(overrides.GoFlags) > 0 {
		dropped[goFlagsEnvName] = true
	}
	applied := make([]string, 0, len(env)+len(overrides.Set)+1)
	var goFlags []string
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if name == goFlagsEnvName {
			goFlags = strings.Fields(value)
		}
		if !dropped[name] {
			applied = append(applied, entry)
		}
	}
	if len(overrides.GoFlags) > 0 {
		applied = append(applied, goFlagsEnvName+"="+strings.Join(append(goFlags, overrides.GoFlags...), " "))
	}
	return append(applied, overrides.Set...)
}
