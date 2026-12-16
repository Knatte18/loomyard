// farmchoice.go waits for a tier run's slots on the machine expected to finish it first.
// The candidates are this machine and the farm, or the farm alone for a call whose host is farm.
// It weighs the two before it waits and once a second while it waits, and moves the wait when the other gets ahead.

package gatecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
)

// choiceInterval is how often a run that waits for slots weighs the two machines again.
const choiceInterval = time.Second

// farmExpectBound bounds a run's wait for a farm expected to dial: the longest span in which one is expected.
const farmExpectBound = max(farmlisten.RedialGrace, farmlisten.FirstDialGrace, farmcore.StartRetry)

// placement is where a tier run got its slots, or why it got none.
type placement struct {
	local *gateslot.Lease
	farm  farmLease
	// cause is why the run does not go to the farm; it then takes local slots as a call with no farm does.
	cause string
	// code is the exit code of a wait that ended with no slots and halts the call, 0 otherwise.
	code int
	// farmMachine names the farm machine a farm lease is of.
	farmMachine string
	// farmThreads is the thread count of the farm a farm lease is of, 0 when the farm names none.
	farmThreads int
	// choice is the weighing that placed the run, nil when it weighed none.
	choice *gateslot.ChoiceRecord
}

// machineWait is a tier run's wait for slots on one machine, running in its own goroutine.
type machineWait struct {
	machine gateslot.Machine
	cancel  context.CancelFunc
	// done receives the wait's end once: a lease, or the error the wait ended with.
	done     chan machineGrant
	waitPath string
	// started is when the wait began.
	started time.Time
	// choice is the chooser's answer that started the wait.
	choice gateslot.Choice
	// record is the weighing that picked this wait.
	record *gateslot.ChoiceRecord
	// throttled says the wait began under a throttle that has held since, so a farm wait takes this machine's one slot there.
	throttled bool
}

// machineGrant is how one machine's wait ended.
type machineGrant struct {
	local *gateslot.Lease
	farm  farmLease
	err   error
	// fromFarm says the wait was a farm request.
	fromFarm bool
}

// granted reports whether the wait ended holding slots.
func (g machineGrant) granted() bool {
	return g.local != nil || g.farm != nil
}

// placeTier waits for run's slots on the machine expected to finish it first.
// It first waits while a farm is expected to dial the listener, as one lost a moment ago is.
// A farm that is no candidate returns its cause with nothing held, so the run waits locally exactly as with no farm.
// While it waits it weighs the two machines once each choice period.
// A wait on the farm keeps its weighing while a farm is expected to dial, and a wait on this machine stays here.
// It moves the wait when the chooser says so, cancelling the request it leaves.
// A grant that arrives meanwhile is kept, with the weighing that picked the wait it came from.
// A farm that goes down meanwhile leaves the last weighing of both machines as the run's, and a local grant then says so.
// A farm request that fails while a farm is expected to dial waits for it and weighs the two machines again.
// So does one that fails once the farm holds a newer connection than the request was made on.
// A farm request that fails otherwise returns its cause.
// A cancelled call or a failed local acquire returns the exit code.
// It reads the farm machine's throttle before each weighing.
// Under one the farm weighs as one slot, and a wait on it first takes this machine's one slot there.
// A throttle that starts while the run waits on the farm ends that wait and starts it again, so it takes that slot.
// It does so whether or not this machine's pool can be read.
func (e *execution) placeTier(run tierRun) placement {
	leaser := e.leaser()
	view, _, err := e.awaitExpectedFarm(run, leaser)
	switch {
	case e.ctx.Err() != nil:
		return placement{code: 1}
	case err != nil:
		return placement{cause: err.Error()}
	}
	dependencies, cause := e.farmDependencies(run)
	if cause != "" {
		return placement{cause: cause}
	}
	records, err := gateslot.ReadRunRecords(e.runLogDir)
	if err != nil {
		logger.Warn("gate test: could not read the run records, so the machine choice knows no run times", "dir", e.runLogDir, "cause", err)
	}
	host, err := machinename.Name()
	if err != nil {
		logger.Warn("gate test: could not read this machine's name, so the machine choice reads every record as this machine's", "cause", err)
	}
	ticker := time.NewTicker(e.choiceEvery())
	defer ticker.Stop()

	var current *machineWait
	var last *gateslot.ChoiceRecord
	farmUp := true
	place := func(grant machineGrant, choice *gateslot.ChoiceRecord) placement {
		return e.placed(grant, view, choice, farmUp)
	}
	for {
		throttle := e.farmThrottle()
		if current != nil && !throttle.on() {
			current.throttled = false
		}
		choice, record, weighed := e.weighMachines(run, records, host, view, farmUp, current, throttle)
		// A weighing that finds the farm down names no farm, so the last one that weighed both machines stays the run's.
		if weighed && (last == nil || record.FarmHost != "") {
			last = &record
		}
		lacksSlot := current != nil && current.machine == gateslot.MachineFarm && throttle.on() && !current.throttled
		// The slot is taken even when this machine's pool cannot be weighed, so the wait restarts on the answer it has.
		if lacksSlot && !weighed {
			choice, weighed = current.choice, true
		}
		if weighed && (current == nil || choice.Machine != current.machine || lacksSlot) {
			if current != nil {
				// A grant that beat the move belongs to the wait it came from, so that wait's own weighing is its record.
				if left := e.endWait(current); left.granted() {
					return place(left, current.record)
				}
				if choice.Machine != current.machine {
					printLine(e.request.stderr, moveLine(run, choice, view.machine, farmUp, e.placeOn == beamsetting.GateHostFarm))
				} else {
					logger.Info("gate test: the farm machine is now throttled, so the run asks the farm again", "tier", tierName(run.number), "machine", view.machine)
				}
			}
			current = e.startWait(run, choice, view.machine, dependencies, throttle)
			current.record = last
		}
		select {
		case grant := <-current.done:
			started := current.started
			e.removeWait(current)
			if grant.fromFarm && !grant.granted() && e.ctx.Err() == nil {
				// A farm lost while its request waited is redialing or already holds a newer connection,
				// so the request is made again once the farm is back.
				if refreshed, waited, err := e.awaitExpectedFarm(run, leaser); err == nil && (waited || refreshed.since.After(started)) {
					view, farmUp, current = refreshed, true, nil
					continue
				}
			}
			return place(grant, last)
		case <-ticker.C:
			refreshed, err := leaser.Farm()
			switch {
			case err == nil:
				view, farmUp = refreshed, true
			case !errors.Is(err, errFarmExpected) || current.machine != gateslot.MachineFarm:
				farmUp = false
			}
		}
	}
}

// awaitExpectedFarm returns the farm as leaser reads it, first waiting while a farm is expected to dial the listener.
// Before it waits it prints one line naming run.
// It then reads the farm once each choice period.
// It stops when the farm is up, no dial is expected any more or the call is cancelled.
// It also stops once farmExpectBound has passed, measured on the monotonic clock.
// So a wall clock stepped back does not extend the wait.
// waited reports whether it waited; a cancelled call returns the context's error.
// When the bound passes, it returns the last reading, whose error wraps errFarmExpected.
func (e *execution) awaitExpectedFarm(run tierRun, leaser farmLeaser) (view farmView, waited bool, err error) {
	view, err = leaser.Farm()
	if !errors.Is(err, errFarmExpected) {
		return view, false, err
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s waits up to %s for the farm: %v", tierName(run.number), farmExpectBound, err))
	deadline := time.Now().Add(farmExpectBound)
	ticker := time.NewTicker(e.choiceEvery())
	defer ticker.Stop()
	for errors.Is(err, errFarmExpected) && time.Now().Before(deadline) {
		select {
		case <-e.ctx.Done():
			return farmView{}, true, e.ctx.Err()
		case <-ticker.C:
		}
		view, err = leaser.Farm()
	}
	return view, true, err
}

// choiceEvery returns how often a run that waits for slots weighs the two machines again.
func (e *execution) choiceEvery() time.Duration {
	if e.choicePeriod > 0 {
		return e.choicePeriod
	}
	return choiceInterval
}

// weighMachines returns the chooser's answer for run as the two machines stand now, and the answer as a record keeps it.
// It reports false when this machine's pool cannot be read while the run already waits, and the run then stays.
// Before the run waits, an unreadable pool sends it to the farm.
// A farm that is no longer up is no candidate.
// A call whose host is farm pins the run to the farm while it is up.
// A tier run of tier1 or above under a call whose host is farm-first goes to the farm while it has free slots for it.
// Under throttle the farm's report weighs as the throttle's one slot.
func (e *execution) weighMachines(run tierRun, records []gateslot.RunRecord, host string, view farmView, farmUp bool, current *machineWait, throttle activeThrottle) (gateslot.Choice, gateslot.ChoiceRecord, bool) {
	local, err := e.localQueue()
	if err != nil {
		logger.Warn("gate test: could not read this machine's gate slots, so the machine choice stands", "cause", err)
		if current != nil {
			return gateslot.Choice{}, gateslot.ChoiceRecord{}, false
		}
		unread := gateslot.Choice{Machine: gateslot.MachineFarm}
		return unread, gateslot.ChoiceRecord{Machine: unread.Machine.String(), FarmHost: view.machine, Priority: int(e.priority), LocalUnread: err.Error()}, true
	}
	placement := gateslot.Placement{
		Now: e.choiceNow(), Tier: tierName(run.number), GateKey: e.request.gate, Slots: run.tier.Slots, Priority: e.priority,
		PID: os.Getpid(), Worktree: e.request.root, Records: records, Host: host, Local: local,
	}
	if farmUp {
		report := view.queue
		if throttle.on() {
			report.Slots = throttleSlots
		}
		placement.Farm = &gateslot.FarmQueue{Host: view.machine, Report: report}
	}
	if current != nil {
		placement.Waiting = current.machine
	}
	if e.placeOn == beamsetting.GateHostFarm {
		placement.Pinned = gateslot.MachineFarm
	}
	// A tier0 run weighs as under auto, so the farm takes the longer tiers and this machine's slots stay free for tier0.
	placement.FarmFirst = e.placeOn == beamsetting.GateHostFarmFirst && run.number > 0
	choice := gateslot.ChooseMachine(placement)
	return choice, placement.Record(choice), true
}

// localQueue returns this machine's pool as it stands now.
func (e *execution) localQueue() (gateslot.LocalQueue, error) {
	limits, err := e.pool.Limits()
	if err != nil {
		return gateslot.LocalQueue{}, err
	}
	holders, err := e.pool.Holders()
	if err != nil {
		return gateslot.LocalQueue{}, err
	}
	waiters, err := e.pool.Waiters()
	if err != nil {
		return gateslot.LocalQueue{}, err
	}
	return gateslot.LocalQueue{Slots: limits.Slots, Holders: holders, Waiters: waiters}, nil
}

// farmDependencies returns the dependencies of the hub's language that the worktree names, which a farm request carries.
// It adds those of each other language whose toolchain the farm config names, each naming its language.
// A non-empty cause says why the run cannot go to the farm: a file naming the hub language's that cannot be read,
// or a request that would not fit in one frame.
// Another language's that cannot be read are left out with a warning.
func (e *execution) farmDependencies(run tierRun) ([]farmwire.Dependency, string) {
	language := farmLanguage(e.cfg)
	dependencies, err := farmlisten.WorktreeDependencies(e.cfg.Languages, language, e.request.root, e.worktreeToolchain)
	if err != nil {
		return nil, err.Error()
	}
	for _, name := range e.cfg.Farm.Toolchains {
		extra := farmwire.Language(name)
		if extra == language {
			continue
		}
		found, err := farmlisten.WorktreeDependencies(e.cfg.Languages, extra, e.request.root, unversionedToolchain(extra))
		if err != nil {
			logger.Warn("gate test: the farm run gets no dependency of a language besides the hub's", "language", extra, "cause", err)
			continue
		}
		for _, dep := range found {
			dep.Language = extra
			dependencies = append(dependencies, dep)
		}
	}
	probe := farmwire.LeaseRequest{
		Slots: run.tier.Slots, Worktree: e.request.root, Tier: tierName(run.number), Language: language, Dependencies: dependencies,
	}
	encoded, err := json.Marshal(probe)
	if err != nil {
		panic(err)
	}
	// The listener relays the request to the farm as one frame.
	if len(encoded) > farmwire.MaxFrameBytes {
		return nil, fmt.Sprintf("the lease request naming the %d dependencies of the worktree takes %d bytes, over the farm's cap of %d bytes",
			len(dependencies), len(encoded), farmwire.MaxFrameBytes)
	}
	return dependencies, ""
}

// worktreeToolchain returns this machine's toolchain of the hub's farm language as it resolves in the worktree.
// The call reads it once, since its read starts the toolchain's programs.
func (e *execution) worktreeToolchain() (farmwire.Toolchain, error) {
	e.toolchainOnce.Do(func() {
		e.toolchain, _, e.toolchainErr = farmlisten.CallerToolchain(e.ctx, e.cfg.Languages, farmLanguage(e.cfg), e.request.root)
	})
	return e.toolchain, e.toolchainErr
}

// unversionedToolchain returns the reader of a toolchain of language with no version.
// A language the farm runs beside the hub's own so sends no dependency of a kind that reads the toolchain.
func unversionedToolchain(language farmwire.Language) farmlisten.ToolchainReader {
	return func() (farmwire.Toolchain, error) { return farmwire.Toolchain{Language: language}, nil }
}

// dependencyCause returns why the worktree's dependencies of the hub's farm language cannot be sent to a farm.
// It returns "" when they can, as farmlisten.LocalCause reads it, and the call reads it once.
func (e *execution) dependencyCause() string {
	e.dependencyOnce.Do(func() {
		e.dependencyBar = farmlisten.LocalCause(e.cfg.Languages, farmLanguage(e.cfg), e.request.root, e.worktreeToolchain)
	})
	return e.dependencyBar
}

// startWait starts run's wait for slots on the machine choice names, with a wait record and a phase that name it.
// A farm request sends the run time the choice expects there, and the hub's language and dependencies.
// Under throttle it first waits for this machine's one slot on the farm machine.
func (e *execution) startWait(run tierRun, choice gateslot.Choice, farmMachine string, dependencies []farmwire.Dependency, throttle activeThrottle) *machineWait {
	ctx, cancel := context.WithCancel(e.ctx)
	wait := &machineWait{machine: choice.Machine, cancel: cancel, done: make(chan machineGrant, 1), started: time.Now(), choice: choice, throttled: throttle.on()}
	tier := tierName(run.number)
	site := tierSite(e.request, tier)
	host := ""
	if choice.Machine == gateslot.MachineFarm {
		host = farmMachine
	}
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseSlots, Tier: tier, Farm: host})
	}
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(e.location.AnchorPath()), gateslot.Wait{Site: site, PID: os.Getpid(), Started: time.Now(), Host: host})
	if err != nil {
		logger.Warn("gate test: could not write the gate wait record", "cause", err)
	}
	wait.waitPath = waitPath

	if choice.Machine == gateslot.MachineFarm {
		request := farmwire.LeaseRequest{
			Slots: run.tier.Slots, Priority: int(e.priority), ExpectedSeconds: wholeSeconds(choice.FarmRunTime),
			Worktree: e.request.root, Tier: tier, Language: farmLanguage(e.cfg), Dependencies: dependencies,
		}
		leaser := e.leaser()
		go func() {
			lease, err := requestFarmLease(ctx, leaser, request, throttle, e.choiceEvery())
			wait.done <- machineGrant{farm: lease, err: err, fromFarm: true}
		}()
		return wait
	}
	holder := tierHolder(e.location, e.request, tier, e.priority)
	go func() {
		lease, err := e.pool.AcquireSlots(ctx, holder, run.tier.Slots)
		wait.done <- machineGrant{local: lease, err: err}
	}()
	return wait
}

// endWait cancels wait and returns how it ended, which holds slots when a grant arrived first.
func (e *execution) endWait(wait *machineWait) machineGrant {
	wait.cancel()
	grant := <-wait.done
	e.removeWait(wait)
	return grant
}

// removeWait removes wait's wait record and releases its context.
func (e *execution) removeWait(wait *machineWait) {
	wait.cancel()
	if wait.waitPath != "" {
		_ = os.Remove(wait.waitPath)
	}
}

// placed returns the placement a wait's end gives, with the machine name and thread count of the farm view names.
// The placement keeps choice, the weighing that placed the run.
// A local grant comes with the cause that the farm is no longer up when farmUp is false or choice picked the farm.
// A failed farm request gives its cause, and a failed local acquire the exit code of its refusal.
// Either gives exit code 1 once the call is cancelled.
func (e *execution) placed(grant machineGrant, view farmView, choice *gateslot.ChoiceRecord, farmUp bool) placement {
	switch {
	case grant.granted():
		granted := placement{local: grant.local, farm: grant.farm, farmMachine: view.machine, farmThreads: view.threads, choice: choice}
		if grant.local != nil && choice != nil && (!farmUp || choice.Machine == gateslot.MachineFarm.String()) {
			granted.cause = "the farm is no longer up"
		}
		return granted
	case e.ctx.Err() != nil:
		return placement{code: 1}
	case grant.fromFarm:
		return placement{cause: grant.err.Error(), choice: choice}
	}
	return placement{code: output.Err(e.out, fmt.Sprintf("gate test: cannot acquire a gate slot: %v; way forward: re-run the same command", grant.err))}
}

// moveLine renders the line that says a tier run's wait moves to the machine choice names.
// farmUp false says the move is the farm's going down, which weighed no finish.
// pinned says the call's host is the farm, so a move to the farm weighed no finish either.
// Nor does a move a farm-first run makes to the farm's free slots.
func moveLine(run tierRun, choice gateslot.Choice, farmMachine string, farmUp, pinned bool) string {
	if !farmUp {
		return fmt.Sprintf("gate test: %s moves its wait to this machine, since the farm %s is no longer up", tierName(run.number), farmMachine)
	}
	if pinned && choice.Machine == gateslot.MachineFarm {
		return fmt.Sprintf("gate test: %s moves its wait from this machine back to the farm %s, which is up again, since the call's host is farm",
			tierName(run.number), farmMachine)
	}
	if choice.FarmFirst {
		return fmt.Sprintf("gate test: %s moves its wait from this machine to the farm %s, which has free slots for it, since the call's host is %s",
			tierName(run.number), farmMachine, beamsetting.GateHostFarmFirst)
	}
	to, from, finish, left := "this machine", "the farm "+farmMachine, choice.LocalFinish, choice.FarmFinish
	if choice.Machine == gateslot.MachineFarm {
		to, from, finish, left = "the farm "+farmMachine, "this machine", choice.FarmFinish, choice.LocalFinish
	}
	return fmt.Sprintf("gate test: %s moves its wait from %s to %s, which is expected to finish it in %s instead of %s",
		tierName(run.number), from, to, finish.Round(time.Second), left.Round(time.Second))
}

// stayLine renders the line that says run takes slots on this machine and not the farm, for cause.
func stayLine(run tierRun, cause string) string {
	return fmt.Sprintf("gate test: %s runs on this machine, not the farm: %s", runLabel(run), cause)
}

// localPickLine renders the line that says the machine choice keeps run on this machine, with the figures it compared.
// A run that already waited here and stayed though the farm's finish was lower says the farm was not a tenth ahead.
func localPickLine(run tierRun, choice *gateslot.ChoiceRecord) string {
	if choice.FarmWaitSec >= gateslot.NoSlotWait.Seconds() {
		return stayLine(run, fmt.Sprintf("the farm %s has no slot for this hub's peer now", choice.FarmHost))
	}
	line := stayLine(run, fmt.Sprintf("the machine choice expects it to finish here in %s and on the farm %s in %s, "+
		"from a run of %s after a wait of %s here and a run of %s after a wait of %s there",
		roundedSeconds(choice.LocalFinishSec), choice.FarmHost, roundedSeconds(choice.FarmFinishSec),
		roundedSeconds(choice.LocalRunSec), roundedSeconds(choice.LocalWaitSec), roundedSeconds(choice.FarmRunSec), roundedSeconds(choice.FarmWaitSec)))
	if choice.Waiting == gateslot.MachineLocal.String() && choice.FarmFinishSec < choice.LocalFinishSec {
		line += "; the wait stayed here since the farm was not a tenth ahead"
	}
	return line
}

// roundedSeconds returns seconds as a duration rounded to the second.
func roundedSeconds(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second)).Round(time.Second)
}

// leaser returns the call's farm leaser: the one a test set, or the hub's farm listener.
func (e *execution) leaser() farmLeaser {
	if e.farmLeaser != nil {
		return e.farmLeaser
	}
	return listenerLeaser{location: e.location, peer: e.peer.Name, asksForFarm: e.asksForFarm(), now: time.Now}
}
