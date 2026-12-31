// route.go decides where a tier run that may leave this machine goes among this machine and the hub's connected peers.
// It holds the keep-off of a language row, the route a run takes from the standing of each live peer,
// and the pick among the candidates' expected finishes.

package farmcore

import (
	"slices"
	"time"
)

// KeepOffAll is the kept-off entry that keeps every language row off a machine.
const KeepOffAll = "all"

// KeptOff reports whether entries, the language rows a machine keeps off itself, keep the row named row off it.
// The entry KeepOffAll keeps every row off.
func KeptOff(entries []string, row string) bool {
	return slices.Contains(entries, KeepOffAll) || slices.Contains(entries, row)
}

// PeerStanding is one live peer of the hub as last recorded.
// At most one of Up, Expected and Refused is set;
// a peer with none set is down.
type PeerStanding struct {
	// Name is the peer's machine name.
	Name string
	// Up says the peer's farm is connected and takes runs now.
	Up bool
	// Expected says no farm of the peer is connected,
	// and one is expected to connect within the first-dial or redial grace.
	Expected bool
	// Refused says the peer's farm is connected and reports a refusal cause.
	Refused bool
	// RefusedPastGrace says that refusal has stood longer than a run waits out a cause of its kind.
	RefusedPastGrace bool
	// AwaitsRelease says that refusal's one cause is the farm's lack of a release of this machine's own lym.
	AwaitsRelease bool
	// Failed says a lease request of the run on the peer already failed.
	Failed bool
}

// RouteFacts are the facts that decide the route of one tier run allowed to go to the farm.
type RouteFacts struct {
	// KeptOff says this machine keeps the language row of the run's tier off itself.
	KeptOff bool
	// FarmAsked says the call's host is farm, so the run waits for a peer whatever the finishes.
	// A release gate run is the exception while every live peer lacks only the release of this machine's own lym.
	FarmAsked bool
	// FarmFirst says the run is placed farm-first, so it waits for a peer within FarmFirstWait.
	FarmFirst bool
	// ReleaseGate says the call is the release gate a deploy runs before it signs the release of this machine's lym.
	ReleaseGate bool
	// Waited is the wait for peers already counted against the run's bound.
	Waited time.Duration
	// Peers are the hub's live peers in the order of their names.
	Peers []PeerStanding
}

// FarmFirstWait bounds the wait for peers counted against a farm-first run while this machine is a candidate.
// It spans a listener's drain and restart with its farm's redial, and a farm's update to a deployed build.
// Past it the run runs here.
const FarmFirstWait = 2 * time.Minute

// ReleaseWait bounds each of the two waits a run has for a release of this machine's own lym to reach a peer.
// One is the peer's lack of it while a deploy here runs.
// The other is the peer's update to it, for a run with no local candidate.
// Past it the peer counts as unable to take the run.
const ReleaseWait = 30 * time.Minute

// Route is the way a tier run goes.
type Route int

const (
	// RouteHere runs the tier on this machine, with no peer weighed.
	RouteHere Route = iota
	// RouteWeigh weighs the candidates' expected finishes.
	RouteWeigh
	// RouteWait waits, since no candidate takes the run now and a peer is expected to:
	// a run that may not run here, or a farm-first run within FarmFirstWait.
	RouteWait
	// RouteFail fails the run, since no candidate takes it and none is expected to.
	RouteFail
)

// RouteDecision is the route decided for a tier run.
type RouteDecision struct {
	// Route is the way the run goes.
	Route Route
	// Candidates are the peers weighed for the run, in the order of their names.
	Candidates []string
	// LocalCandidate says this machine is weighed beside the candidate peers.
	LocalCandidate bool
	// Unable are the live peers that cannot take a failed run, in order.
	Unable []string
}

// DecideRoute returns the way a tier run goes among this machine and the hub's live peers.
// The candidates are the peers that are up and have not failed the run.
// This machine is a candidate unless the row of the run's tier is kept off it or the call's host is farm.
// A farm-host release gate run has it as a candidate while every live peer refuses only for lack of the release:
// that release is signed once the run passes, so no peer could take the run before it.
// Nor is it while a peer that failed the run leaves another candidate, so the next peer is tried before this machine.
// A run with no local candidate and no peer to weigh waits while a peer is expected to connect.
// It also waits while a peer's refusal is not past its grace,
// so a short stop of serving holds runs and fails none.
// A farm-first run with this machine as a candidate waits the same way.
// It does so until the waits counted against its bound reach FarmFirstWait.
// Any other run with this machine as a candidate waits for no peer.
// With no peer to wait for, a run with this machine as a candidate runs here, and one with none fails.
func DecideRoute(facts RouteFacts) RouteDecision {
	var decision RouteDecision
	failedAny := false
	for _, peer := range facts.Peers {
		failedAny = failedAny || peer.Failed
		if peer.Up && !peer.Failed {
			decision.Candidates = append(decision.Candidates, peer.Name)
		}
	}
	pinned := facts.FarmAsked && !awaitsOnlyTheRelease(facts)
	decision.LocalCandidate = !facts.KeptOff && !pinned && (!failedAny || len(decision.Candidates) == 0)
	if len(decision.Candidates) > 0 {
		decision.Route = RouteWeigh
		return decision
	}

	holds := !decision.LocalCandidate || facts.FarmFirst && facts.Waited < FarmFirstWait
	expected := false
	for _, peer := range facts.Peers {
		briefRefusal := peer.Refused && !peer.RefusedPastGrace
		if !peer.Failed && holds && (peer.Expected || briefRefusal) {
			expected = true
			continue
		}
		decision.Unable = append(decision.Unable, peer.Name)
	}
	switch {
	case expected:
		decision.Route, decision.Unable = RouteWait, nil
	case decision.LocalCandidate:
		decision.Route, decision.Unable = RouteHere, nil
	default:
		decision.Route = RouteFail
	}
	return decision
}

// awaitsOnlyTheRelease reports whether facts are of a release gate run that every live peer refuses.
// Each must refuse only for lack of the release the run precedes.
func awaitsOnlyTheRelease(facts RouteFacts) bool {
	return facts.ReleaseGate && len(facts.Peers) > 0 && !slices.ContainsFunc(facts.Peers, func(peer PeerStanding) bool {
		return !peer.Refused || !peer.AwaitsRelease
	})
}

// MoveMargin is the share of the current candidate's finish that another's must undercut to take the run from it.
// It keeps a waiter from flapping between two queues of near-equal finish.
// It also keeps a peer later by name from taking a run from an earlier one of near-equal finish.
const MoveMargin = 0.10

// Finish is one candidate peer's expected finish of a tier run.
type Finish struct {
	// Peer is the peer's machine name.
	Peer string
	// Finish is the run's expected finish there, counted from the weighing.
	Finish time.Duration
	// SlotWait is the part of Finish the run is expected to wait for its slots.
	SlotWait time.Duration
	// FreeSlots says the peer's last report shows as many free slots as the run asks for.
	FreeSlots bool
	// Held says the peer holds new runs back, so more than busy slots keeps the run waiting there.
	Held bool
}

// PickFacts are the facts that decide where a tier run waits.
type PickFacts struct {
	// Local says this machine is a candidate,
	// and LocalFinish is the run's expected finish here.
	Local       bool
	LocalFinish time.Duration
	// Peers are the candidate peers in the order of their names.
	Peers []Finish
	// WaitingHere says the run already waits on this machine.
	WaitingHere bool
	// WaitingOnPeer says the run already waits on the peer Waiting names.
	WaitingOnPeer bool
	Waiting       string
	// FarmFirst sends the run to the first peer with free slots for it, whatever the finishes.
	// With none, it keeps the run off this machine unless the run would finish here before a peer's slots come free.
	FarmFirst bool
}

// Pick is the choice of where a tier run waits.
type Pick struct {
	// Here says the run waits on this machine.
	Here bool
	// Peer is the peer the run waits on, or the one weighed against this machine when it waits here; empty with no peer.
	Peer string
	// Finish is that peer's expected finish.
	Finish time.Duration
	// FarmFirst says the peer's free slots decided, not the finishes.
	FarmFirst bool
	// WaitDecided says the finish here was weighed against the wait for the peer's slots, not against its finish.
	WaitDecided bool
}

// PickMachine returns where a tier run waits among this machine and the candidate peers.
// A farm-first run takes the first peer in order with free slots for it.
// Among the peers, the one the run waits on, or else the first in order, holds the run.
// A later peer takes it only by a finish earlier by at least MoveMargin, so a tie inside the margin goes by order.
// Between that peer and this machine, a run that waits on one moves only to a finish earlier by MoveMargin.
// A run that waits nowhere takes the earlier finish, the peer on a tie.
// So does a farm-first run that is weighed against the slots of another peer than the one it waits on.
// For a farm-first run the wait for the peer's slots stands in for the peer's finish there, unless the peer is held.
// A farm-first run that would go here is weighed once more.
// The second weighing takes the peer not held whose slots come free soonest.
// It happens only when those slots come free sooner than the figure of the first weighing.
// The same order and margin decide which peer comes soonest.
func PickMachine(facts PickFacts) Pick {
	if facts.FarmFirst {
		for _, peer := range facts.Peers {
			if peer.FreeSlots {
				return Pick{Peer: peer.Peer, Finish: peer.Finish, FarmFirst: true}
			}
		}
	}
	best := leadingPeer(facts, func(Finish) bool { return true }, func(peer Finish) time.Duration { return peer.Finish })
	if best < 0 {
		return Pick{Here: true}
	}
	pick := weighAgainstThisMachine(facts, facts.Peers[best])
	if !facts.FarmFirst || !pick.Here {
		return pick
	}
	soonest := leadingPeer(facts, func(peer Finish) bool { return !peer.Held }, func(peer Finish) time.Duration { return peer.SlotWait })
	if soonest < 0 || facts.Peers[soonest].SlotWait >= figureThere(facts, facts.Peers[best]) {
		return pick
	}
	return weighAgainstThisMachine(facts, facts.Peers[soonest])
}

// leadingPeer returns the index of the peer with the earliest figure among those eligible accepts, -1 when none is.
// The peer the run waits on leads, or else the first in order.
// Another takes the lead only by a figure earlier by at least MoveMargin.
func leadingPeer(facts PickFacts, eligible func(Finish) bool, figure func(Finish) time.Duration) int {
	best := -1
	if facts.WaitingOnPeer {
		best = slices.IndexFunc(facts.Peers, func(peer Finish) bool { return peer.Peer == facts.Waiting && eligible(peer) })
	}
	for i, peer := range facts.Peers {
		if eligible(peer) && (best < 0 || i != best && movesTo(figure(peer), figure(facts.Peers[best]))) {
			best = i
		}
	}
	return best
}

// figureThere returns the figure of peer that the finish here is weighed against.
func figureThere(facts PickFacts, peer Finish) time.Duration {
	if facts.FarmFirst && !peer.Held {
		return peer.SlotWait
	}
	return peer.Finish
}

// weighAgainstThisMachine returns where the run waits between this machine and peer.
func weighAgainstThisMachine(facts PickFacts, peer Finish) Pick {
	pick := Pick{Peer: peer.Peer, Finish: peer.Finish}
	if !facts.Local {
		return pick
	}
	there := figureThere(facts, peer)
	pick.WaitDecided = facts.FarmFirst && !peer.Held
	switch {
	case facts.WaitingHere:
		pick.Here = !movesTo(there, facts.LocalFinish)
	case facts.WaitingOnPeer && (facts.Waiting == peer.Peer || !pick.WaitDecided):
		pick.Here = movesTo(facts.LocalFinish, there)
	default:
		pick.Here = facts.LocalFinish < there
	}
	return pick
}

// movesTo reports whether the finish other is earlier than current by at least MoveMargin of current.
func movesTo(other, current time.Duration) bool {
	return other < current && float64(other) <= float64(current)*(1-MoveMargin)
}
