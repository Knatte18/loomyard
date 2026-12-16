// placement_test.go covers which tier runs may go to the farm.

package farmcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunBar(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// change turns the facts of a go-json tier run of one invocation, which goes, into the row's facts.
		change func(*farmcore.RunFacts)
		want   farmcore.Bar
	}{
		{"AGoJSONTierGoes", func(*farmcore.RunFacts) {}, farmcore.BarNone},
		{"AHubWithTheFarmOffStaysLocal", func(f *farmcore.RunFacts) { f.FarmEnabled, f.FarmAsked = false, true }, farmcore.BarFarmOff},
		{"AHubWithNoChosenPeerStaysLocal", func(f *farmcore.RunFacts) { f.Peer = farmcore.PeerUnlisted }, farmcore.BarNoPeer},
		{"AMachineWithNoListenAddressStaysLocal", func(f *farmcore.RunFacts) { f.ListenSet, f.FarmAsked = false, true }, farmcore.BarNoListen},
		{"AScoperWhoseRowNamesNoFarmLanguageStaysLocal", func(f *farmcore.RunFacts) { f.FarmLanguage = false }, farmcore.BarNoFarmLanguage},
		{"ACallWhoseHostIsLocalStaysLocal", func(f *farmcore.RunFacts) { f.HostLocal = true }, farmcore.BarHostLocal},
		{"AnOverlayFlagStaysLocal", func(f *farmcore.RunFacts) { f.Overlay = true }, farmcore.BarOverlay},
		{"ARunOnATempCheckoutStaysLocal", func(f *farmcore.RunFacts) { f.Checkout = true }, farmcore.BarCheckout},
		{"ACallInAPlainWorktreeStaysLocal", func(f *farmcore.RunFacts) { f.Plain = true }, farmcore.BarPlainWorktree},
		{"ACallOutsideAHubStaysLocal", func(f *farmcore.RunFacts) { f.InHub = false }, farmcore.BarOutsideHub},
		{"ACallInsideAnEnclosingSlotStaysLocal", func(f *farmcore.RunFacts) { f.Inherited = true }, farmcore.BarInheritedSlot},
		{"ACallWithCopiesStaysLocal", func(f *farmcore.RunFacts) { f.Copies = true }, farmcore.BarCopies},
		{"ACountedPerInvocationTierWithNoResultsFileGoes", func(f *farmcore.RunFacts) { f.CountsPerInvocation, f.ResultsFileStaysLocal = true, true }, farmcore.BarNone},
		{"AResultsFileNoFarmRunCanSendBackStaysLocal", func(f *farmcore.RunFacts) { f.ResultsFileStaysLocal, f.ResultsFile = true, true }, farmcore.BarResultsFile},
		{"ACountedPerInvocationTierWithTwoInvocationsStaysLocal", func(f *farmcore.RunFacts) { f.CountsPerInvocation, f.Invocations = true, 2 }, farmcore.BarCountedInvocations},
		{"AGoJSONTierWithTwoInvocationsGoes", func(f *farmcore.RunFacts) { f.Invocations = 2 }, farmcore.BarNone},
		{"AOneInvocationResultsFileWithOneInvocationGoes", func(f *farmcore.RunFacts) { f.ResultsFile, f.OneInvocationPerResultsFile = true, true }, farmcore.BarNone},
		{"AOneInvocationResultsFileWithTwoInvocationsStaysLocal", func(f *farmcore.RunFacts) {
			f.ResultsFile, f.OneInvocationPerResultsFile, f.Invocations = true, true, 2
		}, farmcore.BarResultsInvocations},
		{"ASharedBuildRunOfTheBuildAloneStaysLocal", func(f *farmcore.RunFacts) { f.CountsPerInvocation, f.Invocations, f.BuildOnly = true, 0, true }, farmcore.BarBuildOnly},
		{"ATierWithAMemoryCapStaysLocal", func(f *farmcore.RunFacts) { f.MemoryCap = true }, farmcore.BarMemoryCap},
		{"ATierKeptOffTheFarmStaysLocal", func(f *farmcore.RunFacts) { f.KeptOffFarm = true }, farmcore.BarKeptOffFarm},
		{"ATierKeptOffTheFarmGoesWhenTheCallAsksForTheFarm", func(f *farmcore.RunFacts) { f.KeptOffFarm, f.FarmAsked = true, true }, farmcore.BarNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := farmcore.RunFacts{FarmEnabled: true, ListenSet: true, FarmLanguage: true, InHub: true, Invocations: 1}
			tt.change(&facts)

			if got := farmcore.RunBar(facts); got != tt.want {
				t.Errorf("RunBar(%+v) = %d; want %d", facts, got, tt.want)
			}
		})
	}
}
