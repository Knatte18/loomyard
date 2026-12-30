// command.go runs one rendered tier command under the process cap, the memory guard and the CPU watchdog.

package gaterun

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// Command is one rendered shell command of a tier, with where it runs and what bounds it.
type Command struct {
	// Tier is the tier's label, such as tier0, which the command's logs and lines name.
	Tier string
	// Line is the shell line.
	Line string
	// Dir is the directory the shell runs in.
	Dir string
	// Env is the shell's environment.
	// Its run marker entry, when it holds one, names the processes the process cap counts.
	Env []string
	// Output receives the command's stdout and stderr.
	Output io.Writer
	// MemoryLimit is the bytes the command's tree may hold; 0 keeps the memory cap of the calling process.
	MemoryLimit int64
	// MemoryMB is the memory limit in MB, which the line of a kill at it names.
	MemoryMB int
	// SessionCapKey is the full name of the config key that caps the memory of the calling session.
	// The line of a kill at that cap names it.
	SessionCapKey string
	// TierOnlyLog makes the spawn line name the tier alone, with no directory or command line.
	TierOnlyLog bool
	// Tent is where the shell runs; nil runs it outside a tent.
	Tent *tentrun.Tent
}

// Guards are the bounds a command runs under.
type Guards struct {
	// PipeWaitDelay is how long the command's output is still read after its shell exits.
	PipeWaitDelay time.Duration
	// Niceness is the nice value of the shell on Unix; 0 is the default.
	Niceness int
	// SamplePeriod is how often the CPU watchdog and the process cap sample; 0 or less starts no process cap.
	SamplePeriod time.Duration
	// BusyQuit is the CPU watchdog's busy window.
	BusyQuit time.Duration
	// Watching turns the CPU watchdog on.
	Watching bool
	// MemoryQuit is the bytes a test binary's tree may hold before the memory guard kills it.
	MemoryQuit int64
	// MemoryGuarding turns the memory guard on.
	MemoryGuarding bool
	// Stderr receives the lines the CPU watchdog and the memory guard print.
	Stderr io.Writer
	// ProcessCap runs the process cap over the processes carrying marker until ctx ends.
	// It returns the line of a tripped cap, or "".
	// Nil means the production cap.
	ProcessCap func(ctx context.Context, marker string) string
	// MemoryGuard runs the memory guard over the tree under pid until ctx ends, and returns its kills and readings.
	// Nil means the production guard.
	MemoryGuard func(ctx context.Context, pid int) GuardReport
	// Quiet hears of a command that prints nothing for a while; it stops nothing.
	Quiet QuietWatch
}

// Outcome is how one command ended.
type Outcome struct {
	// Started reports whether the shell process started.
	Started bool
	// WaitErr is the error of the wait for the shell, or of a start that failed.
	// It is a tentrun.Refusal when no tent started, and the line then never ran.
	WaitErr error
	// CapKilled reports a kernel kill of a process of the command at its own memory limit.
	CapKilled bool
	// CarriedCapKilled reports a kernel kill at the memory cap of the calling process.
	CarriedCapKilled bool
	// Stops is what the guards stopped.
	Stops Stops
	// Peaks is the most memory the command held.
	Peaks MemoryPeaks
}

// RunCommand runs command's shell line as a child tied to this process and waits for it.
// While it runs, the process cap, the memory guard, the CPU watchdog and the quiet watch follow it as guards says.
// A cancelled ctx kills the command's tree.
// Every guard has ended when it returns.
func RunCommand(ctx context.Context, command Command, guards Guards) Outcome {
	marker := runMarker(command.Env)
	runCap := guards.ProcessCap
	if runCap == nil {
		runCap = func(ctx context.Context, marker string) string {
			return newProcessCap(marker, guards.SamplePeriod).run(ctx)
		}
	}
	runGuard := guards.MemoryGuard
	if runGuard == nil {
		runGuard = func(ctx context.Context, pid int) GuardReport {
			return newMemoryGuard(guards.MemoryQuit, guards.Stderr).run(ctx, pid)
		}
	}

	cmd := NewShellChild(ctx, command.Line)
	cmd.Dir = command.Dir
	cmd.Env = command.Env
	// One writer for both streams keeps os/exec from writing to it from two goroutines.
	clock := newOutputClock(command.Output, guards.Quiet.Repeats)
	cmd.Stdout, cmd.Stderr = clock, clock
	if command.TierOnlyLog {
		logger.Info("gate test: spawning tier command", "tier", command.Tier)
	} else {
		logger.Info("gate test: spawning tier command", "tier", command.Tier, "dir", command.Dir, "command", command.Line)
	}

	// A guarded command whose shell never starts has no reading, though a guard was set over it.
	missing := PeaksUnguarded
	if guards.MemoryGuarding {
		missing = peaksUnread
	}
	outcome := Outcome{Peaks: MemoryPeaks{Missing: missing}}
	stay, err := command.Tent.Enter(ctx, cmd)
	if err != nil {
		outcome.WaitErr = err
		return outcome
	}
	watchCtx, stopWatching := context.WithCancel(ctx)
	defer stopWatching()
	var watchdogDone sync.WaitGroup
	outcome.CapKilled, outcome.CarriedCapKilled, outcome.WaitErr = RunTiedChild(cmd, guards.PipeWaitDelay, guards.Niceness, command.MemoryLimit, func(pid int) {
		if marker != "" && guards.SamplePeriod > 0 {
			watchdogDone.Add(1)
			go func() {
				defer watchdogDone.Done()
				outcome.Stops.ProcessCap = runCap(watchCtx, marker)
			}()
		}
		if guards.MemoryGuarding {
			watchdogDone.Add(1)
			go func() {
				defer watchdogDone.Done()
				report := runGuard(watchCtx, pid)
				outcome.Stops.GuardKills, outcome.Peaks = report.Kills, report.Peaks
			}()
		}
		if guards.Quiet.After > 0 {
			watchdogDone.Add(1)
			go func() {
				defer watchdogDone.Done()
				guards.Quiet.run(watchCtx, clock, func() []string { return runningCommands(pid) })
			}()
		}
		if !guards.Watching {
			return
		}
		watchdogDone.Add(1)
		go func() {
			defer watchdogDone.Done()
			newWatchdog(guards.BusyQuit, guards.SamplePeriod, guards.Stderr).run(watchCtx, pid)
		}()
	})
	stopWatching()
	watchdogDone.Wait()
	outcome.WaitErr = stay.End(outcome.WaitErr)
	outcome.Started = cmd.Process != nil
	if outcome.CapKilled {
		outcome.Stops.MemoryCap = TierMemoryCapLine(command.Tier, command.MemoryMB)
	}
	if outcome.CarriedCapKilled {
		outcome.Stops.MemoryCap = CarriedCapKillLine(command.Tier, tierKeyName(command.Tier, TierMemoryMBLeaf), command.SessionCapKey)
	}
	return outcome
}
