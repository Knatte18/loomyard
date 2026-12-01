// farmchoice.go waits for a tier run's slots on the machine expected to finish it first, this machine's or the farm's.
// It weighs the two before it waits and once a second while it waits, and moves the wait when the other gets ahead.

package gatecli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
)

// choiceInterval is how often a run that waits for slots weighs the two machines again.
const choiceInterval = time.Second

// placement is where a tier run got its slots, or why it got none.
type placement struct {
	local *gateslot.Lease
	farm  farmLease
	// cause is why the run does not go to the farm; it then takes local slots as a call with no farm does.
	cause string
	// code is the exit code of a wait that ended with no slots and halts the call, 0 otherwise.
	code int
}

// machineWait is a tier run's wait for slots on one machine, running in its own goroutine.
type machineWait struct {
	machine gateslot.Machine
	cancel  context.CancelFunc
	// done receives the wait's end once: a lease, or the error the wait ended with.
	done     chan machineGrant
	waitPath string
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
// A farm that is no candidate returns its cause with nothing held, so the run waits locally exactly as with no farm.
// While it waits it weighs the two machines once each choiceInterval.
// It moves the wait when the chooser says so, cancelling the request it leaves.
// A grant that arrives meanwhile is kept.
// A farm request that fails returns its cause; a cancelled call or a failed local acquire returns the exit code.
func (e *execution) placeTier(run tierRun) placement {
	leaser := e.leaser()
	view, err := leaser.Farm()
	if err != nil {
		return placement{cause: err.Error()}
	}
	modules, cause := e.farmModules(run)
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
	ticker := time.NewTicker(choiceInterval)
	defer ticker.Stop()

	var current *machineWait
	farmUp := true
	for {
		choice, weighed := e.weighMachines(run, records, host, view, farmUp, current)
		if weighed && (current == nil || choice.Machine != current.machine) {
			if current != nil {
				if left := e.endWait(current); left.granted() {
					return e.placed(left)
				}
				printLine(e.request.stderr, moveLine(run, choice, view.machine, farmUp))
			}
			current = e.startWait(run, choice, view.machine, modules)
		}
		select {
		case grant := <-current.done:
			e.removeWait(current)
			return e.placed(grant)
		case <-ticker.C:
			refreshed, err := leaser.Farm()
			farmUp = err == nil
			if farmUp {
				view = refreshed
			}
		}
	}
}

// weighMachines returns the chooser's answer for run as the two machines stand now.
// It reports false when this machine's pool cannot be read while the run already waits, and the run then stays.
// Before the run waits, an unreadable pool sends it to the farm.
// A farm that is no longer up is no candidate.
func (e *execution) weighMachines(run tierRun, records []gateslot.RunRecord, host string, view farmView, farmUp bool, current *machineWait) (gateslot.Choice, bool) {
	local, err := e.localQueue()
	if err != nil {
		logger.Warn("gate test: could not read this machine's gate slots, so the machine choice stands", "cause", err)
		if current != nil {
			return gateslot.Choice{}, false
		}
		return gateslot.Choice{Machine: gateslot.MachineFarm}, true
	}
	placement := gateslot.Placement{
		Now: time.Now(), Tier: tierName(run.number), GateKey: e.request.gate, Slots: run.tier.Slots, Priority: e.priority,
		PID: os.Getpid(), Worktree: e.request.root, Records: records, Host: host, Local: local,
	}
	if farmUp {
		placement.Farm = &gateslot.FarmQueue{Host: view.machine, Report: view.queue}
	}
	if current != nil {
		placement.Waiting = current.machine
	}
	return gateslot.ChooseMachine(placement), true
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

// farmModules returns the module versions the worktree's go.sum names, which a farm request carries.
// A non-empty cause says why the run cannot go to the farm: a go.sum that cannot be read,
// or a request that would not fit in one frame.
func (e *execution) farmModules(run tierRun) ([]farmwire.Module, string) {
	modules, err := farmlisten.WorktreeModules(e.request.root)
	if err != nil {
		return nil, err.Error()
	}
	probe := farmwire.LeaseRequest{Slots: run.tier.Slots, Worktree: e.request.root, Tier: tierName(run.number), Modules: modules}
	encoded, err := json.Marshal(probe)
	if err != nil {
		panic(err)
	}
	// The listener relays the request to the farm as one frame.
	if len(encoded) > farmwire.MaxFrameBytes {
		return nil, fmt.Sprintf("the lease request naming the %d modules of the worktree's go.sum takes %d bytes, over the farm's cap of %d bytes",
			len(modules), len(encoded), farmwire.MaxFrameBytes)
	}
	return modules, ""
}

// startWait starts run's wait for slots on the machine choice names, with a wait record and a phase that name it.
// A farm request sends the run time the choice expects there, and the module versions modules names.
func (e *execution) startWait(run tierRun, choice gateslot.Choice, farmMachine string, modules []farmwire.Module) *machineWait {
	ctx, cancel := context.WithCancel(e.ctx)
	wait := &machineWait{machine: choice.Machine, cancel: cancel, done: make(chan machineGrant, 1)}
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
			Worktree: e.request.root, Tier: tier, Modules: modules,
		}
		leaser := e.leaser()
		go func() {
			lease, err := leaser.Request(ctx, request)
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

// placed returns the placement a wait's end gives.
// A failed farm request gives its cause, and a failed local acquire the exit code of its refusal.
// Either gives exit code 1 once the call is cancelled.
func (e *execution) placed(grant machineGrant) placement {
	switch {
	case grant.granted():
		return placement{local: grant.local, farm: grant.farm}
	case e.ctx.Err() != nil:
		return placement{code: 1}
	case grant.fromFarm:
		return placement{cause: grant.err.Error()}
	}
	return placement{code: output.Err(e.out, fmt.Sprintf("gate test: cannot acquire a gate slot: %v; way forward: re-run the same command", grant.err))}
}

// moveLine renders the line that says a tier run's wait moves to the machine choice names.
// farmUp false says the move is the farm's going down, which weighed no finish.
func moveLine(run tierRun, choice gateslot.Choice, farmMachine string, farmUp bool) string {
	if !farmUp {
		return fmt.Sprintf("gate test: %s moves its wait to this machine, since the farm %s is no longer up", tierName(run.number), farmMachine)
	}
	to, from, finish, left := "this machine", "the farm "+farmMachine, choice.LocalFinish, choice.FarmFinish
	if choice.Machine == gateslot.MachineFarm {
		to, from, finish, left = "the farm "+farmMachine, "this machine", choice.FarmFinish, choice.LocalFinish
	}
	return fmt.Sprintf("gate test: %s moves its wait from %s to %s, which is expected to finish it in %s instead of %s",
		tierName(run.number), from, to, finish.Round(time.Second), left.Round(time.Second))
}

// leaser returns the call's farm leaser: the one a test set, or the hub's farm listener.
func (e *execution) leaser() farmLeaser {
	if e.farmLeaser != nil {
		return e.farmLeaser
	}
	return listenerLeaser{location: e.location}
}
