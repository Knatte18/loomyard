// farmroute.go decides whether a tier run goes to the farm and takes it there:
// the listener's start, the farm lease, the fallback to this machine and the one local rerun.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// hostFlag is the `lym gate test` flag, without its dashes, that replaces beam.gate_host for one call.
const hostFlag = "host"

// farmLeaser asks for slots on the farm.
type farmLeaser interface {
	// Farm returns the farm a request would wait for, or why no farm can take one now.
	Farm() (farmView, error)
	// Request waits for the slots request names.
	Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error)
}

// farmView is the connected farm as a caller sees it: its machine name, its last queue report and its thread count.
type farmView struct {
	machine string
	queue   farmwire.QueueReport
	// threads is the farm machine's hardware thread count, 0 when the farm names none.
	threads int
	// since is when the farm's held connection was made.
	since time.Time
}

// errFarmExpected says no farm is connected but one is expected to dial the listener soon.
var errFarmExpected = errors.New("a farm is expected to dial the listener soon")

// errListenerPending says the hub's farm listener is draining or not running.
// A farm of the hub dials again once the drain has ended and a new listener has started.
var errListenerPending = errors.New("the farm listener is to be replaced by a new one")

// listenerLeaser is the farmLeaser of the farm listener of the hub of location.
type listenerLeaser struct {
	location *lymcwd.Location
	// peer is the name of the live peer whose farm the leaser asks.
	peer string
	// chosen says peer is the hub's chosen peer, whose server a gate call starts over SSH.
	chosen bool
	// asksForFarm says the call expects the farm, so it also waits for the dial awaitedDial names.
	asksForFarm bool
	// now is the clock the wait cases read.
	now func() time.Time
}

// Farm implements farmLeaser from the listener's state record.
// A farm that has sent no queue report yet reads as its slot count with nothing held.
// A farm of another peer than the one the leaser asks is an error naming both.
// A farm may take no run of the hub for another build or a cause of its own, such as an update it takes.
// It is then a *farmRefusal naming that cause and dated from when the cause was set.
// A record that dates no cause dates it from the connection.
// A farm whose last queue report names a refusal is a *farmRefusal naming that refusal and when it was first reported.
// A call with this machine as a candidate then places its run here at once, unless its host is farm-first.
// With no farm connected, an error wrapping errFarmExpected says a farm is expected to dial the listener soon:
// the farm lost less than farmlisten.RedialGrace ago, or, for a call that expects the farm, the one awaitedDial names.
// A listener that is draining gives an error wrapping errListenerPending.
// So does one that is not running with no bind failure recorded.
func (l listenerLeaser) Farm() (farmView, error) {
	paths := farmPaths(l.location)
	record, live, err := readListener(paths)
	record = record.For(l.peer)
	now := l.now()
	switch {
	case err != nil:
		return farmView{}, fmt.Errorf("read the farm listener's state: %w", err)
	case !live && record.BindCause != "":
		return farmView{}, errors.New(record.BindCause)
	case !live:
		return farmView{}, fmt.Errorf("no farm listener is running: %w", errListenerPending)
	case record.SocketCause != "":
		return farmView{}, errors.New(record.SocketCause)
	case record.Draining:
		return farmView{}, fmt.Errorf("the farm listener is draining: %s: %w", record.DrainCause, errListenerPending)
	case record.Redialing(now):
		return farmView{}, fmt.Errorf("the connection to the farm on %s was lost at %s: %w",
			record.Lost.Machine, record.Lost.At.Format(time.RFC3339), errFarmExpected)
	case len(record.Farms) == 0:
		if l.asksForFarm {
			if awaited := awaitedDial(paths, record, now, l.chosen); awaited != "" {
				return farmView{}, fmt.Errorf("%s: %w", awaited, errFarmExpected)
			}
		}
		return farmView{}, errors.New("no farm is connected to the farm listener")
	case record.Farms[0].Peer == "" && l.peer != "":
		return farmView{}, fmt.Errorf("the farm connected on %s names no peer, as one of an earlier build does; "+
			"way forward: it takes runs once it runs this hub's build, which happens when %s, and a start hands it its name, which `lym gate farm start` does",
			record.Farms[0].Machine, farmlisten.LymWaysForward)
	case record.Farms[0].Peer != l.peer:
		machine := record.Farms[0].Machine
		return farmView{}, fmt.Errorf("the farm connected on %s was started as peer %q, and the run asks the peer %s; "+
			"way forward: a later call reaches %s once the listener has drained; when it stays, stop the farm server on %s as the farm user",
			machine, record.Farms[0].Peer, l.peer, l.peer, machine)
	case record.Farms[0].ReleaseDown == "" && (record.Farms[0].BuildDown != "" || record.Farms[0].Down != ""):
		since := cmp.Or(record.Farms[0].DownSince, record.Farms[0].Since)
		return farmView{}, &farmRefusal{since: since, cause: record.DownReason(live), updating: record.Farms[0].Updating,
			awaitsRelease: record.Farms[0].AwaitsOwnRelease && record.Farms[0].Down == ""}
	case record.Queue != nil && record.Queue.Refusal != "":
		return farmView{}, &farmRefusal{since: record.RefusedSince, cause: record.DownReason(live)}
	}
	farm := record.Farms[0]
	// The Hello's slot count is the farm's pool, which stands for both counts until the farm's first queue report.
	view := farmView{machine: farm.Machine, queue: farmwire.QueueReport{Slots: farm.Slots, Pool: farm.Slots}, threads: farm.Threads, since: farm.Since}
	if record.Queue != nil {
		view.queue = *record.Queue
	}
	return view, nil
}

// awaitedDial returns why a farm is expected to dial the listener of paths soon, or "" when none is.
// record is that listener's state.
// A listener that has held no farm since it started less than farmlisten.FirstDialGrace before now awaits its first dial:
// a farm server whose earlier listener ended, as a replaced lym binary ends it, dials the new one.
// A start of the farm's server over SSH less than the start retry span before now awaits the server it started.
// That counts only when chosen says the peer is the one whose server a call starts.
// That server dials once its start probe passes, and a start that failed leaves the wait to run out.
func awaitedDial(paths farmlisten.Paths, record farmlisten.State, now time.Time, chosen bool) string {
	if record.AwaitsFirstDial(now) {
		return fmt.Sprintf("the farm listener started at %s, and no farm has dialled it yet", record.Started.Format(time.RFC3339))
	}
	if started := lastFarmStart(paths); chosen && now.Sub(started) < farmcore.StartRetry {
		return fmt.Sprintf("a start of the farm's server over SSH began at %s, and no farm has dialled since", started.Format(time.RFC3339))
	}
	return ""
}

// Request implements farmLeaser over the listener's unix socket.
func (l listenerLeaser) Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error) {
	request.Peer = l.peer
	lease, err := farmlisten.RequestFarmLease(ctx, farmPaths(l.location).Socket, request)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// readListener returns the state record in paths and whether the listener that wrote it is running and bound.
// With no record it returns the zero State and false.
func readListener(paths farmlisten.Paths) (farmlisten.State, bool, error) {
	record, found, err := farmlisten.ReadState(paths)
	if err != nil || !found {
		return farmlisten.State{}, false, err
	}
	live, err := liveListener(paths, record)
	return record, live, err
}

// farmLanguage returns the language of the hub's farm runs, which the config's language row names.
// It is empty for a row whose runs the farm does not take.
func farmLanguage(cfg gateslot.Config) farmwire.Language {
	return farmwire.Language(cfg.Language().Gate.FarmLanguage)
}

// farmBar returns why run may not go to the farm under cfg, as the cause a call prints and records, or "" when it may.
// It reads the call's and the tier's facts for the farm's placement rules and names the bar they find.
// With no bar there, a run still stays when the worktree resolves no toolchain of the hub's farm language.
// That cause names the way forward, such as the hub's build step that makes a .venv.
// That cause is printed on a call whose host is auto or farm, which printed reports.
// A run stays too when no farm run can be sent the dependencies its worktree names.
// A Python worktree's cannot be sent when its uv.lock cannot be read or is of another version than 1.
// Nor can they when its install takes a package from git, or one with no wheel that fits the farm.
// A hub whose call chose no peer stays here naming the peer's cause, which the call's choice holds.
func farmBar(cfg gateslot.Config, run tierRun, e *execution) (cause string, printed bool) {
	tier := tierName(run.number)
	var counted langtable.Counter
	if kind, declared := run.tier.CounterKind(); declared {
		counted = kind.Declaration()
	}
	bar := farmcore.RunBar(farmcore.RunFacts{
		FarmEnabled:                 cfg.Farm.Enabled,
		ListenSet:                   cfg.Farm.Listen != "",
		FarmLanguage:                farmLanguage(cfg) != "",
		HostLocal:                   e.placeOn == beamsetting.GateHostLocal,
		Overlay:                     slices.ContainsFunc(e.request.args, func(arg string) bool { return testFlagName(arg) == "overlay" }),
		Checkout:                    e.request.checkoutRoot != "",
		Plain:                       e.plain,
		InHub:                       e.pool != nil,
		Inherited:                   e.inherited,
		Copies:                      e.request.copies != 0,
		ResultsFile:                 run.tier.ResultsFormat() != langtable.ResultsNone,
		CountsPerInvocation:         counted.CountsPerInvocation,
		ResultsFileStaysLocal:       counted.ResultsFileStaysLocal,
		OneInvocationPerResultsFile: counted.OneInvocationPerResultsFile,
		Invocations:                 len(run.invocations),
		BuildOnly:                   run.buildOnly,
		MemoryCap:                   run.tier.MemoryMB != 0,
		KeptOffFarm:                 run.tier.NoFarm,
		FarmAsked:                   e.request.host == beamsetting.GateHostFarm || upkeepOnFarm(e.request),
		Peer:                        e.peer.Bar,
	})
	switch bar {
	case farmcore.BarNone:
		// A cancelled call kills the toolchain's programs, so its failed read says nothing of the toolchain.
		if _, err := e.worktreeToolchain(); err != nil && e.ctx.Err() == nil {
			build := buildCommandLine(cfg.Build, e.location.AnchorRel, ".")
			return farmcaller.UnreadToolchainCause(gateslot.FarmFacts(cfg.Languages), farmLanguage(cfg), "the worktree "+e.request.root, build, err), true
		}
		return e.dependencyCause(), false
	case farmcore.BarFarmOff:
		return keyName(gateslot.FarmEnabledKey) + " is false", false
	case farmcore.BarNoPeer:
		return peerCause(e.peer, cfg), false
	case farmcore.BarNoListen:
		return keyName(gateslot.FarmListenKey) + " is empty", false
	case farmcore.BarNoFarmLanguage:
		return fmt.Sprintf("the %s scoper names no farm language, so its tier runs stay on this machine", cfg.Scoper), false
	case farmcore.BarHostLocal:
		return "the call's host is local", false
	case farmcore.BarOverlay:
		return "the call holds an -overlay flag, whose files are on this machine alone", false
	case farmcore.BarCheckout:
		return "the call runs on a temp checkout, which only this machine holds", false
	case farmcore.BarPlainWorktree:
		return "the call runs in a plain git worktree of the hub's repository, whose tier runs stay on this machine", false
	case farmcore.BarOutsideHub:
		return "the call runs outside a hub", false
	case farmcore.BarInheritedSlot:
		return "the call runs inside the slot an enclosing gate run holds", false
	case farmcore.BarCopies:
		return "the call runs --copies", false
	case farmcore.BarResultsFile:
		return tierKeyName(tier, tierResultsLeaf) + " asks for a results file, which no farm run can write or send back", false
	case farmcore.BarCountedInvocations:
		return fmt.Sprintf("the run has %d invocations, and the farm counts the output of every invocation together", len(run.invocations)), false
	case farmcore.BarResultsInvocations:
		return fmt.Sprintf("the run has %d invocations, and one results file would hold the runs of every invocation", len(run.invocations)), false
	case farmcore.BarBuildOnly:
		return "the run builds only, since its scope selected no test class, and the build alone runs on this machine", false
	case farmcore.BarMemoryCap:
		return tierKeyName(tier, tierMemoryMBLeaf) + " is set, and a tier with a memory cap runs on this machine alone", false
	case farmcore.BarKeptOffFarm:
		return fmt.Sprintf("%s is false, which only the call's own --%s %s, or the %q gate key with no --%s, overrides",
			tierKeyName(tier, tierFarmLeaf), hostFlag, beamsetting.GateHostFarm, gateslot.UpkeepGateKey, hostFlag), false
	}
	panic(fmt.Sprintf("gate test: farm bar %d has no cause", bar))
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
// A barred run prints it only when the call asks for the farm or farmBar says to print it.
// A run of a row this machine keeps off never takes local slots once it may leave the machine.
// A farm attempt of it that ran nothing is placed again on another peer.
// A lease a draining listener withdrew is one such.
// That holds unless the run cannot be sent to any farm.
// The run halts, with the way forward, once no peer is left.
// A farm-first run whose farm attempt ran nothing is placed once more while its peer is expected to take runs again.
// So through a listener's restart it waits for that peer.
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
	// The run's waits for peers add up here over every placement, so the farm-first bound covers them all.
	var spent time.Duration
	failed := map[string]string{}
	handedOver := false
	for {
		placed := e.placeTier(run, failed, &spent)
		record := gateslot.PlacementRecord{Machine: local, Cause: placed.cause, Choice: placed.choice}
		switch {
		case placed.code != 0:
			return runEnd{code: placed.code, halt: true}, true, nil
		case placed.farm != nil:
			// The granting peer's throttle as it stands at the grant decides the run, since one may start or end during the wait.
			throttle := e.farmThrottle(placed.farmPeer)
			if throttle.on() {
				until := throttle.until
				record.ThrottledUntil = &until
			}
			record.Machine = gateslot.MachineFarm.String()
			e.notePlacement(run, record)
			end = e.runFarm(run, placed.farm, wait, placed.farmMachine, placed.farmThreads, throttle.on(), nil)
			e.startReported = end.fallback != ""
			if end.fallback == "" {
				return end, true, nil
			}
			if !end.localOnly && e.ctx.Err() == nil {
				switch {
				case len(e.keptOff) > 0:
					failed[placed.farmPeer] = end.fallback
					printLine(e.request.stderr, fmt.Sprintf("gate test: %s ran nothing on the peer %s: %s; it tries the next connected peer",
						runLabel(run), placed.farmPeer, end.fallback))
					continue
				case e.farmFirst() && !handedOver && pendingFarm(farmNamed(e.peerFarms(), placed.farmPeer)):
					handedOver = true
					printLine(e.request.stderr, fmt.Sprintf("gate test: %s ran nothing on the peer %s: %s; it waits for that peer to take runs again",
						runLabel(run), placed.farmPeer, end.fallback))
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

// notePlacement keeps placement for the records of run's attempts and logs it to the trace.
func (e *execution) notePlacement(run tierRun, placement gateslot.PlacementRecord) {
	e.placement = &placement
	fields := []any{"tier", runLabel(run), "machine", placement.Machine, "cause", placement.Cause}
	if choice := placement.Choice; choice != nil {
		fields = append(fields, "pick", choice.Machine, "pinned", choice.Pinned, "farm_first", choice.FarmFirst,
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

// asksForFarm reports whether the call's --host, its beam.gate_host or its upkeep gate key names the farm.
// The last two count only on a call with no --host in the hub's own worktree with the farm on.
// Such a call prints why a tier run stays on this machine, since its caller expects the farm.
func (e *execution) asksForFarm() bool {
	return e.request.host == beamsetting.GateHostFarm || e.placeOn == beamsetting.GateHostFarm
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
// throttled says the farm machine was throttled as the lease was granted.
// The farm runs the tier with the farm's parallel, or the throttle's, and a rerun here with this machine's.
// A runEnd with fallback set says nothing ran, and the lease is already released.
// Its localOnly is set when the run cannot be sent to any farm, which no other peer would take either.
// An attempt with no verdict keeps its own record and is rerun once on this machine.
// So is one that ends in a shortage, a runner crash or a slice-pressure stop.
// For a row this machine keeps off the rerun goes to a connected peer instead, placed as the first attempt was.
// after is that earlier attempt's rerun, nil for a first attempt; the rerun's own end stands, whatever it was.
// A passing one in which tests skipped for a program or host capability the farm lacks stands for its other tests.
// The skipped tests alone then run on this machine once the lease is released.
// When the tier's counter kind cannot select them, the whole tier is rerun on this machine.
// A rerun on a peer fails instead of passing with such skips, since no run on this machine follows it.
// On an upkeep call with no --host such a pass stands with its skips named.
// A test that skipped for a program the farm run had on PATH, as its result names its toolchains, fails the pass instead.
// The budget re-run of an attempt whose verdict stands runs on the farm under the same lease, as a follow-up run,
// so it adds no slot holder on either machine.
// A budget re-run the farm cannot start runs on local slots of its own once the lease is released.
// So does one that ends with no verdict on the farm.
// A row this machine keeps off has no such re-run: its budget is left unconfirmed instead.
func (e *execution) runFarm(run tierRun, lease farmLease, wait slotWait, machine string, threads int, throttled bool, after *farmRerun) runEnd {
	release := sync.OnceFunc(func() {
		if err := lease.Release(); err != nil {
			logger.Warn("gate test: could not release the farm lease", "dir", e.request.root, "cause", err)
		}
	})
	defer release()

	wait.held = e.slotNow()
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	if e.request.observer.Started != nil {
		e.request.observer.Started(run.number)
	}
	language := farmLanguage(e.cfg)
	tree := worktreeTree{
		root: e.request.root, language: language, languages: e.cfg.Languages, goBinary: e.request.goBinary, env: e.env,
		toolchain: e.worktreeToolchain, listener: farmPaths(e.location), fetchRoot: farmFetchRoot(e.location), build: buildCommandLine(e.cfg.Build, e.location.AnchorRel, "."),
	}
	result := runFarmAttempt(e.ctx, e.out, farmTierRun(run, e.cfg.Farm, machine, threads, throttled), e.env, e.request, e.farmBuild(run), lease, tree)
	if result.fallback != "" {
		return runEnd{fallback: result.fallback, localOnly: result.localOnly}
	}
	if result.refusal != "" {
		return after.carryFarmSkips(e.report(run, result, wait))
	}
	result.farmSkips = result.toolSkips

	if result.noVerdict == "" {
		result.record.MemoryPressure = stoppedOnSlicePressure(result)
	}
	skipsStand := upkeepOnFarm(e.request)
	var skipped tierRun
	movable := false
	if !skipsStand && result.record.ExitCode == 0 && !result.record.TimedOut {
		skipped, movable = skippedTestsRun(run, e.request.root, result.toolSkips)
	}
	cause, signal, pressured := farmRerunCause(result, skipsStand || movable)
	if after != nil {
		// The one rerun is this attempt, so what it ends in stands.
		markRerun(&result, after.line, after.signal, after.pressured)
		if result.noVerdict != "" || e.ctx.Err() != nil {
			release()
			return after.carryFarmSkips(e.report(run, result, wait))
		}
		cause = ""
	}
	if cause == "" {
		var line string
		if result, line = failOnCarriedToolSkips(result, farmPrograms(e.cfg, result.farmExtraToolchains), runLabel(run)); line != "" {
			printLine(e.request.stderr, line)
		}
		if after != nil && !skipsStand && !movable {
			if result, line = failOnUnmovedToolSkips(result, runLabel(run)); line != "" {
				printLine(e.request.stderr, line)
			}
		}
		checked := e.checkBudget(run, result, e.rerunOnFarm(followUpLease{farmLease: lease, sentBase: result.sentBase}, tree, machine, threads, throttled, release))
		release()
		if movable && checked.record.ExitCode == 0 && e.ctx.Err() == nil {
			checked = e.runSkippedHere(run, skipped, checked)
		}
		return e.report(run, checked, wait)
	}
	if e.ctx.Err() != nil {
		return e.report(run, result, wait)
	}

	result.record.RunnerCrash = signal
	result.record.WaitStart, result.record.SlotsHeld = wait.start, wait.held
	result.record.ReusedFrom = run.reusedFrom
	e.writeRecord(result.record, result.log, tierName(run.number))
	release()
	if len(e.keptOff) > 0 {
		return e.rerunOnPeer(run, farmRerun{
			line:   fmt.Sprintf("gate test: %s %s; running it once more on a connected peer", tierName(run.number), cause),
			signal: signal, pressured: pressured, farmSkipped: len(result.farmSkips),
		})
	}
	// The farm attempt's record above keeps the farm; the rerun takes local slots, so its record says this machine.
	e.notePlacement(run, gateslot.PlacementRecord{Machine: gateslot.MachineLocal.String(), Cause: cause, Choice: e.placement.Choice, ThrottledUntil: e.placement.ThrottledUntil})
	return e.rerunAfterFarm(run, wait, fmt.Sprintf("gate test: %s %s; running it once more on this machine", tierName(run.number), cause), signal, pressured, result.farmSkips)
}

// farmRerun is the one rerun a farm attempt that ended without a standing result gets on a connected peer.
type farmRerun struct {
	// line announces the rerun and opens its log.
	line string
	// signal is the crash signal of the attempt it repeats, empty when that attempt did not crash.
	signal string
	// pressured says the attempt it repeats was a slice-pressure stop.
	pressured bool
	// farmSkipped counts the tests the attempt it repeats skipped for what the farm lacks.
	farmSkipped int
}

// carryFarmSkips returns end, a rerun's end that judged no test, with the farm skips of the attempt r repeats.
// Those tests ran on no machine.
// It returns end as it is for a nil r, and when end counts at least as many skips itself.
func (r *farmRerun) carryFarmSkips(end runEnd) runEnd {
	if r != nil && r.farmSkipped > end.farmSkips.skipped {
		end.farmSkips = unrunFarmSkips(r.farmSkipped)
	}
	return end
}

// rerunOnPeer runs run once more on a connected peer, as the one rerun of a farm attempt with no standing result.
// This machine keeps the run's row off, so the rerun never takes local slots.
// The peer is placed as for a first attempt, and a run that no peer can take halts with the way forward.
func (e *execution) rerunOnPeer(run tierRun, rerun farmRerun) runEnd {
	placed := e.placeTier(run, map[string]string{}, new(time.Duration))
	if placed.farm == nil {
		return runEnd{code: cmp.Or(placed.code, 1), halt: true, farmSkips: unrunFarmSkips(rerun.farmSkipped)}
	}
	printLine(e.request.stderr, rerun.line)
	e.notePlacement(run, gateslot.PlacementRecord{Machine: gateslot.MachineFarm.String(), Cause: rerun.line, Choice: placed.choice})
	throttle := e.farmThrottle(placed.farmPeer)
	end := e.runFarm(run, placed.farm, slotWait{start: e.slotNow()}, placed.farmMachine, placed.farmThreads, throttle.on(), &rerun)
	if end.fallback != "" {
		// The first attempt's record is written, so a rerun that ran nothing ends the tier rather than placing it anew.
		return runEnd{code: output.Err(e.out, fmt.Sprintf("gate test: %s's rerun on the peer %s ran nothing: %s; way forward: re-run the same command",
			runLabel(run), placed.farmPeer, end.fallback)), halt: true, farmSkips: unrunFarmSkips(rerun.farmSkipped)}
	}
	return end
}

// markRerun marks result, a rerun's result, as the tier's one rerun after an attempt with no standing result.
// line opens the result's log, and signal is the crash signal of that attempt.
// pressured says that attempt was a slice-pressure stop.
func markRerun(result *tierResult, line, signal string, pressured bool) {
	result.record.Rerun = true
	result.shortage = failedOnShortage(*result)
	if result.shortage == "" && signal != "" {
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
// So the re-run neither resends dependencies nor packs against a stale held list.
// machine, threads and throttled size the re-run as they sized the attempt.
// A re-run the farm could not start, such as one whose lease a draining listener withdrew, runs on this machine instead.
// So does one that ends with no verdict on the farm, unless the call was cancelled.
// It runs there once release has given the lease up.
// So a farm time over its budget never stands unmeasured for want of a farm.
// A row this machine keeps off never runs there: its re-run returns the cause that opens with farmUnconfirmedCause.
// A re-run that could run on neither machine returns a cause that opens with farmUnconfirmedCause and says why.
func (e *execution) rerunOnFarm(lease farmLease, tree farmTree, machine string, threads int, throttled bool, release func()) budgetRerunner {
	return func(run tierRun) (tierResult, string) {
		again := runFarmAttempt(e.ctx, e.out, farmTierRun(run, e.cfg.Farm, machine, threads, throttled), e.env, e.request, e.farmBuild(run), lease, tree)
		why := again.fallback
		if why == "" && e.ctx.Err() == nil {
			why = strings.TrimPrefix(again.noVerdict, "gate test: ")
		}
		if why == "" {
			return again, ""
		}
		release()
		if len(e.keptOff) > 0 {
			return tierResult{}, farmUnconfirmedCause + why + ", and this machine keeps the run's language row off itself"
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

// rerunOnLocalSlots runs run, a budget re-run, on local slots of its own, and returns its result or why it could not run.
// A run that opts into the hub's build first runs the call's build in those slots, unless the call already ran it.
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
	defer releaseSlot(lease, e.request.root)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	env := lease.InheritEnv(e.env)
	if buildsFirst(run) && !e.buildDone {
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
	return result, cause
}

// farmBuild returns the build a farm run of run runs before its commands, and the zero farmBuildStep when it runs none.
// Its key is the call's id, so the farm builds once per call and the call's later farm runs start from that build.
func (e *execution) farmBuild(run tierRun) farmBuildStep {
	if !buildsFirst(run) {
		return farmBuildStep{}
	}
	return farmBuildStep{step: e.cfg.Build, key: e.callID}
}

// farmRerunCause returns why a farm attempt that ended as result is run once more on this machine.
// The cause is empty when the result stands.
// toolSkipsStand keeps a passing result whose tests skipped for a program or host capability the farm lacks:
// the tier does not run again whole on this machine.
// signal is the crash signal of a runner crash, and pressured says the attempt was a slice-pressure stop.
func farmRerunCause(result tierResult, toolSkipsStand bool) (cause, signal string, pressured bool) {
	if result.noVerdict != "" {
		return "had no verdict on the farm", "", false
	}
	if marker := failedOnShortage(result); marker != "" {
		return fmt.Sprintf("failed on a resource shortage (%q in its output) on the farm, an environment error a rerun clears", marker), "", false
	}
	if signal = runnerCrash(result); signal != "" {
		return fmt.Sprintf("crashed its test runner on the farm (exit %d, %s) with no failing test, which judges no code", result.record.ExitCode, signal), signal, false
	}
	if stoppedOnSlicePressure(result) {
		return "had a test binary killed on the farm by the memory guard for a memory limit other load filled, which judges no code", "", true
	}
	if !toolSkipsStand && len(result.toolSkips) > 0 && result.record.ExitCode == 0 && !result.record.TimedOut {
		return "skipped " + describeToolSkips(result.toolSkips) + " on the farm", "", false
	}
	return "", "", false
}

// farmPrograms returns the toolchain programs a farm run of the hub under cfg had on PATH.
// They are its own language's and those of the language of each of extras, as their farm blocks list them.
// extras are the toolchains of other languages that the run's result names it got;
// a language `gate.farm.toolchains` names whose toolchain the run did not get adds no program.
func farmPrograms(cfg gateslot.Config, extras []farmwire.Toolchain) []string {
	languages := []farmwire.Language{farmLanguage(cfg)}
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

// failOnCarriedToolSkips fails result, a passing farm attempt, when a test of it skipped for a program of programs.
// programs are the toolchain programs the farm run had on PATH.
// A test that finds such a program missing shows a farm run that lost a toolchain it was given,
// and a pass would leave that test unrun with nothing to end it.
// The failing line names those skips, goes to the log, joins the causes and is returned.
// It is empty when result stands as it is.
// label names the run in the line.
func failOnCarriedToolSkips(result tierResult, programs []string, label string) (tierResult, string) {
	if result.record.ExitCode != 0 || result.record.TimedOut {
		return result, ""
	}
	var carried []toolSkip
	var named []string
	for _, skip := range result.toolSkips {
		program := skippedProgram(skip.reason)
		if !slices.Contains(programs, program) {
			continue
		}
		carried = append(carried, skip)
		if !slices.Contains(named, program) {
			named = append(named, program)
		}
	}
	if len(carried) == 0 {
		return result, ""
	}
	list := strings.Join(named, ", ")
	line := fmt.Sprintf("gate test: %s skipped %s on the farm, whose run had %s on PATH, so it fails; "+
		"way forward: find why the farm run lacks %s, such as a toolchain distribution the farm holds incomplete, "+
		"or re-run the same command with --%s %s%s", label, describeToolSkips(carried), list, list, hostFlag, beamsetting.GateHostLocal, timedHostCaveat)
	return failedWithLine(result, line), line
}

// failOnUnmovedToolSkips fails result, a passing farm attempt whose skipped tests no run on this machine follows.
// A pass would leave those tests unrun.
// The failing line names them, goes to the log, joins the causes and is returned.
// It is empty when result stands as it is.
// label names the run in the line.
func failOnUnmovedToolSkips(result tierResult, label string) (tierResult, string) {
	if result.record.ExitCode != 0 || result.record.TimedOut || len(result.toolSkips) == 0 {
		return result, ""
	}
	line := fmt.Sprintf("gate test: %s skipped %s on the farm in its one rerun, and those tests did not run, so it fails; "+
		"way forward: re-run the same command with --%s %s%s, or give the farm the program or capability the reason names",
		label, describeToolSkips(result.toolSkips), hostFlag, beamsetting.GateHostLocal, timedHostCaveat)
	return failedWithLine(result, line), line
}

// failedWithLine returns result failed with exit 1, with line added to its log and its causes.
func failedWithLine(result tierResult, line string) tierResult {
	result.log = append(result.log, line+"\n"...)
	result.causes = append(result.causes, line)
	result.record.ExitCode = 1
	result.record.Outcome = "failed"
	return result
}

// describeToolSkips returns how many of skips there are and why the first skipped.
// It reads like `1 test for a missing program or host capability (first p TestA: dotnet is not on PATH)`.
func describeToolSkips(skips []toolSkip) string {
	count := "1 test"
	if len(skips) > 1 {
		count = fmt.Sprintf("%d tests", len(skips))
	}
	first := skips[0]
	return fmt.Sprintf("%s for a missing program or host capability (first %s %s: %s)", count, first.pkg, first.test, first.reason)
}

// skippedTestsRun returns run narrowed to the tests of skips, which a passing farm attempt of run skipped.
// It narrows the run to the skips' packages, and selects their top-level tests among run's own {args}.
// The selection goes before any -args, whose following words go to the test binary.
// It reports false when there are no skips or the tier's counter kind cannot select tests.
// So it does when the tier's command takes no targets or no {args}.
func skippedTestsRun(run tierRun, root string, skips []toolSkip) (tierRun, bool) {
	selectTests := counterKindOf(run.tier).selectTests
	if len(skips) == 0 || selectTests == nil || !strings.Contains(run.tier.Command, "{args}") {
		return run, false
	}
	var packages, names []string
	for _, skip := range skips {
		name, _, _ := strings.Cut(skip.test, "/")
		if !slices.Contains(packages, skip.pkg) {
			packages = append(packages, skip.pkg)
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	narrowed, ok := narrowToPackages(run, root, packages)
	if !ok {
		return run, false
	}
	at := slices.IndexFunc(run.args, func(arg string) bool { return arg == "-args" || arg == "--args" })
	if at < 0 {
		at = len(run.args)
	}
	narrowed.args = slices.Insert(slices.Clone(run.args), at, selectTests(names)...)
	return narrowed, true
}

// runSkippedHere runs skipped, the tests a passing farm attempt of run skipped, in slots of its own on this machine.
// result is that attempt's, whose pass stands for its other tests, and the farm lease is already released.
// A line naming every moved test opens the run, and the run's log joins result's.
// A failure of the moved tests, or of the build they need, fails result.
// Tests that skip here too stay result's tool skips, as this machine's.
// result's record counts the moved tests in its own counts, and the tests and test binaries this run started apart too.
// When the moved tests cannot run here, result fails too, and keeps the farm's skips.
func (e *execution) runSkippedHere(run, skipped tierRun, result tierResult) tierResult {
	label := runLabel(run)
	var moved []string
	for _, skip := range result.toolSkips {
		moved = append(moved, skip.pkg+" "+skip.test)
	}
	line := fmt.Sprintf("gate test: %s skipped %s on the farm machine %s; running only those tests on this machine: %s",
		label, describeToolSkips(result.toolSkips), result.record.Host, strings.Join(moved, ", "))
	printLine(e.request.stderr, line)
	result.log = append(result.log, line+"\n"...)
	again, cause := e.rerunOnLocalSlots(skipped)
	if cause != "" {
		line := fmt.Sprintf("gate test: the tests %s skipped on the farm did not run on this machine: %s", label, cause)
		code := 1
		if again.buildFailed {
			line = fmt.Sprintf("gate test: the tests %s skipped on the farm did not run, since the build failed; see %s", label, e.buildFailure)
			code = e.buildExit
		}
		printLine(e.request.stderr, line)
		result.log = append(result.log, line+"\n"...)
		result.causes = append(result.causes, line)
		result.record.ExitCode, result.record.Outcome = code, "failed"
		result.failedHere = true
		return result
	}
	result.log = append(result.log, again.log...)
	result.record.SkippedRerun = &gateslot.SkippedRerun{Tests: again.startedTests, Binaries: again.startedBinaries}
	// A moved top-level test also reruns subtests the farm already counted.
	// So only the farm's skips move between the counts.
	ran := max(len(result.toolSkips)-again.record.Skipped, 0)
	result.toolSkips, result.toolSkipsHere, result.farmSkipsRanHere = again.toolSkips, true, true
	if again.record.ExitCode == 0 {
		result.record.Skipped -= ran
		result.record.Passed += ran
	} else {
		result.failures = append(result.failures, again.failures...)
		result.record.Failures = append(result.record.Failures, again.record.Failures...)
		result.record.Skipped -= min(again.record.Failed, ran)
		result.record.Failed += again.record.Failed
		result.causes = append(result.causes, fmt.Sprintf("gate test: the tests %s skipped on the farm failed on this machine with exit %d", label, again.record.ExitCode))
		result.causes = append(result.causes, again.causes...)
		result.record.ExitCode, result.record.Outcome = again.record.ExitCode, "failed"
		result.failedHere = true
		result.prebuiltLost = again.prebuiltLost
	}
	return result
}

// toolSkipHost returns the farm machine r's tool skips skipped on, empty when they skipped on this machine.
func (r tierResult) toolSkipHost() string {
	if r.toolSkipsHere {
		return ""
	}
	return r.record.Host
}

// farmSkipTally counts the tests r's farm attempt skipped for what the farm lacks.
// It also counts those of them that did not run on this machine either.
// Once a run on this machine followed that attempt, those that run's tool skips do not name count as run.
// A test skipped here when r's tool skips name it or a test it is a subtest of.
func (r tierResult) farmSkipTally() farmSkipTally {
	if !r.farmSkipsRanHere {
		return unrunFarmSkips(len(r.farmSkips))
	}
	tally := farmSkipTally{skipped: len(r.farmSkips)}
	for _, farmed := range r.farmSkips {
		if slices.ContainsFunc(r.toolSkips, func(here toolSkip) bool {
			return here.pkg == farmed.pkg && (farmed.test == here.test || strings.HasPrefix(farmed.test, here.test+"/"))
		}) {
			tally.unrun++
		}
	}
	return tally
}

// unrunFarmSkips returns the tally of count farm-skipped tests none of which ran on this machine.
func unrunFarmSkips(count int) farmSkipTally {
	return farmSkipTally{skipped: count, unrun: count}
}

// toolSkipLine returns the stderr line of the run labelled label, whose tests skips skipped for what their host lacks.
// host is the farm machine the run ran on, empty for this machine.
// exitCode is the run's exit code.
// The line says the pass is not carried when the run passed, and that those tests did not run when it failed.
// It gives the way to run those tests.
func toolSkipLine(label, host string, exitCode int, skips []toolSkip) string {
	where, way := "this machine", "give this machine the program or capability the reason names, then re-run the same command"
	if host != "" {
		where, way = "the farm machine "+host, fmt.Sprintf("re-run the same command with --%s %s%s", hostFlag, beamsetting.GateHostLocal, timedHostCaveat)
	}
	consequence := "so its pass is not carried"
	if exitCode != 0 {
		consequence = "so those tests did not run"
	}
	return fmt.Sprintf("gate test: %s skipped %s on %s, %s; way forward: %s", label, describeToolSkips(skips), where, consequence, way)
}

// rerunAfterFarm runs run once on local slots of its own, as the tier's one rerun after a farm attempt.
// A run that opts into the hub's build first runs the call's build in those slots, unless the call already ran it.
// line announces the rerun and opens its log.
// signal is the crash signal of the farm attempt, and is empty when that attempt did not crash.
// pressured says the farm attempt was a slice-pressure stop.
// farmSkips are the tests the farm attempt skipped for what the farm lacks, which the rerun runs here.
func (e *execution) rerunAfterFarm(run tierRun, wait slotWait, line, signal string, pressured bool, farmSkips []toolSkip) runEnd {
	rerunWait := slotWait{start: e.slotNow()}
	lease, code := acquireSlot(e.ctx, e.out, e.pool, e.location, e.request, tierName(run.number), run.tier.Slots, e.priority)
	if lease == nil {
		return runEnd{code: code, halt: true, farmSkips: unrunFarmSkips(len(farmSkips))}
	}
	defer releaseSlot(lease, e.request.root)
	rerunWait.held = e.slotNow()

	printLine(e.request.stderr, line)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	env := lease.InheritEnv(e.env)
	if buildsFirst(run) && !e.buildDone {
		if result, ok := e.runBuild(run, env); !ok {
			if result.buildFailed {
				printLine(e.request.stderr, fmt.Sprintf("gate test: the local rerun of %s did not run, since the build failed; see %s", tierName(run.number), e.buildFailure))
			}
			// A build that failed or was refused ran no test.
			end := e.report(run, result, wait)
			end.farmSkips = unrunFarmSkips(len(farmSkips))
			return end
		}
	}
	// The listing is taken with the slots held, so files local work wrote during the farm attempt are not the rerun's.
	before, listed, warning := e.untrackedFiles(run)
	retried := withUncheckedWarning(e.attempter().attempt(e.ctx, e.out, run, env, e.request, before, listed), warning)
	retried.rerunWait = rerunWait
	retried.farmSkips, retried.farmSkipsRanHere = farmSkips, true
	markRerun(&retried, line, signal, pressured)
	end := e.report(run, e.checkBudget(run, retried, e.rerunInSlots(env)), wait)
	if retried.refusal != "" {
		end.farmSkips = unrunFarmSkips(len(farmSkips))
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
