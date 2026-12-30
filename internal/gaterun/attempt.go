// attempt.go runs one whole attempt of a tier: the prebuild, the commands under their guards and the stray-file check.

package gaterun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Attempt is what one attempt of a tier runs and what bounds it.
type Attempt struct {
	// Tier is the tier's label, which the commands' logs and lines name.
	Tier string
	// Commands run in this order.
	// Each carries its line, directory and whole environment; RunAttempt sets its Tier and Output.
	// None carries a memory limit.
	Commands []Command
	// Guards bound every command; RunAttempt sets Stderr.
	// PipeWaitDelay bounds the prebuild's output too.
	Guards Guards
	// Timeout bounds the prebuild and the commands together.
	Timeout time.Duration
	// Root is the worktree whose new untracked files fail the stray-file check.
	Root string
	// ListWritten asks for the root's untracked, non-ignored files that the commands wrote, which the result names.
	ListWritten bool
	// BuildRoot is the directory whose `cmd/lym` is built before the commands; empty builds nothing.
	BuildRoot string
	// GoBinary builds it.
	GoBinary string
	// Parallel is the build's `-p` value.
	Parallel int
	// StoreDir keeps the built binary under a name from its content; empty keeps it only for this attempt.
	StoreDir string
	// BuildEnv is the build's whole environment; nil leaves it the process's.
	BuildEnv []string
	// BuildFlags are further flags of the build.
	BuildFlags []string
	// Final is applied last to the environment of every command, and to BuildEnv when that is not nil.
	Final FinalEnv
	// TierOnlyLogs makes the spawn lines of the build and the commands name the tier alone.
	// They then hold no directory, path or command line.
	TierOnlyLogs bool
	// FirstPassed, when set, runs once the first command exited 0 with no guard stop and time left.
	// It runs before the next command starts, and its time counts toward the timeout.
	FirstPassed func()
	// KeepGoing starts the later commands after one that exited non-zero.
	// A first command that FirstPassed waits for still ends the attempt when it fails.
	KeepGoing bool
}

// AttemptResult is how one attempt ended.
type AttemptResult struct {
	// Refusal is why the attempt could not run, empty for one that did.
	Refusal string
	// Started reports whether the shell of the last command tried started.
	// It is also set when that shell did not start after a command had failed, since the attempt then judged that failure.
	Started bool
	// ExitCode is 0 for a passing attempt, and otherwise the first failing command's own code.
	// A command that a crash signal ended reads as 128 plus the signal's number.
	// An attempt that timed out or was cancelled reads as 1.
	ExitCode int
	// AllRan reports that every command ran to its own end, passing or failing.
	AllRan bool
	// Stops is what the guards stopped.
	Stops Stops
	// Peaks holds the most memory each command that started held, in the order of the commands.
	Peaks []MemoryPeaks
	// TimedOut reports that the attempt's timeout ended it.
	TimedOut bool
	// StrayLine names the untracked files the commands left under the root, empty when they left none.
	StrayLine string
	// Written are the root-relative slash paths of the untracked, non-ignored files the commands made or changed, sorted.
	// It is empty for an attempt that did not ask for them, and when git could not list the root's files.
	Written []string
	// WrittenUncarried counts the changes under the root that Written cannot hold, for an attempt that asked:
	// the files the commands deleted, and the new or changed entries that are no regular file.
	WrittenUncarried int
	// WrittenUnknown reports, for an attempt that asked for the written files, that git could not list the root's files.
	// A failed listing before the commands or after them sets it.
	WrittenUnknown bool
	// PrebuildSeconds and CommandSeconds are the time spent on the build and in the commands.
	PrebuildSeconds float64
	CommandSeconds  float64
}

// RunAttempt prebuilds `lym` when the attempt asks, then runs its commands in order under its guards and timeout.
// It writes the commands' output and the guards' lines to output.
// It stops at the first command that a guard stopped or that the context ended.
// It stops at the first that exits non-zero too, unless the attempt keeps going.
// A command whose shell cannot start refuses the attempt.
// After a failed command it ends the attempt instead, and the refusal goes to output.
// A command finds the prebuilt binary through gateslot.PrebuiltLymEnv.
// A failed attempt whose prebuilt binary is gone once its commands end writes gateslot.PrebuiltLostNoticeLine to output.
// When the root's untracked files cannot be listed, before or after the commands, no stray file is checked for.
// A warning that says so then goes to output.
// An attempt that asks for them lists the files the commands wrote under the root:
// those new after the commands, and those whose size, modification time or mode changed.
func RunAttempt(ctx context.Context, attempt Attempt, output io.Writer) AttemptResult {
	before, listErr := UntrackedFiles(attempt.Root)
	if listErr != nil {
		warnUnchecked(output, attempt, listErr)
	}
	var stamps map[string]fileStamp
	if attempt.ListWritten && listErr == nil {
		stamps = stampFiles(attempt.Root, before)
	}
	bounded, cancel := context.WithTimeout(ctx, attempt.Timeout)
	defer cancel()
	// timedOut reports that the attempt's own bound ended the context, not the caller.
	timedOut := func() bool {
		return ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded)
	}

	result := AttemptResult{WrittenUnknown: attempt.ListWritten && listErr != nil}
	var prebuiltBin string
	if attempt.BuildRoot != "" {
		buildEnv := attempt.BuildEnv
		if buildEnv != nil {
			buildEnv = attempt.Final.Apply(buildEnv)
		}
		spawnTier := ""
		if attempt.TierOnlyLogs {
			spawnTier = attempt.Tier
		}
		started := time.Now()
		bin, cleanup, err := prebuildLym(bounded, LymBuild{
			GoBinary: attempt.GoBinary, Root: attempt.BuildRoot, Parallel: attempt.Parallel, StoreDir: attempt.StoreDir,
			PipeWait: attempt.Guards.PipeWaitDelay, Env: buildEnv, Flags: attempt.BuildFlags,
		}, spawnTier)
		result.PrebuildSeconds = time.Since(started).Seconds()
		if err != nil {
			if bounded.Err() != nil {
				result.ExitCode = 1
				result.TimedOut = timedOut()
				return result
			}
			result.Refusal = fmt.Sprintf("gate test: cannot build lym for the tier: %v; way forward: fix the build, then re-run the same command", err)
			return result
		}
		defer cleanup()
		prebuiltBin = bin
	}

	// One writer for the command's pipe and the guards' lines, which are written concurrently.
	shared := &syncWriter{writer: output}
	guards := attempt.Guards
	guards.Stderr = shared

	started := time.Now()
	completed := 0
	for i, command := range attempt.Commands {
		command.Tier = attempt.Tier
		command.Output = shared
		command.TierOnlyLog = attempt.TierOnlyLogs
		if prebuiltBin != "" {
			command.Env = append(slices.Clone(command.Env), gateslot.PrebuiltLymEnv+"="+prebuiltBin)
		}
		command.Env = attempt.Final.Apply(command.Env)
		outcome := RunCommand(bounded, command, guards)
		result.Started = outcome.Started
		result.Stops = outcome.Stops
		exit := TierExitCode(outcome.WaitErr)
		failedBefore := result.ExitCode != 0
		if !failedBefore {
			result.ExitCode = exit
		}
		logger.Info("gate test: tier command ended", "tier", attempt.Tier, "exit", exit, "error", outcome.WaitErr)
		if !outcome.Started && bounded.Err() == nil {
			refusal := fmt.Sprintf("gate test: could not start the shell for %s in %s: %v; way forward: make the tier's dir an existing directory and put the platform shell on PATH, then re-run the same command", attempt.Tier, command.Dir, outcome.WaitErr)
			if !failedBefore {
				return AttemptResult{Refusal: refusal, PrebuildSeconds: result.PrebuildSeconds}
			}
			// A refusal would drop the earlier failure from the result.
			fmt.Fprintln(shared, refusal)
			result.Started = true
			break
		}
		result.Peaks = append(result.Peaks, outcome.Peaks)
		if exit == 0 {
			completed++
		}
		awaited := i == 0 && attempt.FirstPassed != nil
		if awaited && exit == 0 && bounded.Err() == nil && !result.Stops.Stopped() {
			attempt.FirstPassed()
		}
		if bounded.Err() != nil || result.Stops.Stopped() {
			break
		}
		result.AllRan = i == len(attempt.Commands)-1
		if exit != 0 && (awaited || !attempt.KeepGoing) {
			break
		}
	}
	result.CommandSeconds = time.Since(started).Seconds()
	if prebuiltBin != "" && result.ExitCode != 0 {
		if line := LostPrebuiltLine(attempt.Tier, prebuiltBin); line != "" {
			fmt.Fprintln(shared, line)
		}
	}

	// A context that ended between two commands leaves the rest unrun, which is no pass.
	unfinished := result.ExitCode != 0 || completed < len(attempt.Commands)
	if timedOut() && unfinished {
		result.TimedOut = true
		result.ExitCode = 1
	}
	if ctx.Err() != nil && unfinished {
		result.ExitCode = 1
	}
	if listErr == nil {
		after, err := UntrackedFiles(attempt.Root)
		if err != nil {
			warnUnchecked(shared, attempt, err)
			result.WrittenUnknown = attempt.ListWritten
			return result
		}
		result.StrayLine = strayLineOf(before, after, attempt.Tier)
		if attempt.ListWritten {
			result.Written, result.WrittenUncarried = writtenFiles(attempt.Root, stamps, after)
		}
	}
	return result
}

// warnUnchecked writes to output, and logs, the warning that attempt is not checked for the files it leaves.
// cause is why git could not list the untracked files of the attempt's root.
func warnUnchecked(output io.Writer, attempt Attempt, cause error) {
	line := UncheckedLine(attempt.Tier, attempt.Root, cause)
	logger.Warn(line)
	if _, err := fmt.Fprintln(output, line); err != nil {
		logger.Warn("gate test: the warning that the run is not checked for stray files did not reach its output", "tier", attempt.Tier, "err", err)
	}
}

// CrashSignals names the signals a test runner dies of when it crashes, as opposed to being stopped from outside:
// an abort, a bad instruction, a trap, a bus or segmentation fault and a floating-point fault.
var CrashSignals = map[syscall.Signal]string{
	syscall.SIGABRT: "SIGABRT",
	syscall.SIGILL:  "SIGILL",
	syscall.SIGTRAP: "SIGTRAP",
	syscall.SIGBUS:  "SIGBUS",
	syscall.SIGSEGV: "SIGSEGV",
	syscall.SIGFPE:  "SIGFPE",
}

// TierExitCode returns the exit code of a finished tier or build command from the error of its wait, 0 when it is nil.
// A command a crash signal ended reads as 128 plus the signal's number, as a shell reports it,
// so a test runner or toolchain that died of one reads as a runner crash.
// Any other command that did not exit normally reads as 1.
func TierExitCode(waitErr error) int {
	if waitErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return 1
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		if _, crash := CrashSignals[status.Signal()]; crash {
			return 128 + int(status.Signal())
		}
	}
	return 1
}

// syncWriter serializes the writes of concurrent writers to one writer.
type syncWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

// Write implements io.Writer.
func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(p)
}
