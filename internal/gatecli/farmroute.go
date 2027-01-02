// farmroute.go decides whether a tier run goes to the farm and takes it there:
// the listener's start, the farm lease, the fallback to this machine and the one local rerun.

package gatecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
)

// hostFlag is the `lym gate test` flag, without its dashes, that replaces beam.gate_host for one call.
const hostFlag = "host"

// farmBar returns why run may not go to the farm under cfg, as the cause a call prints and records, or "" when it may.
// The language of run's tier decides it, whatever the hub's own is.
// A tier that asks for every slot stays unless it is manual and the call names no gate key.
// That cause names the way forward and is printed, as printed reports.
// A run the farm's placement rules allow still stays when a directory of its commands resolves no such toolchain.
// It also stays when two of those directories resolve different ones.
// That cause names the directory and the way forward, such as the language's build step that makes a .venv.
// That cause is printed on a call whose host is auto or farm, which printed reports.
// A run stays too when no farm run can be sent the dependencies its worktree names for it.
// A Python run's cannot be sent when the uv.lock of its folder cannot be read or is of another version than 1.
// Nor can they when its install takes a package from git, or one with no wheel that fits the farm.
// Nor can they when a uv command of it installs from the addresses its uv.lock names.
// A run whose lock file git ignores stays as well, since the farm would not be sent that file.
// A hub whose call chose no peer stays here naming the peer's cause.
func farmBar(cfg gateslot.Config, run tierRun, e *execution) (cause string, printed bool) {
	tier := tierName(run.number)
	row, language := cfg.LanguageOf(run.tier).Name, farmLanguage(cfg, run.tier)
	var counted langtable.Counter
	if kind, declared := run.tier.CounterKind(); declared {
		counted = kind.Declaration()
	}
	resultsFile, invocations := run.tier.ResultsFormat() != langtable.ResultsNone, len(run.invocations)
	switch {
	case !cfg.Farm.Enabled:
		return keyName(gateslot.FarmEnabledKey) + " is false", false
	case e.peer.Bar != farmcore.PeerChosen:
		return peerCause(e.peer), false
	case !e.paired:
		return "the hub holds no farm token, which the hub's next gate call with a chosen peer makes", false
	case language == "":
		return fmt.Sprintf("the %s scoper names no farm language, so its tier runs stay on this machine", row), false
	case e.placeOn == beamsetting.GateHostLocal:
		return "the call's host is local", false
	case slices.ContainsFunc(e.request.args, func(arg string) bool { return testFlagName(arg) == "overlay" }):
		return "the call holds an -overlay flag, whose files are on this machine alone", false
	case e.request.checkoutRoot != "":
		return "the call runs on a temp checkout, which only this machine holds", false
	case e.plain:
		return "the call runs in a plain git worktree of the hub's repository, whose tier runs stay on this machine", false
	case e.pool == nil:
		return "the call runs outside a hub", false
	case e.inherited:
		return "the call runs inside the slot an enclosing gate run holds", false
	case e.request.copies != 0:
		return "the call runs --copies", false
	case counted.ResultsFileStaysLocal && resultsFile:
		return tierKeyName(tier, tierResultsLeaf) + " asks for a results file, which no farm run can write or send back", false
	case counted.CountsPerInvocation && invocations > 1:
		return fmt.Sprintf("the run has %d invocations, and the farm counts the output of every invocation together", invocations), false
	case counted.OneInvocationPerResultsFile && resultsFile && invocations > 1:
		return fmt.Sprintf("the run has %d invocations, and one results file would hold the runs of every invocation", invocations), false
	case run.buildOnly:
		return "the run builds only, since its scope selected no test class, and the build alone runs on this machine", false
	case run.tier.MemoryMB != 0:
		return tierKeyName(tier, tierMemoryMBLeaf) + " is set, and a tier with a memory cap runs on this machine alone", false
	case run.tier.NoFarm && e.request.host != beamsetting.GateHostFarm && !upkeepOnFarm(e.request):
		return fmt.Sprintf("%s is false, which only the call's own --%s %s, or the %q gate key with no --%s, overrides",
			tierKeyName(tier, tierFarmLeaf), hostFlag, beamsetting.GateHostFarm, gateslot.UpkeepGateKey, hostFlag), false
	case run.tier.Slots == 0 && !run.tier.Manual:
		return fmt.Sprintf("%s is all, which on a farm makes every peer's runs wait, so only a tier with %s true may ask for it there; "+
			"way forward: set %s to a count, or for a benchmark set %s to true and run the tier by a direct call",
			tierKeyName(tier, tierSlotsLeaf), tierKeyName(tier, tierManualLeaf),
			tierKeyName(tier, tierSlotsLeaf), tierKeyName(tier, tierManualLeaf)), true
	case run.tier.Slots == 0 && e.request.gate != "":
		return fmt.Sprintf("%s is all, which on a farm makes every peer's runs wait, so no call of a gate key may ask for it there; "+
			"way forward: run the tier by a direct call, `lym gate test --tier %d --%s %s`",
			tierKeyName(tier, tierSlotsLeaf), run.number, hostFlag, beamsetting.GateHostFarm), true
	case testsUnbuiltProject(run, e.request):
		return "the run names a project its build step does not build for it, which this machine fails before it starts", false
	case e.holdsNoTierTest(run):
		return fmt.Sprintf("no package of the run holds a %s test, so no command of it is left to run", tier), false
	}
	// A cancelled call kills the toolchain's programs, so its failed read says nothing of the toolchain.
	if _, err := e.runToolchain(run); err != nil && e.ctx.Err() == nil {
		return err.Error(), true
	}
	if cause := e.dependencyCause(run); cause != "" {
		return cause, false
	}
	return e.ignoredLockCause(run), false
}

// upkeepOnFarm reports whether request is an upkeep call that names no host.
// Such a call's tier runs go to the farm while one is up.
// The upkeep checks run on the main branch beside the hub's working runs, so they keep this machine free for them.
func upkeepOnFarm(request testRequest) bool {
	return request.gate == gateslot.UpkeepGateKey && request.host == ""
}

// placeRun decides where run goes, and runs it when the farm takes it.
// done reports that end is how the run ended: on the farm, or with a wait that halts the call.
// Otherwise the run is the caller's to run on this machine.
// It runs in held when the weighing already took local slots, and in slots of its own when held is nil.
// Every placement is logged to the trace and kept for the run's records.
// A run that stays here prints why.
// A barred run prints it only when the call asks for the farm,
// or when the directories of run's commands resolve no one toolchain of the farm language of its tier.
// A run of a row this machine keeps off never takes local slots once it may leave the machine.
// A farm attempt of it, or of a call pinned to the farm, that ran nothing is placed again on another peer.
// A lease a draining listener withdrew is one such, and its peer stays a candidate once,
// so the run waits out the listener's restart.
// That holds unless the run cannot be sent to any farm.
// The run halts, with the way forward, once no peer is left.
// A farm-first run whose farm attempt ran nothing is placed once more while its peer is expected to take runs again.
// So through a listener's restart it waits for that peer.
// A finalize run that prefers the farm also goes to the next connected peer first, and here once none is left.
func (e *execution) placeRun(run tierRun) (end runEnd, done bool, held *heldSlots) {
	local := gateslot.MachineLocal.String()
	if bar, printed := farmBar(e.cfg, run, e); bar != "" {
		e.notePlacement(run, gateslot.PlacementRecord{Machine: local, Cause: bar})
		if printed || e.asksForFarm() {
			printLine(e.request.stderr, stayLine(run, bar))
		}
		return runEnd{}, false, nil
	}
	wait := slotWait{start: e.slotNow()}
	// The waits that count against the run's bound add up here over every placement, so the farm-first bound covers them all.
	spent := e.peerWait()
	failed, handedOver := map[string]string{}, map[string]bool{}
	for {
		placed := e.placeTier(run, failed, spent)
		record := gateslot.PlacementRecord{Machine: local, Cause: placed.cause, Choice: placed.choice}
		switch {
		case placed.code != 0:
			return runEnd{code: placed.code, halt: true, unjudged: faultOfFarm(placed.farmFault)}, true, nil
		case placed.farm != nil:
			// The granting peer's throttle as it stands at the grant decides the run, since one may start or end during the wait.
			throttle := e.farmThrottle(placed.farmPeer)
			if throttle.on() {
				until := throttle.until
				record.ThrottledUntil = &until
			}
			record.Machine = gateslot.MachineFarm.String()
			e.notePlacement(run, record)
			granted := time.Now()
			end = e.runFarm(run, placed.farm, wait, placed.farmMachine, placed.farmThreads, throttle.on(), nil)
			e.startReported = end.fallback != ""
			if end.fallback == "" {
				return end, true, nil
			}
			if !end.localOnly && e.ctx.Err() == nil {
				if e.handOver(run, placed.farmPeer, end.fallback, granted, failed, handedOver) {
					continue
				}
			}
			record.Machine, record.Cause = local, end.fallback
		case placed.local != nil:
			e.notePlacement(run, record)
			if placed.cause != "" {
				printLine(e.request.stderr, stayLine(run, placed.cause))
			} else {
				printLine(e.request.stderr, localPickLine(run, placed.choice))
			}
			return runEnd{}, false, &heldSlots{lease: placed.local, wait: slotWait{start: wait.start, held: e.slotNow()}}
		}
		e.notePlacement(run, record)
		if e.ctx.Err() == nil {
			printLine(e.request.stderr, stayLine(run, record.Cause))
		}
		return runEnd{}, false, nil
	}
}

// handOver reports whether run is placed on a peer once more, and prints where it goes.
// Its farm attempt on peer, begun at granted, ran nothing, for cause.
// The first time peer is expected to take runs again, it stays a candidate and is added to handedOver.
// So does a peer back on a connection made since granted.
// Otherwise a run with no local candidate or of a finalize call that prefers the farm adds it to failed.
// Any other run is then placed on no peer again.
func (e *execution) handOver(run tierRun, peer, cause string, granted time.Time, failed map[string]string, handedOver map[string]bool) bool {
	next := "it tries the next connected peer"
	farm := farmNamed(e.peerFarms(run), peer)
	switch {
	case !e.noLocalCandidate(run) && !e.farmFirst():
		return false
	case !handedOver[peer] && (pendingFarm(farm) || farm.err == nil && farm.view.since.After(granted)):
		handedOver[peer] = true
		next = "it goes to another connected peer, or waits for that peer to take runs again"
	case !e.noLocalCandidate(run) && !e.finalizePrefersFarm():
		return false
	default:
		failed[peer] = cause
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s ran nothing on the peer %s: %s; %s", runLabel(run), peer, cause, next))
	return true
}

// notePlacement keeps placement for the records of run's attempts and logs it to the trace.
func (e *execution) notePlacement(run tierRun, placement gateslot.PlacementRecord) {
	e.placement = &placement
	fields := []any{"tier", runLabel(run), "machine", placement.Machine, "cause", placement.Cause}
	if choice := placement.Choice; choice != nil {
		fields = append(fields, "pick", choice.Machine, "pinned", choice.Pinned, "farm_first", choice.FarmFirst, "wait_decided", choice.WaitDecided,
			"local_finish_s", choice.LocalFinishSec, "farm_finish_s", choice.FarmFinishSec,
			"local_run_s", choice.LocalRunSec, "local_overrun", choice.LocalOverrun, "farm_run_s", choice.FarmRunSec,
			"local_wait_s", choice.LocalWaitSec, "farm_wait_s", choice.FarmWaitSec,
			"local_slots", choice.LocalSlots, "local_holders", len(choice.LocalHolders), "local_waiters", len(choice.LocalWaiters),
			"farm_host", choice.FarmHost, "waiting", choice.Waiting, "priority", choice.Priority, "local_unread", choice.LocalUnread)
		if queue := choice.FarmQueue; queue != nil {
			fields = append(fields, "farm_slots", queue.Slots, "farm_pool", queue.Pool,
				"farm_holders", len(queue.Holders), "farm_queued", len(queue.Queued), "farm_hold", queue.Hold)
		}
	}
	if placement.ThrottledUntil != nil {
		fields = append(fields, "throttled_until", placement.ThrottledUntil.Format(time.RFC3339))
	}
	logger.Info("gate test: tier run placed", fields...)
}

// asksForFarm reports whether the call's --host, its beam.gate_host or its upkeep or finalize gate key names the farm.
// All but the --host count only on a call with no --host in the hub's own worktree with the farm on.
// Such a call prints why a tier run stays on this machine, since its caller expects the farm.
func (e *execution) asksForFarm() bool {
	return e.request.host == beamsetting.GateHostFarm || e.placeOn == beamsetting.GateHostFarm || e.finalizePrefersFarm()
}

// gateHostKeyName returns the full name of beam.gate_host.
func gateHostKeyName() string {
	return configengine.KeyName(beamsetting.Module, beamsetting.GateHostKey)
}

// gateHost returns where the tier runs of request go: auto, local, farm or farm-first.
// The --host value decides when the call gives one.
// An upkeep call with no --host goes to the farm, whatever beam.gate_host says.
// Otherwise beam.gate_host of the worktree at location decides, read up the board's project chain to the prime.
// A setting that does not read prints its cause, and the call places its tier runs as auto does.
func gateHost(location *lymcwd.Location, request testRequest) string {
	if request.host != "" {
		return request.host
	}
	if upkeepOnFarm(request) {
		return beamsetting.GateHostFarm
	}
	host, err := lookupGateHost(location)
	if err != nil {
		printLine(request.stderr, fmt.Sprintf("gate test: cannot read %s, so each tier run waits where it is expected to finish first: %v; way forward: fix what the error names, or pass --%s",
			gateHostKeyName(), err, hostFlag))
		return beamsetting.GateHostAuto
	}
	return host
}

// lookupGateHost reads beam.gate_host for the worktree at location.
// The prime reads its own files, and any other worktree the chain up the board's project links to the prime.
func lookupGateHost(location *lymcwd.Location) (string, error) {
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return "", err
	}
	slug := location.WorktreeName
	if slug == prime.WorktreeName {
		slug = ""
	}
	chain, err := hubgeom.TaskSettingChain(prime, slug)
	if err != nil {
		return "", err
	}
	return dobbyengine.LookupGateHost(chain)
}

// mayStartListener reports whether the call may start its hub's farm listener.
// The hub must hold a farm token and have the farm turned on.
// A call in a plain git worktree may not, since its tiers run on this machine.
func (e *execution) mayStartListener() bool {
	return e.paired && !e.plain && e.cfg.Farm.Enabled
}

// ensureFarmListener starts the farm listener of the hub of location unless one is live.
// A live listener is left as it is, a draining one included, so no call ends a listener mid-drain.
func ensureFarmListener(location *lymcwd.Location) error {
	_, live, err := readListener(farmPaths(location))
	if err != nil || live {
		return err
	}
	return startFarmListener(location, listenerStartBound)
}

// runFarm runs run on the farm under lease, which it releases, and returns how the run ended.
// wait is when the wait for the lease started.
// machine names the farm machine, and threads is its thread count, 0 when unknown.
// The CPUs the lease names stand in place of threads.
// throttled says the farm machine was throttled as the lease was granted.
// The farm runs the tier with the farm's parallel, or the throttle's, and a rerun here with this machine's.
// A runEnd with fallback set says nothing ran, and the lease is already released.
// Its localOnly is set when the run cannot be sent to any farm, which no other peer would take either.
// An attempt with no verdict keeps its own record and is rerun once on this machine.
// So is one that ends in a shortage, a runner crash or a slice-pressure stop.
// So is one that failed since the farm lacks a dependency, which its record names.
// Such a run had no failing test and no build failure of the code.
// For a row this machine keeps off the rerun goes to a connected peer instead, placed as the first attempt was.
// So does the rerun of a call pinned to the farm, unless skipped tests are its only cause.
// So does that of a finalize call that prefers the farm, and it runs here once no peer takes it.
// after is that earlier attempt's rerun, nil for a first attempt; the rerun's own end stands.
// The exception is a farm fault or a missing verdict in such a finalize call's rerun, after which the run goes here.
// A command that failed there with no whole results file is such a missing verdict, since only a run here can judge it.
// So does a passing rerun of it with skipped tests that cannot be selected.
// A Go toolchain crash in a rerun that repeats one on another machine is a failure of the code.
// A passing one in which tests skipped for a program or host capability the farm lacks stands for its other tests.
// The tests this farm is expected to skip run on this machine beside the attempt, from when the worktree has been sent.
// That run ends with an attempt that judged no code, and a skipped test it missed runs once the lease is released.
// The skipped tests run here so after an attempt that failed on the code too.
// After a passing attempt whose skipped tests cannot be selected, the whole tier is rerun on this machine;
// after a failed one they are only named.
// A rerun on a peer of a run that never moves to this machine fails instead of passing with such skips.
// On an upkeep call with no --host such a pass stands with its skips named.
// A test that skipped for a program the farm run had on PATH, as its result names its toolchains, fails the pass instead.
// The budget re-run of an attempt whose verdict stands runs on the farm under the same lease, as a follow-up run,
// so it adds no slot holder on either machine.
// A budget re-run the farm cannot start runs on local slots of its own once the lease is released.
// So does one that ends with no verdict on the farm.
// A row this machine keeps off and a call pinned to the farm have no such re-run.
// Their budget is left unconfirmed instead.
func (e *execution) runFarm(run tierRun, lease farmLease, wait slotWait, machine string, threads int, throttled bool, after *farmRerun) runEnd {
	threads = farmThreads(lease.Answer(), threads)
	if note := farmStorageNote(e.cfg.Farm.Storage, lease.Answer()); note != "" {
		printLine(e.request.stderr, fmt.Sprintf("gate test: %s %s", runLabel(run), note))
	}
	beside := e.besideFarm(run, lease.Answer().Machine)
	// The lease's release is deferred after this, so it never waits for the local run's end.
	defer beside.stop()
	release := sync.OnceFunc(func() {
		if err := lease.Release(); err != nil {
			logger.Warn("gate test: could not release the farm lease", "dir", e.request.root, "cause", err)
		}
	})
	defer release()

	wait.held = e.slotNow()
	e.restartTempReadings()
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	if e.request.observer.Started != nil {
		e.request.observer.Started(run.number)
	}
	secrets, err := farmSecrets(e.location)
	if err != nil {
		return runEnd{fallback: err.Error(), localOnly: true}
	}
	language, row := farmLanguage(e.cfg, run.tier), e.cfg.LanguageOf(run.tier)
	tree := worktreeTree{
		root: e.request.root, secrets: secrets, language: language, row: row, languages: e.cfg.Languages, goBinary: e.request.goBinary, env: e.env,
		toolchains: func(read farmwire.Language) farmcaller.ToolchainReader { return e.dependencyToolchain(run, read) },
		restored:   e.restoredProjects,
		commands:   func(read farmwire.Language) []farmcaller.RunCommand { return e.dependencyCommands(run, read) },
		listener:   farmPaths(e.location), fetchRoot: farmFetchRoot(e.location),
		build: languageBuildLine(e.cfg, row.Name, e.location.AnchorRel, "."),
		data:  func() (farmcaller.DataDirs, error) { return e.farmData(run) },
	}
	result := runFarmAttempt(e.ctx, e.out, e.runOnFarm(run, machine, threads, throttled), e.env, e.request, e.farmBuild(run), lease,
		announcedTree{farmTree: tree, sent: beside.start})
	if result.fallback != "" {
		return runEnd{fallback: result.fallback, localOnly: result.localOnly}
	}
	if result.refusal != "" {
		return after.carryFarmSkips(e.report(run, result, wait))
	}
	markFarmLacks(&result, runLabel(run), lease.Answer().Tree)
	result.farmSkips = result.toolSkips

	if result.noVerdict == "" {
		result.record.MemoryPressure = stoppedOnSlicePressure(result)
	}
	if result.record.ExitCode == 0 && listsFarmSkips(run, e.request.args) {
		result.record.FarmSkips = farmSkipsOf(result.farmSkips)
		result.record.HeldTests = run.skip
	}
	skipsStand := upkeepOnFarm(e.request)
	movable := false
	if !skipsStand && result.record.ExitCode == 0 && !result.record.TimedOut {
		_, movable = skippedTestsRun(run, e.request.root, result.toolSkips)
	}
	cause, crash, pressured := farmRerunCause(result, skipsStand || movable)
	if after != nil {
		markRerun(&result, after.line, after.crash, after.pressured)
		result.lackedAgain = lackedByBoth(after.farmLacks, result.record.FarmLacks)
		if after.toolchainCrash && result.record.ToolchainCrash && after.machine != machine {
			judgeRepeatedCrash(&result, e.request.stderr, run, after.machine, machine)
		}
		switch {
		case e.ctx.Err() == nil && !e.noLocalCandidate(run) && result.editedLine == "" && (result.noVerdict != "" || faultedOnFarm(result)):
			cause += fmt.Sprintf(" in its rerun too, after a wait of %s for a peer", e.peerWait().Round(time.Second))
		case result.noVerdict != "" || e.ctx.Err() != nil:
			release()
			return after.carryFarmSkips(e.report(run, result, wait))
		case cause != "" && result.record.ExitCode == 0 && !e.noLocalCandidate(run):
			// The cause of a passing rerun is skips that no narrowed run can select, so the whole run goes here.
		default:
			cause = ""
		}
	}
	if cause == "" {
		result = e.failOnSkips(run, result, after != nil && !skipsStand && !movable)
		judged := result.judgesCode()
		if !judged {
			beside.cancel()
		}
		// A budget re-run on this machine is timed, so it starts once the local run beside the attempt has ended.
		releaseForLocal := func() {
			release()
			beside.wait()
		}
		checked := e.checkBudget(run, result, e.rerunOnFarm(followUpLease{farmLease: lease, sentBase: result.sentBase}, tree, machine, threads, throttled, releaseForLocal))
		release()
		// A budget re-run that judged no code leaves the attempt's judgement, unless it kept an edited file.
		if !skipsStand && judged && checked.editedLine == "" && e.ctx.Err() == nil {
			checked = e.settleFarmSkips(run, checked, beside)
		}
		beside.stop()
		return e.report(run, checked, wait)
	}
	if e.ctx.Err() != nil {
		return e.report(run, result, wait)
	}

	result.record.RunnerCrash = crash
	result.record.WaitStart, result.record.SlotsHeld = wait.start, wait.held
	result.record.ReusedFrom = run.reusedFrom
	e.writeRecord(result.record, result.log, tierName(run.number))
	release()
	beside.stop()
	// A pinned call keeps off this machine for a farm that failed the run, not for a test the farm cannot run.
	failedRun, _, _ := farmRerunCause(result, true)
	skips := result.farmSkips
	if after != nil && len(after.farmSkips) > len(skips) {
		skips = after.farmSkips
	}
	rerun := farmRerun{
		crash: crash, pressured: pressured, farmSkips: skips, machine: machine, toolchainCrash: result.record.ToolchainCrash,
		farmLacks: result.record.FarmLacks,
	}
	if len(e.keepOffsOf(run)) > 0 || failedRun != "" && (e.farmPinned() || e.finalizePrefersFarm() && after == nil) {
		rerun.line = fmt.Sprintf("gate test: %s %s; running it once more on a connected peer, and on the farm machine %s again only when no other is up",
			runLabel(run), cause, machine)
		return e.rerunOnPeer(run, wait, rerun)
	}
	// The farm attempt's record above keeps the farm; the rerun takes local slots, so its record says this machine.
	e.notePlacement(run, gateslot.PlacementRecord{Machine: gateslot.MachineLocal.String(), Cause: cause, Choice: e.placement.Choice, ThrottledUntil: e.placement.ThrottledUntil})
	rerun.line = fmt.Sprintf("gate test: %s %s; running it once more on this machine", runLabel(run), cause)
	return e.rerunAfterFarm(run, wait, rerun, nil)
}

// farmRerun is the rerun of a farm attempt that ended without a standing result, on a connected peer or on this machine.
type farmRerun struct {
	// line announces the rerun and opens its log.
	line string
	// crash names the runner crash of the attempt it repeats, empty when that attempt did not crash.
	crash string
	// pressured says the attempt it repeats was a slice-pressure stop.
	pressured bool
	// farmSkips are the tests the attempt it repeats skipped for what the farm lacks.
	farmSkips []toolSkip
	// machine is the farm machine of the attempt it repeats.
	machine string
	// toolchainCrash says a Go toolchain program crashed in that attempt.
	toolchainCrash bool
	// farmLacks are the dependencies that attempt failed for since the farm lacked them.
	farmLacks []string
}

// runOnFarm returns run as an attempt on the farm machine named machine runs it.
// threads is that machine's thread count, and throttled says it is throttled.
func (e *execution) runOnFarm(run tierRun, machine string, threads int, throttled bool) tierRun {
	run = farmTierRun(run, e.cfg.Farm, machine, threads, throttled)
	run.language = e.cfg.LanguageOf(run.tier)
	run.farm = run.language.Farm
	run.farmSettings = farmRunSettings(e.cfg)
	return run
}

// carryFarmSkips returns end, a rerun's end that judged no test, with the farm skips of the attempt r repeats.
// Those tests ran on no machine.
// It returns end as it is for a nil r, and when end counts at least as many skips itself.
func (r *farmRerun) carryFarmSkips(end runEnd) runEnd {
	if r != nil && len(r.farmSkips) > end.farmSkips.skipped {
		end.farmSkips = unrunFarmSkips(len(r.farmSkips))
	}
	return end
}

// rerunOnPeer runs run once more on a connected peer, as the rerun of a farm attempt with no standing result.
// It serves a run that never takes local slots in place of a farm attempt.
// It also serves a run of a finalize call that prefers the farm.
// The peer is placed as for a first attempt, bar that the machine of the attempt it repeats comes last.
// A rerun that ran nothing on a peer goes to another.
// A run that no peer can take is rerun here when this machine is a candidate, and otherwise halts with the way forward.
func (e *execution) rerunOnPeer(run tierRun, wait slotWait, rerun farmRerun) runEnd {
	e.faultedMachine = rerun.machine
	defer func() { e.faultedMachine = "" }()
	failed, handedOver := map[string]string{}, map[string]bool{}
	spent := e.peerWait()
	printLine(e.request.stderr, rerun.line)
	for {
		placing := slotWait{start: e.slotNow()}
		placed := e.placeTier(run, failed, spent)
		if placed.farm == nil && placed.code == 0 && !e.noLocalCandidate(run) {
			var held *heldSlots
			if placed.local != nil {
				held = &heldSlots{lease: placed.local, wait: slotWait{start: placing.start, held: e.slotNow()}}
			}
			return e.rerunHere(run, wait, rerun, placed.cause, placed.choice, held)
		}
		if placed.farm == nil && placed.code == 0 {
			placed = placement{farmFault: true, code: output.Err(e.out, fmt.Sprintf("gate test: %s's rerun got no peer: %s; way forward: re-run the same command",
				runLabel(run), placed.cause))}
		}
		if placed.farm == nil {
			return runEnd{code: placed.code, halt: true, unjudged: faultOfFarm(placed.farmFault), farmSkips: unrunFarmSkips(len(rerun.farmSkips))}
		}
		e.notePlacement(run, gateslot.PlacementRecord{Machine: gateslot.MachineFarm.String(), Cause: rerun.line, Choice: placed.choice})
		throttle := e.farmThrottle(placed.farmPeer)
		granted := time.Now()
		end := e.runFarm(run, placed.farm, slotWait{start: e.slotNow()}, placed.farmMachine, placed.farmThreads, throttle.on(), &rerun)
		if end.fallback == "" {
			return end
		}
		if end.localOnly && e.ctx.Err() == nil && !e.noLocalCandidate(run) {
			return e.rerunHere(run, wait, rerun, end.fallback, placed.choice, nil)
		}
		if end.localOnly || e.ctx.Err() != nil || !e.handOver(run, placed.farmPeer, end.fallback, granted, failed, handedOver) {
			return runEnd{code: output.Err(e.out, fmt.Sprintf("gate test: %s's rerun on the peer %s ran nothing: %s; way forward: re-run the same command",
				runLabel(run), placed.farmPeer, end.fallback)), halt: true, unjudged: faultOfFarm(e.ctx.Err() == nil), farmSkips: unrunFarmSkips(len(rerun.farmSkips))}
		}
	}
}

// markRerun marks result, a rerun's result, as a rerun of the tier after an attempt with no standing result.
// line opens the result's log, and crash names the runner crash of that attempt.
// pressured says that attempt was a slice-pressure stop.
func markRerun(result *tierResult, line, crash string, pressured bool) {
	result.record.Rerun = true
	result.shortage = failedOnShortage(*result)
	if result.shortage == "" && crash != "" {
		result.crash = runnerCrash(*result)
		result.record.RunnerCrash = result.crash
	}
	result.pressureStop = pressured && stoppedOnSlicePressure(*result)
	result.record.MemoryPressure = stoppedOnSlicePressure(*result)
	result.log = append([]byte(line+"\n"), result.log...)
}

// rerunOnFarm returns the budget rerunner of a farm attempt.
// The rerunner runs the narrowed run on the farm under lease, the attempt's own lease, with the worktree that tree sends.
// lease answers as the attempt left the farm.
// machine, threads and throttled size the re-run as they sized the attempt.
// A re-run the farm could not start, such as one whose lease a draining listener withdrew, runs on this machine instead.
// So does one that ends with no verdict on the farm.
// It does not when the call was cancelled, or when the re-run kept an edited file, which another run could overwrite.
// It runs there once release has given the lease up.
// So a farm time over its budget never stands unmeasured for want of a farm.
// A row this machine keeps off never runs there: its re-run returns the cause that opens with farmUnconfirmedCause.
// So does the re-run of a call pinned to the farm.
// A re-run that could run on neither machine returns a cause that opens with farmUnconfirmedCause and says why.
func (e *execution) rerunOnFarm(lease farmLease, tree farmTree, machine string, threads int, throttled bool, release func()) budgetRerunner {
	return func(run tierRun) (tierResult, string) {
		again := runFarmAttempt(e.ctx, e.out, e.runOnFarm(run, machine, threads, throttled), e.env, e.request, e.farmBuild(run), lease, tree)
		why := again.fallback
		if why == "" && e.ctx.Err() == nil {
			why = strings.TrimPrefix(again.noVerdict, "gate test: ")
		}
		if why == "" || again.editedLine != "" {
			return again, ""
		}
		release()
		if bar := e.localRerunBar(run); bar != "" {
			return tierResult{}, farmUnconfirmedCause + why + ", and " + bar
		}
		line := fmt.Sprintf("gate test: %s's budget re-run could not run on the farm: %s; running it on this machine", runLabel(run), why)
		printLine(e.request.stderr, line)
		local, cause := e.rerunOnLocalSlots(run)
		if cause != "" {
			return local, farmUnconfirmedCause + why + ", and " + cause
		}
		local.log = append([]byte(line+"\n"), local.log...)
		return local, ""
	}
}

// farmUnconfirmedCause opens the cause of a budget re-run that neither the farm nor this machine could run.
const farmUnconfirmedCause = "it could not run on the farm: "

// rerunOnLocalSlots runs run, a narrowed run, on local slots of its own, and returns its result or why it could not run.
// A run that opts into its tier's build first runs that build in those slots, unless the call already ran it.
// A build that failed earlier in the call keeps the run from starting.
func (e *execution) rerunOnLocalSlots(run tierRun) (tierResult, string) {
	var refusal bytes.Buffer
	lease, _ := acquireSlot(e.ctx, &refusal, e.pool, e.location, e.request, tierName(run.number), run.tier.Slots, e.priority)
	if lease == nil {
		if e.ctx.Err() != nil {
			return tierResult{}, "it took no slots on this machine"
		}
		reason := strings.TrimSpace(refusal.String())
		var envelope struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(reason), &envelope) == nil && envelope.Error != "" {
			reason = envelope.Error
		}
		return tierResult{}, "it took no slots on this machine: " + reason
	}
	defer e.releaseSlots(lease)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	env := lease.InheritEnv(e.envOf(run))
	outcome, done := e.buildOutcome(run)
	if buildsFirst(run) && done && outcome.failureLog != "" {
		return tierResult{buildFailed: true}, "the build on this machine failed"
	}
	if buildsFirst(run) && !done {
		if built, ok := e.runBuild(run, env); !ok {
			if built.refusal != "" {
				return tierResult{}, "the build on this machine could not run: " + built.refusal
			}
			return built, "the build on this machine failed"
		}
	}
	result, cause := e.rerunInSlots(env)(run)
	if result.refusal != "" {
		return tierResult{}, "the run on this machine could not start: " + result.refusal
	}
	if run.measuresLoad && budgetRerunVoid(e, result) == "" {
		// Another run of the call may start here once the slots are released, and its load is not other work's.
		busy := e.hostBusyShare()
		result.busyInOwnSlots = &busy
	}
	return result, cause
}

// farmBuild returns the build a farm run of run runs before its commands, and the zero farmBuildStep when it runs none.
// Its key is the call's and the build's own,
// so the farm runs each distinct build once per call and the call's later farm runs with it start from that build.
func (e *execution) farmBuild(run tierRun) farmBuildStep {
	if !buildsFirst(run) {
		return farmBuildStep{}
	}
	step := e.cfg.BuildOf(run.tier)
	return farmBuildStep{step: step, key: e.farmBuildKey(step)}
}

// farmRerunCause returns why a farm attempt that ended as result is run once more on this machine.
// The cause is empty when the result stands.
// A result that kept an edited file stands, with a verdict or without, since another run could overwrite it.
// toolSkipsStand keeps a passing result whose tests skipped for a program or host capability the farm lacks:
// the tier does not run again whole on this machine.
// crash names the runner crash of the attempt, and pressured says the attempt was a slice-pressure stop.
func farmRerunCause(result tierResult, toolSkipsStand bool) (cause, crash string, pressured bool) {
	if result.editedLine != "" {
		return "", "", false
	}
	if result.noVerdict != "" {
		return "had no verdict on the farm", "", false
	}
	if marker := failedOnShortage(result); marker != "" {
		return fmt.Sprintf("failed on a resource shortage (%q in its output) on the farm, an environment error a rerun clears", marker), "", false
	}
	if crash = runnerCrash(result); crash != "" {
		return fmt.Sprintf("crashed its test runner on the farm (exit %d, %s) with no failing test, which judges no code", result.record.ExitCode, crash), crash, false
	}
	if stoppedOnSlicePressure(result) {
		return "had a test binary killed on the farm by the memory guard for a memory limit other load filled, which judges no code", "", true
	}
	if lacks := farmLacks(result); len(lacks) > 0 {
		return "failed on the farm, which lacks dependencies of the run (" + describeFarmLacks(lacks) + ") and so judged no code", "", false
	}
	if !toolSkipsStand && len(result.toolSkips) > 0 && result.record.ExitCode == 0 && !result.record.TimedOut {
		return "skipped " + describeToolSkips(result.toolSkips) + " on the farm", "", false
	}
	return "", "", false
}

// farmPrograms returns the toolchain programs a farm run of tier under cfg had on PATH.
// They are its own language's and those of the language of each of extras, as their farm blocks list them.
// extras are the toolchains of other languages that the run's result names it got;
// a further language of the hub whose toolchain the run did not get adds no program.
func farmPrograms(cfg gateslot.Config, tier gateslot.Tier, extras []farmwire.Toolchain) []string {
	languages := []farmwire.Language{farmLanguage(cfg, tier)}
	for _, extra := range extras {
		languages = append(languages, extra.Language)
	}
	var programs []string
	for _, language := range languages {
		if farm, ok := cfg.Languages.FarmOf(string(language)); ok {
			programs = append(programs, farm.Programs...)
		}
	}
	return programs
}

// rerunAfterFarm runs run once on local slots, as the rerun of a farm attempt.
// The slots are those of held, or its own when held is nil.
// A run that opts into its tier's build first runs that build in those slots, unless the call already ran it.
// The tests the farm attempt skipped for what the farm lacks run here with the rest.
func (e *execution) rerunAfterFarm(run tierRun, wait slotWait, rerun farmRerun, held *heldSlots) runEnd {
	if held == nil {
		rerunWait := slotWait{start: e.slotNow()}
		lease, code := acquireSlot(e.ctx, e.out, e.pool, e.location, e.request, tierName(run.number), run.tier.Slots, e.priority)
		if lease == nil {
			return runEnd{code: code, halt: true, farmSkips: unrunFarmSkips(len(rerun.farmSkips))}
		}
		rerunWait.held = e.slotNow()
		held = &heldSlots{lease: lease, wait: rerunWait}
	}
	defer e.releaseSlots(held.lease)

	printLine(e.request.stderr, rerun.line)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	env := held.lease.InheritEnv(e.envOf(run))
	if _, done := e.buildOutcome(run); buildsFirst(run) && !done {
		if result, ok := e.runBuild(run, env); !ok {
			if result.buildFailed {
				built, _ := e.buildOutcome(run)
				printLine(e.request.stderr, fmt.Sprintf("gate test: the local rerun of %s did not run, since the %s failed; see %s", tierName(run.number), built.name, built.failureLog))
			}
			// A build that failed or was refused ran no test.
			end := e.report(run, result, wait)
			end.farmSkips = unrunFarmSkips(len(rerun.farmSkips))
			return end
		}
	}
	// The listing is taken with the slots held, so files local work wrote during the farm attempt are not the rerun's.
	before, listed, warning := e.untrackedFiles(run)
	attempted := run
	// A test the farm skipped may skip here too, which only a run that reads its skip reasons can tell.
	if kind := counterKindOf(run.tier); len(rerun.farmSkips) > 0 && kind.farmTRX != nil {
		if tier, reads := kind.farmTRX(run, e.request.root); reads {
			attempted.tier, attempted.trxForSkips = tier, true
		}
	}
	retried := withUncheckedWarning(e.attempter().attempt(e.ctx, e.out, attempted, env, e.request, before, listed), warning)
	retried.rerunWait = held.wait
	retried.farmSkips, retried.farmSkipsRanHere = rerun.farmSkips, true
	markRerun(&retried, rerun.line, rerun.crash, rerun.pressured)
	end := e.report(run, e.checkBudget(run, retried, e.rerunInSlots(env)), wait)
	if retried.refusal != "" {
		end.farmSkips = unrunFarmSkips(len(rerun.farmSkips))
	}
	return end
}

// attempter returns the executor that runs the call's local attempts.
func (e *execution) attempter() executor {
	if e.executor != nil {
		return e.executor
	}
	return localExecutor{}
}

// untrackedFiles returns the listing a local attempt of run is checked against.
// A run with no invocation runs no command, so it takes no listing and reports false.
// The third value is the warning of a failed listing, empty otherwise.
func (e *execution) untrackedFiles(run tierRun) (map[string]bool, bool, string) {
	if len(run.invocations) == 0 {
		return nil, false, ""
	}
	list := gaterun.UntrackedFiles
	if e.listUntracked != nil {
		list = e.listUntracked
	}
	return listUntrackedOrWarn(list, e.request, tierName(run.number))
}
