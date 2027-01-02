// farmfault.go tells a farm fault, which judges no code, from a failed run.
// It also finds, before a call's first run, that no peer can take a later one.

package gatecli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/lymnet/farmcore"
)

// faultedOnFarm reports whether result, the end of a run's rerun, failed for the farm's own state and judged no code.
// The farm then gave no verdict, or the run there was a slice-pressure stop,
// or it hit a resource shortage there with no failed test and no failed build the shortage leaves unexplained,
// or the farm lacked a dependency of the run, no test failed and no build failed of the code itself.
// A command that failed of its own on the farm and sent back no whole results file judged the code.
// So does a run with a verdict that kept an edited file, since another run could overwrite it.
func faultedOnFarm(result tierResult) bool {
	if result.failedWithoutResults {
		return false
	}
	if result.noVerdict != "" {
		return true
	}
	if result.record.Host == "" || result.editedLine != "" {
		return false
	}
	shortageAlone := result.shortage != "" && result.record.Failed == 0 && !slices.ContainsFunc(result.failures, failedBesideShortage)
	return shortageAlone || stoppedOnSlicePressure(result) || len(farmLacks(result)) > 0
}

// failedBesideShortage reports whether a resource shortage leaves failure unexplained:
// it is a failed build, and no line of it holds a shortage marker.
func failedBesideShortage(failure runFailure) bool {
	return failure.build && resourceShortage([]byte(strings.Join(failure.lines, "\n"))) == ""
}

// awaitPeersAhead waits for a peer to take each run of plan that cannot run here, ahead of the runs before it.
// It returns the first such run no peer can take and its end, which halts the call, and false when the call may start.
// It neither waits nor fails for a plan whose first run needs a peer none can give, since that run's own start does.
func (e *execution) awaitPeersAhead(plan []tierRun) (run tierRun, end runEnd, halted bool) {
	if len(plan) < 2 {
		return tierRun{}, runEnd{}, false
	}
	for index, run := range plan {
		if !e.noLocalCandidate(run) {
			continue
		}
		farms, failed := e.peerFarms(run), map[string]string{}
		if route := e.decideRoute(run, farms, failed, "", 0).Route; route != farmcore.RouteFail && route != farmcore.RouteWait {
			continue
		}
		if !e.needsPeer(run) {
			continue
		}
		if index == 0 {
			return tierRun{}, runEnd{}, false
		}
		decision, _ := e.awaitPeers(run, farms, failed, new(time.Duration))
		switch {
		case e.ctx.Err() != nil:
			return run, runEnd{code: 1, halt: true}, true
		case decision.Route == farmcore.RouteFail:
			placed := e.failPlacement(run, farms, failed, decision)
			return run, runEnd{code: placed.code, halt: true, unjudged: faultOfFarm(placed.farmFault)}, true
		}
	}
	return tierRun{}, runEnd{}, false
}

// needsPeer reports whether run is known, before it starts, to need a farm.
// A guard step is judged by the guard tests the call's scope holds for its tier.
// A run the green record holds green whole needs none.
// Neither does a guard step that cannot be built, nor a run with no command left once the green record is taken out.
func (e *execution) needsPeer(run tierRun) bool {
	run, free := e.freeToLeave(run)
	if !free {
		return false
	}
	if e.green == nil {
		return true
	}
	run.invocations = e.green.subtract(e.ctx, run, e.env).invocations
	return len(run.invocations) > 0 && !e.holdsNoTierTest(run)
}

// freeToLeave returns run as it would start, a guard step built, and whether it has a command that may go to a farm.
// A guard step that cannot be built has none.
func (e *execution) freeToLeave(run tierRun) (tierRun, bool) {
	if len(run.invocations) == 0 {
		return run, false
	}
	if run.guardStep {
		moduleDir := resolveRunDir(e.request.root, run.invocations[0].dir)
		guard, err := guardStepRun(e.cfg, moduleDir, run.number, e.guards[run.number], e.request)
		if err != nil {
			return run, false
		}
		run = guard
	}
	bar, _ := farmBar(e.cfg, run, e)
	return run, bar == ""
}

// holdsNoTierTest reports whether no command of run would start on any machine:
// its tier's command takes only the packages holding a test of the tier, and none of run's packages holds one.
// It is false for a run that starts its tier's build first.
func (e *execution) holdsNoTierTest(run tierRun) bool {
	if len(run.invocations) == 0 || buildsFirst(run) || !run.readsGoTests(e.request) ||
		!strings.Contains(run.tier.Command, gateslot.TestTargetsPlaceholder) {
		return false
	}
	env := tierCommandEnv(run, e.env, e.request)
	return !slices.ContainsFunc(run.invocations, func(call invocation) bool {
		testTargets, _ := tierTestTargets(e.ctx, e.request.goBinary, resolveRunDir(e.request.root, call.dir), run, call.targets, env)
		return len(testTargets) > 0
	})
}

// judgeRepeatedCrash turns result, a rerun of run, into a failure of the code under test.
// A Go toolchain program crashed in it on the farm machine again, as one did on the farm machine first before it.
// The line saying so replaces the causes, and goes to stderr and the log.
func judgeRepeatedCrash(result *tierResult, stderr io.Writer, run tierRun, first, again string) {
	line := fmt.Sprintf("gate test: %s fails: a Go toolchain program crashed on the farm machines %s and %s alike, so the code under test is what it crashes on",
		runLabel(run), first, again)
	printLine(stderr, line)
	result.log = append(result.log, line+"\n"...)
	result.causes = []string{line}
	result.noVerdict = ""
	result.record.Outcome = "failed"
	result.record.ToolchainCrash = false
}
