// peers_test.go covers the choice of a hub's peer and a server's admission of a lease.

package farmcore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestChoosePeer(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	septim := farmcore.PeerEntry{Name: "septim", Destination: "farm@septim.example", Farms: true}
	neve := farmcore.PeerEntry{Name: "neve", Destination: "farm@neve.example", Farms: true}
	osl46 := farmcore.PeerEntry{Name: "osl46", Destination: "ssh://farm@osl46.example:2222", Farms: true}
	ownOsl46 := farmcore.PeerEntry{Name: "osl46", OwnUser: true, Farms: true}
	ownOsl46Offering := farmcore.PeerEntry{Name: "osl46", Destination: "ssh://farm@osl46.example:2222", OwnUser: true, Farms: true}
	quietSeptim := farmcore.PeerEntry{Name: "septim", Destination: "farm@septim.example"}
	blockingSeptim := farmcore.PeerEntry{Name: "septim", Destination: "farm@septim.example", Farms: true, BlockedBy: true}
	tests := []struct {
		name  string
		facts farmcore.PeerFacts
		want  farmcore.PeerChoice
	}{
		{"EveryLinkedFarmIsLiveInTheOrderOfTheNamesWhateverTheRecordsOrder", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{septim, osl46},
		}, farmcore.PeerChoice{Name: "osl46", Destination: "ssh://farm@osl46.example:2222", Live: []farmcore.PeerEntry{osl46, septim}}},
		{"PeersThatTakeNoFarmUserLoginAreLiveWithNoDestination", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{{Name: "septim", Destination: "alice@septim.example", Farms: true}, {Name: "tarn", Farms: true}},
		}, farmcore.PeerChoice{
			Name: "septim", Live: []farmcore.PeerEntry{{Name: "septim", Farms: true}, {Name: "tarn", Farms: true}},
		}},
		{"PeersThatFarmForNoOneHereOrBlockUsAreSkippedForTheNext", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{septim, {Name: "alta", Farms: true, BlockedBy: true}, {Name: "bryne"}},
		}, farmcore.PeerChoice{
			Name: "septim", Destination: "farm@septim.example", NotFarming: []string{"bryne"}, Blocking: []string{"alta"},
			Live: []farmcore.PeerEntry{septim},
		}},
		{"NoPeerThatFarmsForThisMachineNamesBoth", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{quietSeptim},
		}, farmcore.PeerChoice{Bar: farmcore.PeerNotFarming, NotFarming: []string{"septim"}, Machine: "neve"}},
		{"EveryPeerBlockingThisMachineNamesBoth", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{blockingSeptim},
		}, farmcore.PeerChoice{Bar: farmcore.PeerBlocksUs, Blocking: []string{"septim"}, Machine: "neve"}},
		{"NoEntryIsNoneLinked", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
		}, farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked}},
		{"AnEntryOfThisMachineIsNoPeer", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{neve},
		}, farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked}},
		{"AnOwnUserPeerWhoseOfferNamesADestinationIsChosenWithNone", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm",
			Entries: []farmcore.PeerEntry{ownOsl46Offering},
		}, farmcore.PeerChoice{Name: "osl46", OwnUser: true, Live: []farmcore.PeerEntry{ownOsl46}}},
	}
	// Each row runs as a joined machine that sends.
	for i := range tests {
		tests[i].facts.Joined, tests[i].facts.Send = true, true
	}
	// Neither role comes to any other bar, whatever the entries say.
	linked := farmcore.PeerFacts{Machine: "neve", FarmUser: "farm", Entries: []farmcore.PeerEntry{septim}}
	sendOnly := linked
	sendOnly.Send = true
	joinedOnly := linked
	joinedOnly.Joined = true
	for _, row := range []struct {
		name  string
		facts farmcore.PeerFacts
		want  farmcore.PeerChoice
	}{
		{"AMachineThatHasNotJoinedHasNoPeer", sendOnly, farmcore.PeerChoice{Bar: farmcore.PeerNotJoined}},
		{"AMachineThatMayNotSendHasNoPeer", joinedOnly, farmcore.PeerChoice{Bar: farmcore.PeerNotSending}},
		{"NotJoinedIsNamedBeforeAnEmptyRecord", farmcore.PeerFacts{Machine: "neve"}, farmcore.PeerChoice{Bar: farmcore.PeerNotJoined}},
		{"NotSendingIsNamedBeforeAnEmptyRecord", farmcore.PeerFacts{Machine: "neve", Joined: true},
			farmcore.PeerChoice{Bar: farmcore.PeerNotSending}},
	} {
		tests = append(tests, row)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.ChoosePeer(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ChoosePeer(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestAdmit(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts farmcore.AdmitFacts
		want  farmcore.Admission
	}{
		{"ACoveredPeerWithAnAcceptedOriginIsAdmitted", farmcore.AdmitFacts{PeerCovered: true, OriginAccepted: true}, farmcore.Admitted},
		{"ABlockedPeerIsRefusedFirst", farmcore.AdmitFacts{PeerBlocked: true, ServingOff: true}, farmcore.AdmitPeerBlocked},
		{"NoFarmRoleRefusesBeforeCoverage", farmcore.AdmitFacts{ServingOff: true}, farmcore.AdmitServingOff},
		{"AnUncoveredPeerIsRefused", farmcore.AdmitFacts{OriginAccepted: true}, farmcore.AdmitPeerUncovered},
		{"AnUnacceptedOriginIsRefused", farmcore.AdmitFacts{PeerCovered: true}, farmcore.AdmitOriginUnaccepted},
		{"ARowTheServingMachineKeepsOffIsRefused",
			farmcore.AdmitFacts{PeerCovered: true, OriginAccepted: true, KeptOff: []string{"go"}, Row: "go"}, farmcore.AdmitRowKeptOff},
		{"KeepingOffEveryRowRefusesAnyRow",
			farmcore.AdmitFacts{PeerCovered: true, OriginAccepted: true, KeptOff: []string{farmcore.KeepOffAll}, Row: "python"}, farmcore.AdmitRowKeptOff},
		{"ARowNotKeptOffIsAdmitted",
			farmcore.AdmitFacts{PeerCovered: true, OriginAccepted: true, KeptOff: []string{"go"}, Row: "python"}, farmcore.Admitted},
		{"APairingNamingNoRowIsRefusedWhileAnyRowIsKeptOff",
			farmcore.AdmitFacts{PeerCovered: true, OriginAccepted: true, KeptOff: []string{"go"}}, farmcore.AdmitRowUnnamed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.Admit(tt.facts); got != tt.want {
				t.Errorf("Admit(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
