// tiercommands.go runs the commands of a tier run on this machine, one invocation after the other.
// It decides when a failed, refused or stopped command ends the run.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// runInvocations prebuilds `lym` when the tier asks and a test the run executes may use it.
// It then runs each invocation of run in order under ctx, stopping at the first non-zero exit.
// A run of explicit targets goes on past it, unless its words stop at the first failed test.
// It still stops once ctx ends or a guard stopped a command.
// env is the call's environment before the tier's own env is added.
// Under a scope kind that reads Go test files, a command holding {test_targets} first narrows each invocation's targets.
// It keeps the packages holding a test of the tier.
// It runs those whose tests belong to one covered tier that keeps its test results under that tier's command.
// An invocation whose every package would go to covered tiers runs unsplit under the tier's own command.
// An invocation with no package holding a test the run executes runs no command.
// A line on request.stderr says so, and in a run of explicit targets names each package directory left out.
// While a command runs, the process cap watches every process carrying env's run marker, when env sets one,
// and the memory guard watches its test binaries, when the request turns it on.
// A command whose heaviest packages would together pass the memory the run may take runs them in parts.
// A tier with memory_mb runs each command under that cap, refusing one it cannot start under it.
// A kill at that cap, or at the session's cap a tier without one keeps, is among the stops.
// It refuses a call whose own args hold a word that sets the results file, since the gate owns those words.
// A passing command that reported no test may hand notice a line naming its invocation.
// It counts as failed when a project it tests was never built.
// So does one in which the test process of an assembly ended before its test session did.
// An invocation of a project that the run's build step leaves out runs no command and counts as failed.
// notice then gets the line saying so.
// A failed run whose prebuilt binary is gone once its commands end hands notice the line saying so.
// quiet hears of a command that prints nothing for a while.
// It returns the first non-zero exit code, the commands it rendered, what the guards stopped and the invocations left,
// and a refusal when a command could not be run at all and none had failed before it.
// After a failed command, one that cannot be run ends the run instead, and notice gets the refusal as a line.
// An invocation counts as left when any of its commands did not run.
func runInvocations(ctx context.Context, run tierRun, counter counter, env []string, request testRequest, quiet gaterun.QuietWatch, notice func(string)) (end tierEnd, refusal string) {
	if len(run.invocations) == 0 {
		return tierEnd{}, ""
	}
	if refusal := resultsArgsRefusal(run.number, run.tier, run.args); refusal != "" {
		return tierEnd{}, refusal
	}
	if needsPrebuiltLym(run, request) {
		bin, cleanup, err := gaterun.PrebuildLym(ctx, lymBuild(run, request))
		if err != nil {
			if ctx.Err() != nil {
				return tierEnd{exit: 1}, ""
			}
			refusal, tentRefused := lymBuildRefusal(run, err)
			return tierEnd{tentRefused: tentRefused}, refusal
		}
		defer cleanup()
		if bin != "" {
			env = append(slices.Clone(env), gateslot.PrebuiltLymEnv+"="+bin)
			defer func() {
				if line := gaterun.LostPrebuiltLine(tierName(run.number), bin); end.exit != 0 && line != "" {
					notice(line)
				}
			}()
		}
	}

	commandEnv := tierCommandEnv(run, env, request)
	cached := cachedCoveredTiers(run, request)
	guards := gaterun.Guards{
		PipeWaitDelay: request.pipeWaitDelay, Niceness: request.niceness, SamplePeriod: request.samplePeriod,
		BusyQuit: request.busyQuit, Watching: request.watching,
		MemoryQuit: request.memoryQuit, MemoryGuarding: request.memoryGuarding,
		Stderr: request.stderr, ProcessCap: request.processCapFor, MemoryGuard: request.memoryGuardFor, Quiet: quiet,
	}
	for i, invocation := range run.invocations {
		dir := resolveRunDir(request.root, invocation.dir)
		if line := unlistedProjectLine(run, invocation, dir, request); line != "" {
			notice(line)
			end.causes = append(end.causes, line)
			if end.exit == 0 {
				end.exit = gatecore.FailedExit
			}
			if goesOnPastFailure(run) {
				continue
			}
			end.left = run.invocations[i+1:]
			return end, ""
		}
		steps := invocationSteps(ctx, run, invocation, dir, cached, env, commandEnv, request)
		for j, step := range steps {
			discoveredBefore := counter.Counts().discovered
			ended := runCommandStep(ctx, run, step, invocation, dir, request, counter, guards)
			stepExit, stepStops, stepRefusal := ended.exit, ended.stops, ended.refusal
			if ended.command != "" {
				end.commands = append(end.commands, ended.command)
			}
			if stepRefusal == "" {
				end.peaks = append(end.peaks, commandPeaks{project: targetProject(run, invocation, dir), peaks: ended.peaks})
			}
			if stepRefusal == "" && stepExit == 0 && ctx.Err() == nil && !stepStops.Stopped() {
				discovered := counter.Counts().discovered - discoveredBefore
				line, fails := judgeEmptyPass(run, invocation, dir, request.root, discovered, counter.result(), isAbsentHere)
				if line != "" {
					notice(line)
				}
				if fails {
					stepExit = gatecore.FailedExit
					end.causes = append(end.causes, line)
				}
			}
			if stepRefusal != "" {
				if end.exit == 0 {
					end.tentRefused = ended.tentRefused
					return end, stepRefusal
				}
				// A refusal would drop the earlier failure from the result.
				notice(stepRefusal)
				end.left = run.invocations[i:]
				return end, ""
			}
			if end.exit == 0 {
				end.exit = stepExit
			}
			if ctx.Err() != nil || stepStops.Stopped() || (stepExit != 0 && !goesOnPastFailure(run)) {
				end.stops, end.left = stepStops, run.invocations[i:]
				if j == len(steps)-1 {
					end.left = run.invocations[i+1:]
				}
				return end, ""
			}
		}
	}
	return end, ""
}

// stepEnd is how one command of a tier run ended.
type stepEnd struct {
	// command is the command as rendered, empty when it could not be rendered.
	command string
	exit    int
	// stops is what the guards stopped.
	stops gaterun.Stops
	// peaks is the most memory the command held.
	peaks gaterun.MemoryPeaks
	// refusal is why the command could not be run at all, empty for one that ran.
	refusal string
	// tentRefused is set with refusal when no tent started for the command.
	tentRefused bool
}

// runCommandStep renders the command of step for invocation inv of run and runs it in dir under ctx, into counter.
// dir is an absolute directory of the request's worktree.
func runCommandStep(ctx context.Context, run tierRun, step commandStep, inv invocation, dir string, request testRequest, counter counter, guards gaterun.Guards) stepEnd {
	tent := request.tents.of(run.number)
	results, args := startInvocationResults(run, counter, inv.share, dir, tent)
	command := ""
	resultsFile, err := quoteAll([]string{results.path})
	if err == nil {
		command, err = renderStepCommand(run, step, inv, dir, gateShellText{resultsFile: resultsFile[0]}, args, request)
	}
	if err != nil {
		results.discard()
		return stepEnd{refusal: err.Error()}
	}

	outcome := gaterun.RunCommand(ctx, gaterun.Command{
		Tier: tierName(run.number), Line: command, Dir: dir, Env: step.env, Output: counter,
		MemoryLimit: run.tier.MemoryLimit(), MemoryMB: run.tier.MemoryMB,
		SessionCapKey: configengine.KeyName(reedengine.ConfigSpec().Name, reedengine.PaneMemoryMaxKey), Tent: tent,
	}, guards)
	runErr := outcome.WaitErr
	if tentrun.IsRefusal(runErr) {
		results.discard()
		return stepEnd{command: command, refusal: tentRefusal("the command of "+tierName(run.number), runErr), tentRefused: true}
	}
	exit := gaterun.TierExitCode(runErr)
	logger.Info("gate test: tier command ended", "tier", tierName(run.number), "exit", exit, "error", runErr, "memory_cap_kill", outcome.CapKilled, "session_cap_kill", outcome.CarriedCapKilled)
	exit = results.finish(counter, exit, func() bool { return holdsTestFile(run.tier, request.root, dir) })
	if errors.Is(runErr, proc.ErrMemoryCap) && ctx.Err() == nil {
		if run.tier.MemoryMB == 0 {
			return stepEnd{command: command, refusal: gaterun.ScopeStartRefusal("the command of "+tierName(run.number), dir, runErr)}
		}
		return stepEnd{command: command, refusal: gaterun.TierMemoryCapRefusal(tierName(run.number), run.tier.MemoryMB, dir, runErr)}
	}
	if !outcome.Started && ctx.Err() == nil {
		return stepEnd{command: command, refusal: fmt.Sprintf("gate test: could not start the shell for %s in %s: %v; way forward: make the tier's dir an existing directory and put the platform shell on PATH, then re-run the same command", tierName(run.number), dir, runErr)}
	}
	return stepEnd{command: command, exit: exit, stops: outcome.Stops, peaks: outcome.Peaks}
}
