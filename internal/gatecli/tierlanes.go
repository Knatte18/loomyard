// tierlanes.go takes the planned runs of one call to their ends.
// They run in turn, or in two lanes beside each other when some may go to a farm while others stay on this machine.

package gatecli

import (
	"cmp"
	"maps"
	"sync"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/lymnet/farmcore"
)

// plannedEnd is a run of the plan that started, with how it ended.
type plannedEnd struct {
	run tierRun
	end runEnd
}

// runPlan runs plan and returns the end of each run that started, in plan order, once all of them have ended.
// reached are the runs of the plan the call got to, which a --stop-on-fail call cuts short.
// No run starts once another has halted the call.
func (e *execution) runPlan(plan []tierRun) (ended []plannedEnd, reached []tierRun) {
	if onFarm := e.farmLane(plan); onFarm != nil {
		return e.runInLanes(plan, onFarm), plan
	}
	for i, run := range plan {
		end := e.runPlanned(run)
		ended = append(ended, plannedEnd{run, end})
		if end.halt {
			return ended, plan[:i+1]
		}
		if e.request.stopOnFail && stopsCall(end) && i+1 < len(plan) {
			printLine(e.request.stderr, stopOnFailLine(cmp.Or(end.blockedBy, runLabel(run)), plan[i+1:]))
			return ended, plan[:i+1]
		}
	}
	return ended, plan
}

// runPlanned runs one run of the plan and returns how it ended.
func (e *execution) runPlanned(run tierRun) runEnd {
	if run.guardStep {
		return e.runGuard(run)
	}
	return e.runListed(run)
}

// farmLane reports, per run of plan, whether it goes in the lane of the runs that may leave this machine.
// It returns nil for a plan whose runs go in turn: one with no run for either lane, and that of a --stop-on-fail call.
func (e *execution) farmLane(plan []tierRun) []bool {
	if e.request.stopOnFail || !e.cfg.Farm.Enabled {
		return nil
	}
	onFarm, staysHere := make([]bool, len(plan)), false
	for i, run := range plan {
		_, onFarm[i] = e.freeToLeave(run)
		staysHere = staysHere || !onFarm[i] && (len(run.invocations) > 0 || run.buildOnly)
	}
	if !staysHere {
		return nil
	}
	leaves := false
	for i, run := range plan {
		onFarm[i] = onFarm[i] && e.needsPeer(run) &&
			e.decideRoute(run, e.peerFarms(run), map[string]string{}, "", 0).Route != farmcore.RouteHere
		leaves = leaves || onFarm[i]
	}
	if !leaves {
		return nil
	}
	return onFarm
}

// laneRun is how one run of a lane ended, with what it added to the call's failures and measurements.
type laneRun struct {
	end      runEnd
	failed   []failedRun
	measured []gateslot.Measurement
}

// planLanes is the state the two lanes of one plan share.
type planLanes struct {
	plan    []tierRun
	printed *sectionedOutput
	// halted is set once a run has halted the call.
	halted atomic.Bool
	// runs holds the end of each run of plan that started, each written by its own lane alone.
	runs []*laneRun
}

// run takes the runs of the plan that onFarm marks as lane to their ends in exe, in plan order.
func (l *planLanes) run(exe *execution, onFarm []bool, lane bool) {
	for i, run := range l.plan {
		if onFarm[i] != lane {
			continue
		}
		if l.halted.Load() {
			l.printed.end(i, false)
			continue
		}
		exe.out, exe.request.stderr = l.printed.writers(i)
		exe.failed, exe.measured = nil, nil
		end := exe.runPlanned(run)
		l.runs[i] = &laneRun{end: end, failed: exe.failed, measured: exe.measured}
		if end.halt {
			l.halted.Store(true)
		}
		// A halt without an outcome answers with an envelope, which stays the last thing on stdout.
		l.printed.end(i, end.halt && !end.ran)
		exe.request.turn.letOthersStart()
	}
}

// runInLanes runs the runs of plan that onFarm marks beside the others, each lane in plan order.
// It returns the end of each run that started, in plan order, once both lanes have ended.
// One run at a time holds slots of this machine, whichever lane it is of.
// What the runs print goes out run by run in plan order.
// The failures and measurements of the runs join e's in plan order too.
func (e *execution) runInLanes(plan []tierRun, onFarm []bool) []plannedEnd {
	out, request, failed, measured := e.out, e.request, e.failed, e.measured
	lanes := &planLanes{plan: plan, printed: newSectionedOutput(out, request.stderr, len(plan)), runs: make([]*laneRun, len(plan))}
	phases := &lanePhases{report: request.phase}
	turn := newMachineTurn()
	e.request.turn = turn
	e.request.observer = oneAtATime(request.observer)
	here := e.laneHere()
	if here.tempSpace != nil {
		defer here.tempSpace.stop()
	}
	e.request.phase, here.request.phase = phases.of(0), phases.of(1)

	hereEnded := make(chan struct{})
	go func() {
		defer close(hereEnded)
		turn.awaitStart(here.ctx)
		lanes.run(here, onFarm, false)
		phases.end(1)
	}()
	lanes.run(e, onFarm, true)
	phases.end(0)
	<-hereEnded

	e.out, e.request, e.shared = out, request, nil
	e.failed, e.measured = failed, measured
	var ended []plannedEnd
	for i, run := range lanes.runs {
		if run == nil {
			continue
		}
		ended = append(ended, plannedEnd{plan[i], run.end})
		e.failed = append(e.failed, run.failed...)
		e.measured = append(e.measured, run.measured...)
	}
	return ended
}

// laneHere returns an execution of the same call for the lane of the runs that stay on this machine.
// It shares e's build outcomes, under a lock both then hold, and its green record.
// All else a run changes is its own.
// The caller stops its watch of the temporary space.
func (e *execution) laneHere() *execution {
	if e.builds == nil {
		e.builds = map[gateslot.BuildID]buildOutcome{}
	}
	if e.shortBuilds == nil {
		e.shortBuilds = map[gateslot.BuildID][]gateslot.Unjudged{}
	}
	e.shared = &laneMutex{}
	request := e.request
	request.farmSendings = &farmSendings{}
	here := &execution{
		ctx: e.ctx, request: request, cfg: e.cfg, location: e.location, inHub: e.inHub, plain: e.plain, paired: e.paired,
		peer: e.peer, keptOff: e.keptOff, startListener: e.startListener, reportLag: e.reportLag,
		pool: e.pool, inherited: e.inherited, placeOn: e.placeOn, env: e.env, tentEnv: e.tentEnv, accounts: e.accounts,
		runLogDir: e.runLogDir, slug: e.slug, priority: e.priority, tierList: e.tierList, guards: e.guards,
		green: e.green, uncommitted: e.uncommitted, builds: e.builds, shortBuilds: e.shortBuilds, shared: e.shared,
		callID: e.callID, slotClock: e.slotClock, choiceClock: e.choiceClock, buildClock: e.buildClock,
		executor: e.executor, farmLeaser: e.farmLeaser, peerLeasers: e.peerLeasers, choicePeriod: e.choicePeriod,
		listUntracked: e.listUntracked, budget: e.budget, ratchet: e.ratchet, touched: e.touched, touchedTests: e.touchedTests,
		commitsLacked: maps.Clone(e.commitsLacked), host: e.host,
	}
	if e.tempSpace != nil {
		here.tempSpace = watchTempSpace(e.tempSpace.dir, tempSpaceInterval, e.tempSpace.read)
	}
	return here
}

// laneMutex guards what the lanes of a call share.
// A nil one guards nothing, for a call whose runs go in turn.
type laneMutex struct {
	mu sync.Mutex
}

// hold locks m and returns its unlock.
func (m *laneMutex) hold() (unlock func()) {
	if m == nil {
		return func() {}
	}
	m.mu.Lock()
	return m.mu.Unlock
}
