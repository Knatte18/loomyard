// route_test.go covers the way a tier run goes among this machine and the hub's peers, and the pick among their finishes.

package farmcore_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestDecideRoute(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	up := func(name string) farmcore.PeerStanding { return farmcore.PeerStanding{Name: name, Up: true} }
	failed := func(name string) farmcore.PeerStanding {
		return farmcore.PeerStanding{Name: name, Up: true, Failed: true}
	}
	refused := func(name string, pastGrace bool) farmcore.PeerStanding {
		return farmcore.PeerStanding{Name: name, Refused: true, RefusedPastGrace: pastGrace}
	}
	awaitsRelease := func(name string) farmcore.PeerStanding {
		return farmcore.PeerStanding{Name: name, Refused: true, RefusedPastGrace: true, AwaitsRelease: true}
	}
	tests := []struct {
		name  string
		facts farmcore.RouteFacts
		want  farmcore.RouteDecision
	}{
		{"AFarmHostReleaseGateRunsHereWhileEveryPeerLacksOnlyTheReleaseItPrecedes",
			farmcore.RouteFacts{FarmAsked: true, ReleaseGate: true, Peers: []farmcore.PeerStanding{awaitsRelease("septim"), awaitsRelease("osl46")}},
			farmcore.RouteDecision{Route: farmcore.RouteHere, LocalCandidate: true}},
		{"AFarmHostReleaseGateFailsWhenAnotherPeerIsDownForAnotherCause",
			farmcore.RouteFacts{FarmAsked: true, ReleaseGate: true, Peers: []farmcore.PeerStanding{awaitsRelease("septim"), refused("osl46", true)}},
			farmcore.RouteDecision{Route: farmcore.RouteFail, Unable: []string{"septim", "osl46"}}},
		{"AFarmHostCallOfAnotherGateKeyFailsThoughEveryPeerLacksOnlyTheRelease",
			farmcore.RouteFacts{FarmAsked: true, Peers: []farmcore.PeerStanding{awaitsRelease("septim")}},
			farmcore.RouteDecision{Route: farmcore.RouteFail, Unable: []string{"septim"}}},
		{"ConnectedPeersAreWeighedBesideThisMachine",
			farmcore.RouteFacts{Peers: []farmcore.PeerStanding{up("septim"), {Name: "osl46"}, up("tarn")}},
			farmcore.RouteDecision{Route: farmcore.RouteWeigh, Candidates: []string{"septim", "tarn"}, LocalCandidate: true}},
		{"TheNextConnectedPeerIsTriedBeforeThisMachineOnceTheFirstFailed",
			farmcore.RouteFacts{Peers: []farmcore.PeerStanding{failed("septim"), up("osl46")}},
			farmcore.RouteDecision{Route: farmcore.RouteWeigh, Candidates: []string{"osl46"}}},
		{"ThisMachineTakesTheRunOnceEveryPeerFailed",
			farmcore.RouteFacts{Peers: []farmcore.PeerStanding{failed("septim")}},
			farmcore.RouteDecision{Route: farmcore.RouteHere, LocalCandidate: true}},
		{"AKeptOffRowWeighsThePeersAlone",
			farmcore.RouteFacts{KeptOff: true, Peers: []farmcore.PeerStanding{up("septim")}},
			farmcore.RouteDecision{Route: farmcore.RouteWeigh, Candidates: []string{"septim"}}},
		{"AKeptOffRowHasNoLocalFallbackWhenNoPeerIsConnectedOrExpected",
			farmcore.RouteFacts{KeptOff: true, Peers: []farmcore.PeerStanding{{Name: "septim"}, failed("osl46")}},
			farmcore.RouteDecision{Route: farmcore.RouteFail, Unable: []string{"septim", "osl46"}}},
		{"AKeptOffRowWaitsForAPeerExpectedToConnect",
			farmcore.RouteFacts{KeptOff: true, Peers: []farmcore.PeerStanding{{Name: "septim", Expected: true}}},
			farmcore.RouteDecision{Route: farmcore.RouteWait}},
		{"AKeptOffRowWaitsOutARefusalWithinTheRedialGrace",
			farmcore.RouteFacts{KeptOff: true, Peers: []farmcore.PeerStanding{refused("septim", false)}},
			farmcore.RouteDecision{Route: farmcore.RouteWait}},
		{"AKeptOffRowFailsWhenEveryPeerRefusedPastTheRedialGrace",
			farmcore.RouteFacts{KeptOff: true, Peers: []farmcore.PeerStanding{refused("septim", true), refused("osl46", true)}},
			farmcore.RouteDecision{Route: farmcore.RouteFail, Unable: []string{"septim", "osl46"}}},
		{"AFarmHostRunFailsTheSameWay",
			farmcore.RouteFacts{FarmAsked: true, Peers: []farmcore.PeerStanding{refused("septim", true)}},
			farmcore.RouteDecision{Route: farmcore.RouteFail, Unable: []string{"septim"}}},
		{"ARunWithThisMachineAsCandidateDoesNotWaitOutARefusal",
			farmcore.RouteFacts{Peers: []farmcore.PeerStanding{refused("septim", false)}},
			farmcore.RouteDecision{Route: farmcore.RouteHere, LocalCandidate: true}},
		{"ARunWithThisMachineAsCandidateDoesNotWaitForAnExpectedPeer",
			farmcore.RouteFacts{Peers: []farmcore.PeerStanding{{Name: "septim", Expected: true}}},
			farmcore.RouteDecision{Route: farmcore.RouteHere, LocalCandidate: true}},
		{"AFarmFirstRunWaitsForAnExpectedPeerThoughThisMachineIsACandidate",
			farmcore.RouteFacts{FarmFirst: true, Waited: time.Minute, Peers: []farmcore.PeerStanding{{Name: "septim", Expected: true}, refused("osl46", false)}},
			farmcore.RouteDecision{Route: farmcore.RouteWait, LocalCandidate: true}},
		{"AFarmFirstRunRunsHereOnceItHasWaitedTwoMinutes",
			farmcore.RouteFacts{FarmFirst: true, Waited: 2 * time.Minute, Peers: []farmcore.PeerStanding{{Name: "septim", Expected: true}}},
			farmcore.RouteDecision{Route: farmcore.RouteHere, LocalCandidate: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.DecideRoute(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DecideRoute(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestPickMachine(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const second = time.Second
	finish := func(peer string, seconds time.Duration, free bool) farmcore.Finish {
		return farmcore.Finish{Peer: peer, Finish: seconds * second, FreeSlots: free}
	}
	tests := []struct {
		name  string
		facts farmcore.PickFacts
		want  farmcore.Pick
	}{
		{"APeerTieInsideTheMarginGoesToTheEarlierListedPeer",
			farmcore.PickFacts{Peers: []farmcore.Finish{finish("septim", 100, false), finish("osl46", 91, false)}},
			farmcore.Pick{Peer: "septim", Finish: 100 * second}},
		{"ALaterPeerATenthEarlierTakesTheRun",
			farmcore.PickFacts{Peers: []farmcore.Finish{finish("septim", 100, false), finish("osl46", 90, false)}},
			farmcore.Pick{Peer: "osl46", Finish: 90 * second}},
		{"ARunWaitingOnALaterPeerStaysInsideTheMargin",
			farmcore.PickFacts{Peers: []farmcore.Finish{finish("septim", 95, false), finish("osl46", 100, false)}, WaitingOnPeer: true, Waiting: "osl46"},
			farmcore.Pick{Peer: "osl46", Finish: 100 * second}},
		{"ThisMachineWinsByAnEarlierFinish",
			farmcore.PickFacts{Local: true, LocalFinish: 50 * second, Peers: []farmcore.Finish{finish("septim", 60, false)}},
			farmcore.Pick{Here: true, Peer: "septim", Finish: 60 * second}},
		{"APeerWinsATieWithThisMachine",
			farmcore.PickFacts{Local: true, LocalFinish: 60 * second, Peers: []farmcore.Finish{finish("septim", 60, false)}},
			farmcore.Pick{Peer: "septim", Finish: 60 * second}},
		{"ARunWaitingHereStaysInsideTheMargin",
			farmcore.PickFacts{Local: true, LocalFinish: 100 * second, WaitingHere: true, Peers: []farmcore.Finish{finish("septim", 91, false)}},
			farmcore.Pick{Here: true, Peer: "septim", Finish: 91 * second}},
		{"FarmFirstTakesTheFirstPeerWithFreeSlots",
			farmcore.PickFacts{Local: true, FarmFirst: true, Peers: []farmcore.Finish{finish("septim", 10, false), finish("osl46", 500, true)}},
			farmcore.Pick{Peer: "osl46", Finish: 500 * second, FarmFirst: true}},
		{"FarmFirstQueuesOnAFullPeerWhoseSlotsComeFreeBeforeTheFinishHere",
			farmcore.PickFacts{Local: true, LocalFinish: 39 * second, FarmFirst: true, Peers: []farmcore.Finish{{Peer: "septim", Finish: 73 * second, SlotWait: 33 * second}}},
			farmcore.Pick{Peer: "septim", Finish: 73 * second, WaitDecided: true}},
		{"FarmFirstRunsHereWhenItFinishesBeforeTheSlotsOfAFullPeerComeFree",
			farmcore.PickFacts{Local: true, LocalFinish: 35 * second, FarmFirst: true, Peers: []farmcore.Finish{{Peer: "septim", Finish: 98 * second, SlotWait: 58 * second}}},
			farmcore.Pick{Here: true, Peer: "septim", Finish: 98 * second, WaitDecided: true}},
		{"FarmFirstWeighsTheFinishesOfAHeldPeer",
			farmcore.PickFacts{Local: true, LocalFinish: 39 * second, FarmFirst: true, Peers: []farmcore.Finish{{Peer: "septim", Finish: 73 * second, SlotWait: 33 * second, Held: true}}},
			farmcore.Pick{Here: true, Peer: "septim", Finish: 73 * second}},
		{"FarmFirstQueuesOnTheSoonestSlotThoughAnotherPeerFinishesEarlier",
			farmcore.PickFacts{Local: true, LocalFinish: 50 * second, FarmFirst: true, Peers: []farmcore.Finish{
				{Peer: "septim", Finish: 100 * second, SlotWait: 10 * second}, {Peer: "osl46", Finish: 80 * second, SlotWait: 70 * second}}},
			farmcore.Pick{Peer: "septim", Finish: 100 * second, WaitDecided: true}},
		{"FarmFirstStaysOnTheSoonestSlotWhileTheFinishHereIsBeforeTheOtherPeersSlot",
			farmcore.PickFacts{Local: true, LocalFinish: 65 * second, FarmFirst: true, WaitingOnPeer: true, Waiting: "septim", Peers: []farmcore.Finish{
				{Peer: "septim", Finish: 100 * second, SlotWait: 10 * second}, {Peer: "osl46", Finish: 80 * second, SlotWait: 70 * second}}},
			farmcore.Pick{Peer: "septim", Finish: 100 * second, WaitDecided: true}},
		{"FarmFirstQueuesOnAFullPeerThoughAHeldOneFinishesEarlier",
			farmcore.PickFacts{Local: true, LocalFinish: 39 * second, FarmFirst: true, Peers: []farmcore.Finish{
				{Peer: "septim", Finish: 40 * second, Held: true}, {Peer: "osl46", Finish: 73 * second, SlotWait: 33 * second}}},
			farmcore.Pick{Peer: "osl46", Finish: 73 * second, WaitDecided: true}},
		{"NoPeerLeavesThisMachine", farmcore.PickFacts{Local: true}, farmcore.Pick{Here: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.PickMachine(tt.facts); got != tt.want {
				t.Errorf("PickMachine(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}
