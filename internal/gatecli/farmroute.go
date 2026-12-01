// farmroute.go decides whether a tier run goes to the farm and takes it there:
// the listener's start, the farm lease, the fallback to this machine and the one local rerun.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// farmLeaser asks for slots on the farm.
type farmLeaser interface {
	// Machine returns the name of the farm a request would wait for, or why no farm can take one now.
	Machine() (string, error)
	// Request waits for the slots request names.
	Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error)
}

// listenerLeaser is the farmLeaser of the farm listener of the hub of location.
type listenerLeaser struct {
	location *lymcwd.Location
}

// Machine implements farmLeaser from the listener's state record.
func (l listenerLeaser) Machine() (string, error) {
	record, live, err := readListener(farmPaths(l.location))
	switch {
	case err != nil:
		return "", fmt.Errorf("read the farm listener's state: %w", err)
	case !live && record.BindCause != "":
		return "", errors.New(record.BindCause)
	case !live:
		return "", errors.New("no farm listener is running")
	case record.SocketCause != "":
		return "", errors.New(record.SocketCause)
	case record.Draining:
		return "", fmt.Errorf("the farm listener is draining: %s", record.DrainCause)
	case len(record.Farms) == 0:
		return "", errors.New("no farm is connected to the farm listener")
	}
	return record.Farms[0].Machine, nil
}

// Request implements farmLeaser over the listener's unix socket.
func (l listenerLeaser) Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error) {
	lease, err := gateslot.RequestFarmLease(ctx, farmPaths(l.location).Socket, request)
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

// farmRoute reports whether run may go to the farm under cfg.
// Both farm keys must be set, and the call must take slots of its own in a hub and run no copies.
// The tier must count with `go-json` and have neither the shared build nor a memory cap.
// The call's own words must hold no `-overlay` flag, whose file and the files it names are on this machine alone.
// Nor may it run on a temp checkout, whose paths its targets name and only this machine holds.
func farmRoute(cfg gateslot.Config, run tierRun, e *execution) bool {
	overlaid := slices.ContainsFunc(e.request.args, func(arg string) bool { return testFlagName(arg) == "overlay" })
	return cfg.Farm.Enabled && cfg.Farm.Listen != "" && !overlaid && e.request.checkoutRoot == "" &&
		e.pool != nil && !e.inherited && e.request.copies == 0 &&
		run.tier.Counter == counterGoJSON && !run.tier.SharedBuild && run.tier.MemoryMB == 0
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

// acquireFarm waits for the slots of run's tier on the farm, with a wait record that names the farm meanwhile.
// It returns the lease, or a nil lease and why the tier cannot run on the farm.
func (e *execution) acquireFarm(run tierRun) (farmLease, string) {
	var leaser farmLeaser = listenerLeaser{location: e.location}
	if e.farmLeaser != nil {
		leaser = e.farmLeaser
	}
	machine, err := leaser.Machine()
	if err != nil {
		return nil, err.Error()
	}

	tier := tierName(run.number)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseSlots, Tier: tier, Farm: machine})
	}
	site := strings.TrimSpace(siteLabelPrefix + " " + tier + " " + strings.Join(e.request.targets, " "))
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(e.location.AnchorPath()), gateslot.Wait{Site: site, PID: os.Getpid(), Started: time.Now(), Host: machine})
	if err != nil {
		logger.Warn("gate test: could not write the gate wait record", "cause", err)
	} else {
		defer os.Remove(waitPath)
	}

	lease, err := leaser.Request(e.ctx, farmwire.LeaseRequest{
		Slots: run.tier.Slots, Priority: int(e.priority), ExpectedSeconds: 0, Worktree: e.request.root, Tier: tier,
	})
	if err != nil {
		return nil, err.Error()
	}
	return lease, ""
}

// runFarm runs run on the farm under lease, which it releases, and returns how the run ended.
// wait is when the wait for the lease started.
// A runEnd with fallback set says nothing ran, and the lease is already released.
// An attempt with no verdict keeps its own record and is rerun once on this machine.
// So is one that ends in a shortage, a runner crash or a slice-pressure stop.
func (e *execution) runFarm(run tierRun, lease farmLease, wait slotWait) runEnd {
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
	result := runFarmAttempt(e.ctx, e.out, run, e.env, e.request, lease, worktreeTree{root: e.request.root})
	if result.fallback != "" {
		return runEnd{fallback: result.fallback}
	}
	if result.refusal != "" {
		return e.report(run, result, wait)
	}

	if result.noVerdict == "" {
		result.record.MemoryPressure = stoppedOnSlicePressure(result)
	}
	cause, signal, pressured := farmRerunCause(result)
	if cause == "" || e.ctx.Err() != nil {
		return e.report(run, result, wait)
	}

	result.record.RunnerCrash = signal
	result.record.WaitStart, result.record.SlotsHeld = wait.start, wait.held
	result.record.ReusedFrom = run.reusedFrom
	e.writeRecord(result.record, result.log, tierName(run.number))
	release()
	return e.rerunAfterFarm(run, wait, fmt.Sprintf("gate test: %s %s; running it once more on this machine", tierName(run.number), cause), signal, pressured)
}

// farmRerunCause returns why a farm attempt that ended as result is run once more on this machine.
// The cause is empty when the result stands.
// signal is the crash signal of a runner crash, and pressured says the attempt was a slice-pressure stop.
func farmRerunCause(result tierResult) (cause, signal string, pressured bool) {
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
	return "", "", false
}

// rerunAfterFarm runs run once on local slots of its own, as the tier's one rerun after a farm attempt.
// line announces the rerun and opens its log.
// signal is the crash signal of the farm attempt, and is empty when that attempt did not crash.
// pressured says the farm attempt was a slice-pressure stop.
func (e *execution) rerunAfterFarm(run tierRun, wait slotWait, line, signal string, pressured bool) runEnd {
	rerunWait := slotWait{start: e.slotNow()}
	lease, code := acquireSlot(e.ctx, e.out, e.pool, e.location, e.request, tierName(run.number), run.tier.Slots, e.priority)
	if lease == nil {
		return runEnd{code: code, halt: true}
	}
	defer releaseSlot(lease, e.request.root)
	rerunWait.held = e.slotNow()

	// The listing is taken with the slots held, so files local work wrote during the farm attempt are not the rerun's.
	before, listed := e.untrackedFiles(run)
	printLine(e.request.stderr, line)
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	retried := e.attempter().attempt(e.ctx, e.out, run, lease.InheritEnv(e.env), e.request, before, listed)
	retried.record.Rerun = true
	retried.rerunWait = rerunWait
	retried.shortage = failedOnShortage(retried)
	if retried.shortage == "" && signal != "" {
		retried.crash = runnerCrash(retried)
		retried.record.RunnerCrash = retried.crash
	}
	retried.pressureStop = pressured && stoppedOnSlicePressure(retried)
	retried.record.MemoryPressure = stoppedOnSlicePressure(retried)
	retried.log = append([]byte(line+"\n"), retried.log...)
	return e.report(run, retried, wait)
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
func (e *execution) untrackedFiles(run tierRun) (map[string]bool, bool) {
	if len(run.invocations) == 0 {
		return nil, false
	}
	list := gaterun.UntrackedFiles
	if e.listUntracked != nil {
		list = e.listUntracked
	}
	return list(e.request.root)
}
