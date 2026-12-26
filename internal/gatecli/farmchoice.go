// farmchoice.go waits for a tier run's slots on the machine expected to finish it first.
// The candidates are the connected peers of the hub that have not failed the run,
// and the wait moves when another gets ahead.
// This machine is one too, unless the hub's language row is kept off it, the call is pinned to the farm,
// or a peer failed the run and another is left to try.

package gatecli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// errOverFrameCap marks a lease request that is too large to send to a farm.
var errOverFrameCap = errors.New("over the farm's cap")

// choiceInterval is how often a run that waits for slots weighs the two machines again.
const choiceInterval = time.Second

// refusalReportBound is how long a farm's queue report may lag behind a refusal its lease answer already gave:
// the farm rereads its policy at most once a second.
// A request that fails while its farm still reports no refusal is read again for this long, plus one choice period.
const refusalReportBound = time.Second

// placement is where a tier run got its slots, or why it got none.
type placement struct {
	local *gateslot.Lease
	farm  farmLease
	// cause is why the run does not go to the farm; it then takes local slots as a call with no farm does.
	cause string
	// code is the exit code of a wait that ended with no slots and halts the call, 0 otherwise.
	code int
	// farmFault says code stands for a run no peer could take, which judges no code.
	farmFault bool
	// farmPeer names the peer whose farm a farm lease is of.
	farmPeer string
	// farmMachine names the farm machine a farm lease is of.
	farmMachine string
	// farmThreads is the thread count of the farm a farm lease is of, 0 when the farm names none.
	farmThreads int
	// choice is the weighing that placed the run, nil when it weighed none.
	choice *gateslot.ChoiceRecord
}

// peerFarm is one live peer's farm as a tier run last read it.
type peerFarm struct {
	// peer is the peer's name in this machine's peer record.
	peer   string
	leaser farmLeaser
	// view is the farm as it last read up.
	view farmView
	// err is why the farm takes no run now, nil while it is up.
	err error
}

// farmRefusal is the refusal cause a connected farm reports, with when it first reported it.
type farmRefusal struct {
	since time.Time
	cause string
	// updating says the cause is an update or a deploy under way.
	updating bool
	// awaitsRelease says the cause's one lack is a release of this machine's own lym, which this machine has yet to sign.
	awaitsRelease bool
	// deploying says a production deploy of this machine was installing and signing as such a lack was read,
	// so the release is still coming.
	deploying bool
}

// Error implements error with the refusal's cause.
func (r *farmRefusal) Error() string { return r.cause }

// machineWait is a tier run's wait for slots on one machine.
type machineWait struct {
	machine gateslot.Machine
	// farm is the peer's farm a farm wait is on, the zero peerFarm for a wait on this machine.
	farm   peerFarm
	cancel context.CancelFunc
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

// placeTier waits for run's slots on the machine expected to finish it first, and returns where the run got them.
// failed names the peers whose farms already failed the run, each with its cause, and gains the peers that fail it here.
// spent holds the run's earlier waits for peers and gains those made here.
// A placement with neither slots nor an exit code leaves the run to take slots on this machine, with nothing held.
// A run whose dependencies cannot be sent gets such a placement,
// or an exit code when this machine is no candidate for it and its request is within the frame cap.
func (e *execution) placeTier(run tierRun, failed map[string]string, spent *time.Duration) placement {
	farms := e.peerFarms()
	failedAt := map[string]time.Time{}
	decision, _ := e.awaitPeers(run, farms, failed, spent)
	switch {
	case e.ctx.Err() != nil:
		return placement{code: 1}
	case decision.Route == farmcore.RouteFail:
		return e.failPlacement(run, farms, failed, decision)
	case decision.Route == farmcore.RouteHere:
		cause := farmsCause(farms)
		// A call whose host is farm runs here only as a release gate whose every peer lacks just the release it precedes.
		if e.farmPinned() {
			cause = fmt.Sprintf("the call runs the gate of %s, every live peer lacks only a release of this machine's lym, and the call's pass lets this machine sign a newer one: %s",
				gateslot.ReleaseGateKeyName(), cause)
		}
		return placement{cause: cause}
	}
	e.namePassedOver(run, farms, decision)
	dependencies, err := e.farmDependencies(run)
	if err != nil {
		return e.placeUnsendable(run, err)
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
	place := func(grant machineGrant, choice *gateslot.ChoiceRecord, farm peerFarm) placement {
		return e.placed(grant, farm, choice, len(decision.Candidates) > 0)
	}
	for {
		if current != nil && current.machine == gateslot.MachineFarm && !e.farmThrottle(current.farm.peer).on() {
			current.throttled = false
		}
		candidates := candidateFarms(farms, decision)
		// A run with no local candidate and no peer to weigh keeps the wait it has, or waits for a peer to come up.
		if len(candidates) > 0 || decision.LocalCandidate {
			choice, record, weighed := e.weighMachines(run, records, host, candidates, !decision.LocalCandidate, current)
			// A weighing that finds no farm up names none, so the last one that weighed a farm stays the run's.
			if weighed && (last == nil || record.FarmHost != "") {
				last = &record
			}
			lacksSlot := current != nil && current.machine == gateslot.MachineFarm && e.farmThrottle(current.farm.peer).on() && !current.throttled
			// The slot is taken even when this machine's pool cannot be weighed, so the wait restarts on the answer it has.
			if lacksSlot && !weighed {
				choice, weighed = current.choice, true
			}
			moved := current == nil || choice.Machine != current.machine || choice.Machine == gateslot.MachineFarm && choice.Peer != current.farm.peer
			if weighed && (moved || lacksSlot) {
				if current != nil {
					// A grant that beat the move belongs to the wait it came from, so that wait's own weighing is its record.
					if left := e.endWait(current); left.granted() {
						return place(left, current.record, current.farm)
					}
					if moved {
						printLine(e.request.stderr, moveLine(run, choice, current.farm.view.machine, len(decision.Candidates) > 0, e.placeOn == beamsetting.GateHostFarm))
					} else {
						logger.Info("gate test: the farm machine is now throttled, so the run asks the farm again", "tier", runLabel(run), "machine", current.farm.view.machine)
					}
				}
				throttle := activeThrottle{}
				if choice.Machine == gateslot.MachineFarm {
					throttle = e.farmThrottle(choice.Peer)
				}
				current = e.startWait(run, choice, farmNamed(farms, choice.Peer), dependencies, throttle)
				current.record = last
			}
		}
		var done chan machineGrant
		if current != nil {
			done = current.done
		}
		select {
		case grant := <-done:
			started, farm := current.started, current.farm
			e.removeWait(current)
			if !grant.fromFarm || grant.granted() || e.ctx.Err() != nil {
				return place(grant, last, farm)
			}
			current = nil
			var waited bool
			decision, waited = e.awaitPeers(run, farms, failed, spent)
			marked := !e.lostBriefly(farms, farm.peer, started, waited)
			if marked {
				failed[farm.peer], failedAt[farm.peer] = grant.err.Error(), time.Now()
				e.forgiveReconnected(farms, failed, failedAt)
				decision, _ = e.awaitPeers(run, farms, failed, spent)
			}
			switch {
			case e.ctx.Err() != nil:
				return placement{code: 1}
			case decision.Route == farmcore.RouteFail:
				return e.failPlacement(run, farms, failed, decision)
			case decision.Route == farmcore.RouteHere:
				return place(grant, last, farm)
			}
			if marked {
				printLine(e.request.stderr, fmt.Sprintf("gate test: %s's request to the peer %s failed: %v; it tries the next connected peer", runLabel(run), farm.peer, grant.err))
			} else {
				e.namePassedOver(run, farms, decision)
			}
		case <-ticker.C:
			readFarms(farms)
			e.startPendingListener(farms)
			keep := ""
			if current != nil && current.machine == gateslot.MachineFarm {
				keep = current.farm.peer
			}
			// Only awaitPeers waits for a peer, so this reading counts no time waited.
			decision = e.decideRoute(farms, failed, keep, 0)
			if decision.Route == farmcore.RouteFail {
				if current != nil {
					if left := e.endWait(current); left.granted() {
						return place(left, current.record, current.farm)
					}
				}
				return e.failPlacement(run, farms, failed, decision)
			}
		}
	}
}

// placeUnsendable returns the placement of run, whose dependencies cannot be sent to a farm for err.
// A cancelled call gets exit code 1.
// A call with no local candidate gets the exit code of its refusal, unless the request is over the frame cap.
// Any other call gets err as the cause it runs here.
func (e *execution) placeUnsendable(run tierRun, err error) placement {
	switch {
	case e.ctx.Err() != nil:
		return placement{code: 1}
	case !e.noLocalCandidate() || errors.Is(err, errOverFrameCap):
		return placement{cause: err.Error()}
	}
	// A restore's own errors name their way forward.
	way := ""
	var unrestored *farmcaller.UnrestoredError
	if !errors.As(err, &unrestored) && !errors.Is(err, farmcaller.ErrRestoreElsewhere) {
		way = "; way forward: repair or remove the file the error names, and restore again where it is an assets file"
	}
	return placement{code: output.Err(e.out, fmt.Sprintf("gate test: %s cannot run on the farm, and the call never falls back to this machine: %v%s; "+
		"then re-run the same command", runLabel(run), err, way))}
}

// namePassedOver prints one line for each peer of farms that refuses run, as run goes to another host.
// A peer of another build is one such.
// A peer is named only while decision holds another host that can take the run.
// A peer is named again in the same call only once its cause has changed.
func (e *execution) namePassedOver(run tierRun, farms []peerFarm, decision farmcore.RouteDecision) {
	for _, farm := range farms {
		var refusal *farmRefusal
		if !errors.As(farm.err, &refusal) || e.passedOver[farm.peer] == refusal.cause {
			continue
		}
		another := func(name string) bool { return name != farm.peer }
		if !decision.LocalCandidate && !slices.ContainsFunc(decision.Candidates, another) {
			continue
		}
		if e.passedOver == nil {
			e.passedOver = map[string]string{}
		}
		e.passedOver[farm.peer] = refusal.cause
		printLine(e.request.stderr, fmt.Sprintf("gate test: %s passes over the peer %s, which takes no run now: %s; it goes to another host",
			runLabel(run), farm.peer, refusal.cause))
	}
}

// lostBriefly reports whether the failed lease request of peer, made at started, says nothing against the peer.
// That holds when its farm is expected to connect again or holds a connection newer than the request was made on.
// It holds when the farm reports a refusal, or sits behind a listener that is draining or not yet running.
// waited says the run waited for the farms since the request failed, so a farm that is up again was lost meanwhile.
// For a run with no local candidate it first gives the farm a moment to show one of these, such as a late refusal.
func (e *execution) lostBriefly(farms []peerFarm, peer string, started time.Time, waited bool) bool {
	briefly := func(upCounts bool) bool {
		again := farmNamed(farms, peer)
		return pendingFarm(again) || again.err == nil && (upCounts || again.view.since.After(started))
	}
	if e.ctx.Err() != nil {
		return false
	}
	if briefly(waited) {
		return true
	}
	if !e.noLocalCandidate() {
		return false
	}
	deadline := time.Now().Add(cmp.Or(e.reportLag, refusalReportBound) + e.choiceEvery())
	ticker := time.NewTicker(e.choiceEvery())
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		select {
		case <-e.ctx.Done():
			return false
		case <-ticker.C:
		}
		readFarms(farms)
		if briefly(false) {
			return true
		}
	}
	return false
}

// pendingFarm reports whether farm takes no run now for a cause expected to clear:
// it is expected to connect, sits behind a listener that is draining or not yet running, or reports a refusal.
func pendingFarm(farm peerFarm) bool {
	var refusal *farmRefusal
	return errors.Is(farm.err, errFarmExpected) || errors.Is(farm.err, errListenerPending) || errors.As(farm.err, &refusal)
}

// noLocalCandidate reports whether the call's tier runs wait for a peer rather than weigh this machine:
// the hub's row is kept off it, or the call is pinned to the farm.
// A farm-host release gate call still runs here while every live peer lacks only the release of this machine's own lym.
func (e *execution) noLocalCandidate() bool {
	return len(e.keptOff) > 0 || e.farmPinned()
}

// finalizeOnFarm reports whether the call is a `gateslot.FinalizeGateKey` call that never falls back to this machine:
// one with no --host that places its tier runs by a beam.gate_host other than local.
// A call that may start no farm listener places by none.
func (e *execution) finalizeOnFarm() bool {
	return e.request.gate == gateslot.FinalizeGateKey && e.request.host == "" && e.placeOn != "" && e.placeOn != beamsetting.GateHostLocal
}

// localRerunBar returns why a run of the call that the farm could not finish never moves to this machine.
// It is "" when such a run may.
func (e *execution) localRerunBar() string {
	switch {
	case len(e.keptOff) > 0:
		return "this machine keeps the run's language row off itself"
	case e.finalizeOnFarm():
		return "a --gate " + gateslot.FinalizeGateKey + " call never falls back to this machine"
	case e.farmPinned():
		return "the call's host is farm"
	}
	return ""
}

// farmFirst reports whether the call places its tier runs farm-first.
func (e *execution) farmFirst() bool {
	return e.placeOn == beamsetting.GateHostFarmFirst && !e.finalizeOnFarm()
}

// forgiveReconnected clears the failed mark of each peer whose farm holds a connection made after the mark.
// It acts only on a run with no local candidate whose every live peer is marked,
// so the run tries those peers again before it fails.
func (e *execution) forgiveReconnected(farms []peerFarm, failed map[string]string, failedAt map[string]time.Time) {
	if !e.noLocalCandidate() || slices.ContainsFunc(farms, func(farm peerFarm) bool { return failed[farm.peer] == "" }) {
		return
	}
	for _, farm := range farms {
		if farm.err == nil && farm.view.since.After(failedAt[farm.peer]) {
			delete(failed, farm.peer)
			delete(failedAt, farm.peer)
		}
	}
}

// peerFarms returns the farms of the hub's live peers in the order of their names, each read once.
// A test's single leaser stands for the call's first live peer alone, and a test's leaser of a live peer for that peer.
func (e *execution) peerFarms() []peerFarm {
	var farms []peerFarm
	if e.farmLeaser != nil {
		farms = []peerFarm{{peer: e.peer.Name, leaser: e.farmLeaser}}
	} else {
		deployLock, err := netstate.DeployLockPath()
		if err != nil {
			logger.Warn("gate test: could not name the deploy lock, so no deploy counts as running", "cause", err)
		}
		for _, live := range e.peer.Live {
			var leaser farmLeaser = listenerLeaser{
				location: e.location, peer: live.Name,
				asksForFarm: e.asksForFarm() || len(e.keptOff) > 0 || e.farmFirst(), deployLock: deployLock, now: time.Now,
				relayAway: relayAwayCause,
			}
			if seam, set := e.peerLeasers[live.Name]; set {
				leaser = seam
			}
			farms = append(farms, peerFarm{peer: live.Name, leaser: leaser})
		}
	}
	readFarms(farms)
	return farms
}

// readFarms reads every farm of farms again, keeping each one's last up view.
func readFarms(farms []peerFarm) {
	for i := range farms {
		view, err := farms[i].leaser.Farm()
		if err == nil {
			farms[i].view = view
		}
		farms[i].err = err
	}
}

// farmNamed returns the farm of farms whose peer is peer, the zero peerFarm when none is.
func farmNamed(farms []peerFarm, peer string) peerFarm {
	if i := slices.IndexFunc(farms, func(farm peerFarm) bool { return farm.peer == peer }); i >= 0 {
		return farms[i]
	}
	return peerFarm{}
}

// candidateFarms returns the farms of farms that decision weighs, in order.
func candidateFarms(farms []peerFarm, decision farmcore.RouteDecision) []peerFarm {
	var candidates []peerFarm
	for _, farm := range farms {
		if slices.Contains(decision.Candidates, farm.peer) {
			candidates = append(candidates, farm)
		}
	}
	return candidates
}

// decideRoute returns the way a tier run goes as farms read now, with the peers in failed already tried.
// keep names the peer the run waits on, which counts as up while it is expected to connect again; empty names none.
// For a farm-first run it also counts as up while its listener is draining or not running.
// A refusal past farmlisten.RedialGrace counts as the peer being unable to take the run.
// An update's or deploy's refusal has farmcore.FarmFirstWait instead.
// In a run with no local candidate, bar to the release gate, it has farmcore.ReleaseWait.
// So has a lack of only this machine's own release while a deploy here installs and signs, bar to the release gate.
// A listener that is draining or not yet running counts as a peer expected to connect.
// A run with no local candidate waits for such a peer.
// So does a farm-first run while waited, the time it has waited for one, is under farmcore.FarmFirstWait.
// A rerun leaves out the machine that failed its first attempt while another peer is up.
func (e *execution) decideRoute(farms []peerFarm, failed map[string]string, keep string, waited time.Duration) farmcore.RouteDecision {
	now := time.Now()
	standings := make([]farmcore.PeerStanding, 0, len(farms))
	for _, farm := range farms {
		standing := farmcore.PeerStanding{Name: farm.peer, Failed: failed[farm.peer] != ""}
		var refusal *farmRefusal
		switch {
		case farm.err == nil, keep != "" && farm.peer == keep &&
			(errors.Is(farm.err, errFarmExpected) || e.farmFirst() && errors.Is(farm.err, errListenerPending)):
			standing.Up = true
		case errors.Is(farm.err, errFarmExpected), errors.Is(farm.err, errListenerPending):
			standing.Expected = true
		case errors.As(farm.err, &refusal):
			grace := farmlisten.RedialGrace
			switch {
			case e.waitsOutRelease(refusal),
				refusal.updating && e.noLocalCandidate() && e.request.gate != gateslot.ReleaseGateKey:
				grace = farmcore.ReleaseWait
			case refusal.updating:
				grace = farmcore.FarmFirstWait
			}
			standing.Refused, standing.RefusedPastGrace, standing.AwaitsRelease = true, now.Sub(refusal.since) > grace, refusal.awaitsRelease
		}
		standings = append(standings, standing)
	}
	facts := farmcore.RouteFacts{
		KeptOff: len(e.keptOff) > 0, FarmAsked: e.farmPinned(), FarmFirst: e.farmFirst(),
		ReleaseGate: e.request.gate == gateslot.ReleaseGateKey, Waited: waited, Peers: standings,
	}
	if e.faultedMachine != "" {
		others := facts
		others.Peers = slices.Clone(standings)
		for i, farm := range farms {
			others.Peers[i].Failed = others.Peers[i].Failed || farm.view.machine == e.faultedMachine
		}
		if decision := farmcore.DecideRoute(others); len(decision.Candidates) > 0 {
			return decision
		}
	}
	return farmcore.DecideRoute(facts)
}

// waitsOutRelease reports whether the call waits up to farmcore.ReleaseWait for a peer that refusal keeps from it.
// It does when the refusal's one lack is this machine's own release and a deploy here is installing and signing.
// The release gate call that release waits on does not.
func (e *execution) waitsOutRelease(refusal *farmRefusal) bool {
	return refusal.awaitsRelease && refusal.deploying && e.request.gate != gateslot.ReleaseGateKey
}

// farmPinned reports whether the call's runs wait for a peer: its host is farm, or it is a finalize call on the farm.
// The exception is a release gate call while every live peer lacks only the release of this machine's own lym.
// An upkeep call with no --host is not: its runs go to a peer while one is up, and run here otherwise.
func (e *execution) farmPinned() bool {
	return e.finalizeOnFarm() || e.placeOn == beamsetting.GateHostFarm && !upkeepOnFarm(e.request)
}

// awaitPeers reads farms again and returns the way the run goes, first waiting while that way is to wait.
// A run with no local candidate waits, and a farm-first run until its waits add up to farmcore.FarmFirstWait.
// spent holds the run's earlier waits and gains this one, so time queued for slots counts in neither.
// So a peer that is down costs any other run with this machine as a candidate no wait.
// Before it waits it prints one line naming run and each peer's cause, which names why a draining listener drains.
// While it waits, a listener whose drain has ended is started again.
// The wait ends when a peer is up or when none is expected any more.
// It also ends when the listener's start fails, with that failure as the cause.
// waited reports whether it waited; a cancelled call ends the wait.
func (e *execution) awaitPeers(run tierRun, farms []peerFarm, failed map[string]string, spent *time.Duration) (decision farmcore.RouteDecision, waited bool) {
	readFarms(farms)
	decision = e.decideRoute(farms, failed, "", *spent)
	if decision.Route != farmcore.RouteWait {
		return decision, false
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s waits for a linked peer that can take it: %s", runLabel(run), farmsCause(farms)))
	ticker := time.NewTicker(e.choiceEvery())
	defer ticker.Stop()
	started := time.Now()
	defer func() { *spent += time.Since(started) }()
	for decision.Route == farmcore.RouteWait {
		select {
		case <-e.ctx.Done():
			return decision, true
		case <-ticker.C:
		}
		readFarms(farms)
		e.startPendingListener(farms)
		decision = e.decideRoute(farms, failed, "", *spent+time.Since(started))
	}
	return decision, true
}

// startPendingListener starts the hub's farm listener again when a farm waits on one that is draining or not running.
// It acts only for a run with no local candidate or a farm-first run.
// A live listener, a draining one included, is left as it is.
// A start that fails replaces the cause of each such farm, so the run ends its wait with the way forward the start names.
func (e *execution) startPendingListener(farms []peerFarm) {
	pending := func(farm peerFarm) bool { return errors.Is(farm.err, errListenerPending) }
	if !e.noLocalCandidate() && !e.farmFirst() || !slices.ContainsFunc(farms, pending) {
		return
	}
	start := e.startListener
	if start == nil {
		start = ensureFarmListener
	}
	err := start(e.location)
	if err == nil {
		return
	}
	for i := range farms {
		if pending(farms[i]) {
			farms[i].err = fmt.Errorf("the farm listener could not start: %w", err)
		}
	}
}

// farmsCause returns why the farms take no run now: the one farm's cause, or each peer's named.
func farmsCause(farms []peerFarm) string {
	if len(farms) == 1 && farms[0].err != nil {
		return farms[0].err.Error()
	}
	var causes []string
	for _, farm := range farms {
		if farm.err != nil {
			causes = append(causes, fmt.Sprintf("the peer %s: %v", farm.peer, farm.err))
		}
	}
	return strings.Join(causes, "; ")
}

// failPlacement fails run, which no linked peer can take while this machine is no candidate, and returns its exit code.
// The cause names each unable peer's own cause and the way forward: the same command again once a peer takes runs.
// When none comes to, the operator takes the step each peer's cause names on that peer.
// A peer refusing for lack of this machine's own release also names the deploy:
// one stuck short of signing it, or none installing and signing.
// For a row this machine keeps off, the operator may also remove that keep-off here.
func (e *execution) failPlacement(run tierRun, farms []peerFarm, failed map[string]string, decision farmcore.RouteDecision) placement {
	causes := make([]string, 0, len(decision.Unable))
	for _, name := range decision.Unable {
		cause := failed[name]
		if farm := farmNamed(farms, name); cause == "" && farm.err != nil {
			cause = farm.err.Error()
			var refusal *farmRefusal
			if errors.As(farm.err, &refusal) && refusal.awaitsRelease && e.request.gate != gateslot.ReleaseGateKey {
				lack := "no production deploy is installing and signing on this machine; " +
					"a release already signed reaches the peer once its farm reconnects, and with none signed"
				if refusal.deploying {
					lack = fmt.Sprintf("no release of this machine's lym came within %s of that cause, "+
						"so the running deploy is stuck short of signing it, and", farmcore.ReleaseWait)
				}
				cause += "; " + lack + " a production deploy here whose release gate passes signs it"
			}
		}
		causes = append(causes, fmt.Sprintf("the peer %s: %s", name, cause))
	}
	lead := fmt.Sprintf("the call's host is farm, and no linked peer can take %s", runLabel(run))
	way := "way forward: wait until `lym gate status` shows that a linked peer takes runs, as once a release its cause waits for has reached it, " +
		"then re-run the same command; when none comes to, the operator takes the step each peer's cause names on that peer, " +
		"such as `lym peer join --farm-for`, its link with this machine or its own keep-off removal"
	if len(e.keptOff) == 0 && e.finalizeOnFarm() && e.placeOn != beamsetting.GateHostFarm {
		lead = fmt.Sprintf("a --gate %s call never falls back to this machine, and no linked peer can take %s",
			gateslot.FinalizeGateKey, runLabel(run))
	}
	if len(e.keptOff) > 0 {
		lead = fmt.Sprintf("this machine keeps the %s language row off itself, so %s runs on a linked peer alone, and none can take it",
			e.cfg.Scoper, runLabel(run))
		removals := make([]string, len(e.keptOff))
		for i, entry := range e.keptOff {
			removals[i] = "`lym peer keep-off --remove " + entry + "`"
		}
		way += ", or runs " + strings.Join(removals, " and ") + " on this machine"
	}
	return placement{
		code:      output.Err(e.out, fmt.Sprintf("gate test: %s: %s; %s, from a shell outside any lym session", lead, strings.Join(causes, "; "), way)),
		farmFault: true,
	}
}

// choiceEvery returns how often a run that waits for slots weighs the two machines again.
func (e *execution) choiceEvery() time.Duration {
	if e.choicePeriod > 0 {
		return e.choicePeriod
	}
	return choiceInterval
}

// weighMachines returns the chooser's answer for run as the machines stand now, and the answer as a record keeps it.
// farms are the candidate peers' farms in order, and localBarred says this machine is no candidate.
// It reports false when this machine's pool cannot be read while a run with this machine as a candidate already waits,
// and the run then stays.
// Before such a run waits, an unreadable pool sends it to the first candidate peer, or here with none.
// For a run with this machine barred, an unreadable pool still lets the peers be weighed, and the record names the cause.
// A call whose host is farm pins the run to a peer while one is up.
// A tier run under a call whose host is farm-first goes to the first peer with free slots for it.
// Under a throttle on a peer the report of that peer weighs as the throttle's one slot.
func (e *execution) weighMachines(run tierRun, records []gateslot.RunRecord, host string, farms []peerFarm, localBarred bool,
	current *machineWait) (gateslot.Choice, gateslot.ChoiceRecord, bool) {
	local, err := e.localQueue()
	unread := ""
	if err != nil {
		logger.Warn("gate test: could not read this machine's gate slots, so the machine choice stands", "cause", err)
		if !localBarred {
			if current != nil {
				return gateslot.Choice{}, gateslot.ChoiceRecord{}, false
			}
			unreadChoice := gateslot.Choice{Machine: gateslot.MachineLocal}
			if len(farms) > 0 {
				unreadChoice = gateslot.Choice{Machine: gateslot.MachineFarm, Peer: farms[0].peer, FarmHost: farms[0].view.machine}
			}
			return unreadChoice, gateslot.ChoiceRecord{
				Machine: unreadChoice.Machine.String(), Peer: unreadChoice.Peer, FarmHost: unreadChoice.FarmHost, Priority: int(e.priority), LocalUnread: err.Error(),
			}, true
		}
		unread, local = err.Error(), gateslot.LocalQueue{}
	}
	placement := gateslot.Placement{
		Now: e.choiceNow(), Tier: tierName(run.number), GateKey: e.request.gate, Slots: run.tier.Slots, Priority: e.priority,
		PID: os.Getpid(), Worktree: e.request.root, Records: records, Host: host, Local: local, LocalBarred: localBarred,
	}
	for _, farm := range farms {
		report := farm.view.queue
		if e.farmThrottle(farm.peer).on() {
			report.Slots = throttleSlots
		}
		placement.Farms = append(placement.Farms, gateslot.FarmQueue{Peer: farm.peer, Host: farm.view.machine, Report: report})
	}
	if current != nil {
		placement.Waiting, placement.WaitingPeer = current.machine, current.farm.peer
	}
	if e.placeOn == beamsetting.GateHostFarm {
		placement.Pinned = gateslot.MachineFarm
	}
	placement.FarmFirst = e.farmFirst()
	choice := gateslot.ChooseMachine(placement)
	record := placement.Record(choice)
	record.LocalUnread = unread
	return choice, record, true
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
// It first restores the projects of the worktree whose dependencies no file names yet.
// It adds the dependencies of each other language whose toolchain the farm config names, each naming its language.
// An error says why the run cannot go to the farm.
// It holds a *farmcaller.UnrestoredError when the worktree still lacks a restore.
// It wraps farmcaller.ErrRestoreElsewhere when a restore wrote its result away from its project.
// It wraps errOverFrameCap when the request naming the dependencies is over the frame cap.
// Another language's that cannot be read are left out with a warning.
func (e *execution) farmDependencies(run tierRun) ([]farmwire.Dependency, error) {
	language := farmLanguage(e.cfg)
	facts := gateslot.FarmFacts(e.cfg.Languages)
	dependencies, err := farmcaller.WorktreeDependencies(facts, language, e.request.root, e.worktreeToolchain)
	var unrestored *farmcaller.UnrestoredError
	if errors.As(err, &unrestored) {
		if restoreErr := e.restoreProjects(run, unrestored.Projects); restoreErr != nil {
			// Nothing stops such a restore, so the advice to run it again would not help.
			if errors.Is(restoreErr, farmcaller.ErrRestoreElsewhere) {
				return nil, restoreErr
			}
			return nil, fmt.Errorf("%w, and fix what stops it: %w", unrestored, restoreErr)
		}
		dependencies, err = farmcaller.WorktreeDependencies(facts, language, e.request.root, e.worktreeToolchain)
	}
	if err != nil {
		return nil, err
	}
	for _, name := range e.cfg.Farm.Toolchains {
		extra := farmwire.Language(name)
		if extra == language {
			continue
		}
		found, err := farmcaller.WorktreeDependencies(facts, extra, e.request.root, unversionedToolchain(extra))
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
		return nil, fmt.Errorf("the lease request naming the %d dependencies of the worktree takes %d bytes, %w of %d bytes",
			len(dependencies), len(encoded), errOverFrameCap, farmwire.MaxFrameBytes)
	}
	return dependencies, nil
}

// restoreProjects restores projects, project files of the hub's language, on this machine and says so for run.
// It is bounded as the gathering of the dependencies the farm lacks is.
// Once a restore of the call has failed, it returns that failure and restores nothing.
func (e *execution) restoreProjects(run tierRun, projects []string) error {
	if e.restoreErr != nil {
		return e.restoreErr
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s first restores the projects whose packages no file names yet: %s",
		runLabel(run), strings.Join(projects, ", ")))
	bound := cmp.Or(e.request.farmDependencies, defaultFarmDependencies)
	ctx, cancel := context.WithTimeout(e.ctx, bound)
	defer cancel()
	language, facts := farmLanguage(e.cfg), gateslot.FarmFacts(e.cfg.Languages)
	source := farmcaller.DependencySource{
		Language: language, Languages: facts, Program: farmcaller.DependencyProgram(facts, language, e.request.goBinary), Env: e.env,
	}
	err := source.RestoreProjects(ctx, projects)
	// A cancelled call says nothing of the restore.
	if err == nil || e.ctx.Err() != nil {
		return err
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("the restore took longer than %s: %w", bound, err)
	}
	e.restoreErr = err
	return err
}

// worktreeToolchain returns this machine's toolchain of the hub's farm language as it resolves in the worktree.
// The call reads it once, since its read starts the toolchain's programs.
func (e *execution) worktreeToolchain() (farmwire.Toolchain, error) {
	e.toolchainOnce.Do(func() {
		e.toolchain, _, e.toolchainErr = farmcaller.CallerToolchain(e.ctx, gateslot.FarmFacts(e.cfg.Languages), farmLanguage(e.cfg), e.request.root)
	})
	return e.toolchain, e.toolchainErr
}

// unversionedToolchain returns the reader of a toolchain of language with no version.
// A language the farm runs beside the hub's own so sends no dependency of a kind that reads the toolchain.
func unversionedToolchain(language farmwire.Language) farmcaller.ToolchainReader {
	return func() (farmwire.Toolchain, error) { return farmwire.Toolchain{Language: language}, nil }
}

// dependencyCause returns why the worktree's dependencies of the hub's farm language cannot be sent to a farm.
// It returns "" when they can, and the call reads it once.
func (e *execution) dependencyCause() string {
	e.dependencyOnce.Do(func() {
		e.dependencyBar = farmcaller.LocalCause(gateslot.FarmFacts(e.cfg.Languages), farmLanguage(e.cfg), e.request.root, e.worktreeToolchain)
	})
	return e.dependencyBar
}

// startWait starts run's wait for slots on the machine choice names, with a wait record and a phase that name it.
// farm is the peer's farm the choice names, which a farm wait asks.
// A farm request sends the run time the choice expects there, and the hub's language and dependencies.
// Under throttle it first waits for this machine's one slot on the farm machine.
func (e *execution) startWait(run tierRun, choice gateslot.Choice, farm peerFarm, dependencies []farmwire.Dependency, throttle activeThrottle) *machineWait {
	ctx, cancel := context.WithCancel(e.ctx)
	wait := &machineWait{machine: choice.Machine, cancel: cancel, done: make(chan machineGrant, 1), started: time.Now(), choice: choice, throttled: throttle.on()}
	tier := tierName(run.number)
	site := tierSite(e.request, tier)
	host := ""
	if choice.Machine == gateslot.MachineFarm {
		wait.farm = farm
		host = farm.view.machine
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
		go func() {
			lease, err := requestFarmLease(ctx, farm.leaser, request, throttle, e.choiceEvery())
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

// placed returns the placement a wait's end gives, with the peer, machine name and thread count of the farm names.
// The placement keeps choice, the weighing that placed the run.
// A local grant comes with the cause that the farm is no longer up when farmUp is false or choice picked the farm.
// Otherwise a local grant of a farm-first run names as its cause that no peer had free slots.
// That cause also names the figures choice compared.
// A failed farm request gives its cause, and a failed local acquire the exit code of its refusal.
// Either gives exit code 1 once the call is cancelled.
func (e *execution) placed(grant machineGrant, farm peerFarm, choice *gateslot.ChoiceRecord, farmUp bool) placement {
	switch {
	case grant.granted():
		granted := placement{
			local: grant.local, farm: grant.farm, farmPeer: farm.peer, farmMachine: farm.view.machine, farmThreads: farm.view.threads, choice: choice,
		}
		switch {
		case grant.local == nil || choice == nil:
		case !farmUp || choice.Machine == gateslot.MachineFarm.String():
			granted.cause = "the farm is no longer up"
		case e.farmFirst():
			granted.cause = "no connected peer has free slots for it, and " + localPickCause(choice)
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
// fromFarm is the farm machine the run leaves, empty when it leaves this machine.
// farmUp false says the move is the farms' going down, which weighed no finish.
// pinned says the call's host is the farm, so a move to the farm weighed no finish either.
// Nor does a move a farm-first run makes to a farm's free slots.
func moveLine(run tierRun, choice gateslot.Choice, fromFarm string, farmUp, pinned bool) string {
	if !farmUp {
		return fmt.Sprintf("gate test: %s moves its wait to this machine, since the farm %s is no longer up", runLabel(run), fromFarm)
	}
	if fromFarm != "" && choice.Machine == gateslot.MachineFarm {
		return fmt.Sprintf("gate test: %s moves its wait from the farm %s to the farm %s, which is expected to finish it in %s",
			runLabel(run), fromFarm, choice.FarmHost, choice.FarmFinish.Round(time.Second))
	}
	if pinned && choice.Machine == gateslot.MachineFarm {
		return fmt.Sprintf("gate test: %s moves its wait from this machine back to the farm %s, which is up again, since the call's host is farm",
			runLabel(run), choice.FarmHost)
	}
	if choice.FarmFirst {
		return fmt.Sprintf("gate test: %s moves its wait from this machine to the farm %s, which has free slots for it, since the call's host is %s",
			runLabel(run), choice.FarmHost, beamsetting.GateHostFarmFirst)
	}
	to, from, finish, left := "this machine", "the farm "+fromFarm, choice.LocalFinish, choice.FarmFinish
	if choice.Machine == gateslot.MachineFarm {
		to, from, finish, left = "the farm "+choice.FarmHost, "this machine", choice.FarmFinish, choice.LocalFinish
	}
	return fmt.Sprintf("gate test: %s moves its wait from %s to %s, which is expected to finish it in %s instead of %s",
		runLabel(run), from, to, finish.Round(time.Second), left.Round(time.Second))
}

// stayLine renders the line that says run takes slots on this machine and not the farm, for cause.
func stayLine(run tierRun, cause string) string {
	return fmt.Sprintf("gate test: %s runs on this machine, not the farm: %s", runLabel(run), cause)
}

// localPickLine renders the line that says the machine choice keeps run on this machine, with the figures it compared.
func localPickLine(run tierRun, choice *gateslot.ChoiceRecord) string {
	return stayLine(run, localPickCause(choice))
}

// localPickCause returns why the machine choice keeps a run on this machine, naming the figures it compared.
// A run that already waited here and stayed though the farm's finish was lower says the farm was not a tenth ahead.
func localPickCause(choice *gateslot.ChoiceRecord) string {
	if choice.FarmWaitSec >= gateslot.NoSlotWait.Seconds() {
		return fmt.Sprintf("the farm %s has no slot for this hub's peer now", choice.FarmHost)
	}
	cause := fmt.Sprintf("the machine choice expects it to finish here in %s and on the farm %s in %s, "+
		"from a run of %s after a wait of %s here and a run of %s after a wait of %s there",
		roundedSeconds(choice.LocalFinishSec), choice.FarmHost, roundedSeconds(choice.FarmFinishSec),
		roundedSeconds(choice.LocalRunSec), roundedSeconds(choice.LocalWaitSec), roundedSeconds(choice.FarmRunSec), roundedSeconds(choice.FarmWaitSec))
	if choice.Waiting == gateslot.MachineLocal.String() && choice.FarmFinishSec < choice.LocalFinishSec {
		cause += "; the wait stayed here since the farm was not a tenth ahead"
	}
	return cause
}

// roundedSeconds returns seconds as a duration rounded to the second.
func roundedSeconds(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second)).Round(time.Second)
}
