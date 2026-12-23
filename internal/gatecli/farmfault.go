// farmfault.go tells a farm fault, which judges no code, from a failed run.
// It also finds, before a call's first run, that no peer can take a later one.

package gatecli

import (
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
)

// faultedOnFarm reports whether result, the end of a run's rerun, failed for the farm's own state and judged no code.
// The farm then gave no verdict, or the run there was a slice-pressure stop,
// or it hit a resource shortage there with no failed test and no failed build the shortage leaves unexplained.
// A command that failed of its own on the farm and sent back no whole results file judged the code.
func faultedOnFarm(result tierResult) bool {
	if result.failedWithoutResults {
		return false
	}
	if result.noVerdict != "" {
		return true
	}
	if result.record.Host == "" {
		return false
	}
	shortageAlone := result.shortage != "" && result.record.Failed == 0 && !slices.ContainsFunc(result.failures, failedBesideShortage)
	return shortageAlone || stoppedOnSlicePressure(result)
}

// failedBesideShortage reports whether a resource shortage leaves failure unexplained:
// it is a failed build, and no line of it holds a shortage marker.
func failedBesideShortage(failure runFailure) bool {
	return failure.build && resourceShortage([]byte(strings.Join(failure.lines, "\n"))) == ""
}

// awaitPeersAhead waits for a peer that can take the first run of plan that needs one, ahead of the runs before it.
// A call whose runs never fall back to this machine so learns of a peer that takes none before it waits for a slot.
// It returns that run and its end, which halts the call, once no peer can take it, and false when the call may start.
// It neither waits nor fails for a plan whose first run needs a peer, since that run is placed at once.
func (e *execution) awaitPeersAhead(plan []tierRun) (run tierRun, end runEnd, halted bool) {
	if !e.noLocalCandidate() || len(plan) < 2 {
		return tierRun{}, runEnd{}, false
	}
	farms, failed := e.peerFarms(), map[string]string{}
	if route := e.decideRoute(farms, failed, "", 0).Route; route != farmcore.RouteFail && route != farmcore.RouteWait {
		return tierRun{}, runEnd{}, false
	}
	index := slices.IndexFunc(plan, e.needsPeer)
	if index < 1 {
		return tierRun{}, runEnd{}, false
	}
	run = plan[index]
	decision, _ := e.awaitPeers(run, farms, failed, new(time.Duration))
	switch {
	case e.ctx.Err() != nil:
		return run, runEnd{code: 1, halt: true}, true
	case decision.Route == farmcore.RouteFail:
		placed := e.failPlacement(run, farms, failed, decision)
		return run, runEnd{code: placed.code, halt: true, farmFault: placed.farmFault}, true
	}
	return tierRun{}, runEnd{}, false
}

// needsPeer reports whether run is known, before it starts, to need a farm.
// A guard step is judged by the guard tests the call's scope holds for its tier.
// A run the green record holds green whole needs none.
// Neither does a guard step that cannot be built, which is refused as it starts.
func (e *execution) needsPeer(run tierRun) bool {
	if len(run.invocations) == 0 {
		return false
	}
	if run.guardStep {
		moduleDir := resolveRunDir(e.request.root, run.invocations[0].dir)
		guard, err := guardStepRun(e.cfg, moduleDir, run.number, e.guards[run.number], e.request)
		if err != nil {
			return false
		}
		run = guard
	}
	if bar, _ := farmBar(e.cfg, run, e); bar != "" {
		return false
	}
	return e.green == nil || len(e.green.subtract(e.ctx, run, e.env).invocations) > 0
}
